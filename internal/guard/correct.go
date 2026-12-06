package guard

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/alphauslabs/aws-spend-guardrail/config"
	"github.com/alphauslabs/aws-spend-guardrail/internal/activity"
	"github.com/alphauslabs/aws-spend-guardrail/schema"
)

// BedrockBill is an account's Bedrock cost for the month so far, from Cost
// Explorer, and the services that make it up (count-prompt-cache D4).
type BedrockBill struct {
	USD      float64
	Services []string
}

// metaCorrection is the last correction's month and each account's billed
// Bedrock cost, which the heartbeat reports against the month totals
// (count-prompt-cache D5).
const metaCorrection = "correction.ai"

type correctionState struct {
	Month  string             `json:"month"`
	Billed map[string]float64 `json:"billed"`
}

// unmeasuredShare and unmeasuredMinUSD are how much a correction must add to
// an account's month total, as a share of the total before it and in USD, for
// the guard to report that the account's cache use is counted only from the
// bill (count-prompt-cache D5). The minimum keeps cents from alerting.
const (
	unmeasuredShare  = 0.25
	unmeasuredMinUSD = 5.0
)

// correctAIMonth raises each account's AI month total to its Bedrock bill for
// the month so far, where the bill is higher (count-prompt-cache D4). It never
// lowers a total, and each day adds only the difference, so it is idempotent.
// Only the month counter changes. A Cost Explorer error leaves every counter
// alone; the next day tries again.
func (g *Guard) correctAIMonth(ctx context.Context, eff *config.Resolved, ex *Exclusions, version int64) error {
	if g.Fast == nil || g.Fast.BedrockCost == nil || g.Fast.Engine == nil || eff == nil || eff.AI == nil {
		return nil
	}
	now := g.now().UTC()
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	bills, err := g.Fast.BedrockCost(ctx, start, now)
	if err != nil {
		return fmt.Errorf("read the Bedrock bill: %w", err)
	}
	store := g.Fast.Engine.Store
	accounts := make([]string, 0, len(bills))
	for a := range bills {
		if !ex.Excluded(a) {
			accounts = append(accounts, a)
		}
	}
	sort.Strings(accounts)
	unmeasured, err := g.State.Reported(ctx, schema.KindCacheUnmeasured)
	if err != nil {
		return fmt.Errorf("read accounts reported for cache use: %w", err)
	}
	st := correctionState{Month: now.Format("2006-01"), Billed: map[string]float64{}}
	recheck := map[string]bool{}
	var errs []error
	for _, a := range accounts {
		bill := bills[a]
		st.Billed[a] = round2(bill.USD)
		vals, err := store.Month(ctx, aiPack, a, now)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		// Cache metrics seen this month clear an earlier report, so losing
		// them later is reported again.
		if vals["cache_usd"] > 0 {
			if _, ok := unmeasured[a]; ok {
				_ = g.State.ClearReported(ctx, schema.KindCacheUnmeasured, a)
				delete(unmeasured, a)
			}
		}
		before := vals["usd"]
		diff := bill.USD - before
		if diff < 0.01 {
			continue
		}
		if err := store.AddMonth(ctx, aiPack, a, now, map[string]float64{"usd": diff, "corrected_usd": diff}); err != nil {
			errs = append(errs, err)
			continue
		}
		recheck[a] = true
		g.emit(ctx, schema.KindCostCorrected, fmt.Sprintf("%s:%s:%s", schema.KindCostCorrected, a, now.Format("20060102T1504")), "account:"+a, version, map[string]any{
			"account": a, "month": st.Month, "total_before_usd": round2(before), "billed_usd": round2(bill.USD), "added_usd": round2(diff),
		})
		if vals["cache_usd"] > 0 || diff <= unmeasuredShare*before || diff < unmeasuredMinUSD {
			continue
		}
		if _, done := unmeasured[a]; done {
			continue
		}
		g.reportCacheUnmeasured(ctx, a, bill, before, start, now, version)
	}
	if len(recheck) > 0 {
		prev := map[string]bool{}
		_, _ = store.GetMeta(ctx, activity.RecheckMeta(aiPack), &prev)
		for a := range prev {
			recheck[a] = true
		}
		if err := store.PutMeta(ctx, activity.RecheckMeta(aiPack), recheck); err != nil {
			errs = append(errs, err)
		}
	}
	if err := store.PutMeta(ctx, metaCorrection, st); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// reportCacheUnmeasured alerts once that an account's AI spend is mostly
// counted from the bill, a day late, because no cache metrics arrive for it
// (count-prompt-cache D5).
func (g *Guard) reportCacheUnmeasured(ctx context.Context, account string, bill BedrockBill, before float64, from, to time.Time, version int64) {
	var regions []string
	if g.Fast.BedrockRegions != nil {
		regions, _ = g.Fast.BedrockRegions(ctx, from, to, account, bill.Services)
	}
	where := "the regions it calls Bedrock in"
	if len(regions) > 0 {
		where = strings.Join(regions, ", ")
	}
	watched := "No region is in the stack's MetricRegions."
	if len(g.Fast.MetricRegions) > 0 {
		watched = "The stack's MetricRegions are " + strings.Join(g.Fast.MetricRegions, ", ") + "."
	}
	g.emit(ctx, schema.KindCacheUnmeasured, fmt.Sprintf("%s:%s:%s", schema.KindCacheUnmeasured, account, to.Format("2006-01")), "account:"+account, version, map[string]any{
		"account": account, "regions": regions, "total_before_usd": round2(before), "billed_usd": round2(bill.USD), "metric_regions": g.Fast.MetricRegions,
	})
	g.alert(ctx, fmt.Sprintf("guardrail: AI spend of %s counted mostly from the bill", account), fmt.Sprintf(
		"The guard estimated account %s's Bedrock spend this month at %.2f USD, but its bill shows %.2f USD, so the guard raised the month total to the bill. The difference is most likely prompt-cache tokens, which CloudTrail doesn't record: the guard counts them within minutes only from CloudWatch metrics the account shares with this payer account, and none arrived for it. Until they do, its cache use counts toward monthly caps about a day late, and not toward hourly or daily caps. To count it within minutes, link the account's metrics to the observability sink in %s and add those regions to the stack's MetricRegions (see docs/ai-guard.md). %s",
		account, before, bill.USD, where, watched))
	_ = g.State.MarkReported(ctx, schema.KindCacheUnmeasured, account, g.now())
}

func round2(v float64) float64 { return float64(int64(v*100+0.5)) / 100 }

// addAIMonth adds to the snapshot's AI section, per account the last
// correction found Bedrock spend for this month, where its month total came
// from: cache metrics and the correction (count-prompt-cache D5). Like spend,
// it moves all the time, so it is added after the digest is taken.
func (g *Guard) addAIMonth(ctx context.Context, snap map[string]any) {
	ai, ok := snap["ai"].(map[string]any)
	if !ok || g.Fast == nil || g.Fast.Engine == nil {
		return
	}
	store := g.Fast.Engine.Store
	var st correctionState
	if found, err := store.GetMeta(ctx, metaCorrection, &st); err != nil || !found {
		return
	}
	now := g.now().UTC()
	if st.Month != now.Format("2006-01") {
		return
	}
	accounts := make([]string, 0, len(st.Billed))
	for a := range st.Billed {
		accounts = append(accounts, a)
	}
	sort.Strings(accounts)
	month := []map[string]any{}
	for _, a := range accounts {
		vals, err := store.Month(ctx, aiPack, a, now)
		if err != nil {
			return
		}
		month = append(month, map[string]any{
			"account": a, "month_usd": round2(vals["usd"]), "billed_usd": st.Billed[a],
			"cache_metrics_usd": round2(vals["cache_usd"]), "corrected_usd": round2(vals["corrected_usd"]),
		})
	}
	ai["month"] = month
}
