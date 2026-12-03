package guard

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/alphauslabs/aws-spend-guardrail/internal/activity"
	"github.com/alphauslabs/aws-spend-guardrail/schema"
)

const correctDoc = `{"payer_account_id":"` + payer + `","scopes":[{"account_id":"111122223333","ceiling_usd":5000}],"ai":{"scopes":[{"account_id":"111122223333","monthly_usd":1000,"mode":"enforce"},{"account_id":"444455556666","monthly_usd":5000}]}}`

func monthOf(t *testing.T, h *harness, account string) map[string]float64 {
	t.Helper()
	v, err := h.g.Fast.Engine.Store.Month(context.Background(), aiPack, account, h.now)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// The daily correction raises a month total to the Bedrock bill, never lowers
// one, is idempotent, has the next tick check the raised account's caps, and
// alerts once when the bill shows mostly what cache metrics didn't
// (count-prompt-cache D4, D5).
func TestCorrectionRaisesTheMonthTotal(t *testing.T) {
	h := coverageHarness(t)
	k := withFast(t, h)
	h.publish(correctDoc)
	h.pull()
	store := h.g.Fast.Engine.Store
	ctx := context.Background()
	for a, usd := range map[string]float64{"111122223333": 400, "444455556666": 1000} {
		if err := store.AddUsage(ctx, aiPack, activity.Usage{Account: a, Time: h.now, Model: "anthropic.claude-opus-5-5", Calls: 1, USD: usd}); err != nil {
			t.Fatal(err)
		}
	}
	bills := map[string]BedrockBill{
		"111122223333": {USD: 1600, Services: []string{"Claude Opus 5.5 (Amazon Bedrock Edition)"}},
		"444455556666": {USD: 1100, Services: []string{"Amazon Bedrock"}},
	}
	var billErr error
	h.g.Fast.BedrockCost = func(context.Context, time.Time, time.Time) (map[string]BedrockBill, error) { return bills, billErr }
	h.g.Fast.BedrockRegions = func(_ context.Context, _, _ time.Time, account string, services []string) ([]string, error) {
		if account != "111122223333" || len(services) != 1 {
			t.Errorf("regions read for %s %v", account, services)
		}
		return []string{"ap-northeast-1"}, nil
	}

	daily(h)
	if m := monthOf(t, h, "111122223333"); m["usd"] != 1600 || m["corrected_usd"] != 1200 {
		t.Fatalf("raised to the bill: %v", m)
	}
	if m := monthOf(t, h, "444455556666"); m["usd"] != 1100 || m["corrected_usd"] != 100 {
		t.Fatalf("second account: %v", m)
	}
	if got := eventsOf(h, schema.KindCostCorrected); len(got) != 2 {
		t.Fatalf("cost_corrected events %v", got)
	}
	// Only the account whose total grew by more than a quarter, with no
	// cache metrics, is reported, naming its region.
	if got := eventsOf(h, schema.KindCacheUnmeasured); len(got) != 1 || !strings.Contains(got[0], "111122223333") {
		t.Fatalf("cache_unmeasured events %v", got)
	}
	if !h.alerts.has("AI spend of 111122223333 counted mostly from the bill") || !h.alerts.has("observability sink in ap-northeast-1") {
		t.Fatalf("alerts %v", h.alerts.list)
	}
	hb := h.lastHeartbeat()
	month, _ := hb["ai"].(map[string]any)["month"].([]any)
	if len(month) != 2 || month[0].(map[string]any)["corrected_usd"] != 1200.0 || month[0].(map[string]any)["cache_metrics_usd"] != 0.0 {
		t.Fatalf("heartbeat month %v", month)
	}

	// The next tick checks 111122223333's monthly cap against the raised
	// total, with no new call, and cuts it off.
	h.trail()
	if !k.policies.Attached["p-ai/111122223333"] {
		t.Fatalf("not cut off after the correction: %v", k.policies.Calls)
	}

	// The same bill the next run: nothing added, no second alert.
	alerts := len(h.alerts.list)
	daily(h)
	if m := monthOf(t, h, "111122223333"); m["usd"] != 1600 || len(eventsOf(h, schema.KindCostCorrected)) != 2 || len(h.alerts.list) != alerts {
		t.Fatalf("not idempotent: %v, %v", m, eventsOf(h, schema.KindCostCorrected))
	}
	// A bill below the total never lowers it.
	bills["444455556666"] = BedrockBill{USD: 850, Services: []string{"Amazon Bedrock"}}
	daily(h)
	if m := monthOf(t, h, "444455556666"); m["usd"] != 1100 {
		t.Fatalf("lowered: %v", m)
	}
	// A Cost Explorer error leaves the counters alone.
	billErr = errors.New("ThrottlingException")
	bills["444455556666"] = BedrockBill{USD: 9000}
	if err := h.g.Daily(ctx); err == nil || !strings.Contains(err.Error(), "Bedrock bill") {
		t.Fatalf("daily: %v", err)
	}
	if m := monthOf(t, h, "444455556666"); m["usd"] != 1100 {
		t.Fatalf("changed on an error: %v", m)
	}
}

// Cache metrics for an account clear its report, so losing them later is
// reported again (count-prompt-cache D5).
func TestCacheMetricsClearTheUnmeasuredReport(t *testing.T) {
	h := coverageHarness(t)
	withFast(t, h)
	h.publish(correctDoc)
	h.pull()
	ctx := context.Background()
	h.g.Fast.BedrockCost = func(context.Context, time.Time, time.Time) (map[string]BedrockBill, error) {
		return map[string]BedrockBill{"111122223333": {USD: 500}, "444455556666": {USD: 0.09}}, nil
	}
	daily(h) // a total of 0 raised to 500: reported
	// 444455556666 went from 0 to 0.09 USD: more than a quarter, but under
	// the 5 USD minimum, so not reported.
	if r, _ := h.g.State.Reported(ctx, schema.KindCacheUnmeasured); len(r) != 1 {
		t.Fatalf("reported %v", r)
	}
	if err := h.g.Fast.Engine.Store.AddUsage(ctx, aiPack, activity.Usage{Account: "111122223333", Time: h.now, Model: "m", USD: 1, CacheUSD: 1}); err != nil {
		t.Fatal(err)
	}
	daily(h)
	if r, _ := h.g.State.Reported(ctx, schema.KindCacheUnmeasured); len(r) != 0 {
		t.Fatalf("still reported once cache metrics arrived: %v", r)
	}
}
