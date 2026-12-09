package activity

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/alphauslabs/aws-spend-guardrail/internal/alerttext"
	"github.com/alphauslabs/aws-spend-guardrail/schema"
)

// Usage is one priced call.
type Usage struct {
	Account string
	Time    time.Time // when CloudTrail recorded the call
	Model   string
	Caller  string
	Region  string
	Calls   int64
	In, Out int64
	USD     float64
	// CacheRead and CacheWrite are prompt-cache tokens, and CacheUSD the part
	// of USD they cost, for usage read from cache metrics (count-prompt-cache
	// D2, D5).
	CacheRead, CacheWrite int64
	CacheUSD              float64
	// Unpriced: the model has no price, and the call was counted at the
	// highest known price (add-unknown-model-policy D4).
	Unpriced bool
	// UnpricedTier is the tier the call named that the tables don't price
	// for its model; it was counted at the model's highest tier price
	// (add-tier-pricing D5).
	UnpricedTier string
	// Unmeasured: the call's records carried no token counts, and it was
	// counted as one call at $0 under ai.unmeasured_calls allow
	// (add-tier-pricing D9).
	Unmeasured bool
}

// Hit is a tripwire firing: cut off at once, no estimate needed.
type Hit struct {
	Account string
	Time    time.Time
	Rule    string // e.g. "model_not_allowed"
	Detail  string
}

// Pack recognizes and prices records for one kind of spend.
type Pack interface {
	// Wants reports whether the pack handles a record.
	Wants(r Record) bool
	// Evaluate prices a record or fires a tripwire. Either may be nil.
	Evaluate(r Record) (*Usage, *Hit)
}

// Caps are an account's spend caps in USD; zero means no cap.
type Caps struct {
	Hourly, Daily, Monthly float64
	Enforce                bool // false: dry-run
}

// PackRun is one pack as configured for a tick.
type PackRun struct {
	Name     string // "ai"
	Pack     Pack
	PolicyID string // the pack's deny SCP
	// CapsFor returns the account's caps, and whether any scope covers it.
	CapsFor func(account string) (Caps, bool)
	// Enforce reports whether a tripwire cutoff attaches the policy for an
	// account no scope covers.
	DefaultEnforce bool
	Lifts          map[string]bool
	// Detail is added to every cutoff and would-cutoff event, e.g. the price
	// version in use.
	Detail map[string]any
}

// Totals are an account's estimated spend for one pack.
type Totals struct {
	Hour, Day, Month float64
}

// Cutoff is an account cut off (or that would be, in dry-run) by a pack.
type Cutoff struct {
	ID       string    `json:"id"`
	Pack     string    `json:"pack"`
	Account  string    `json:"account"`
	At       time.Time `json:"at"`
	Rule     string    `json:"rule"`              // hourly_cap, daily_cap, monthly_cap, or a tripwire
	CapUSD   float64   `json:"cap_usd,omitempty"` // the cap passed, for cap rules
	Detail   string    `json:"detail"`
	Attached bool      `json:"attached"` // false: dry-run
}

// Summary is one account and model's usage for an hour.
type Summary struct {
	Account string
	Model   string
	Calls   int64
	In, Out int64
	USD     float64
}

// Store keeps the engine's state.
type Store interface {
	// AddUsage adds a priced call to the minute, hour-by-model, day and month
	// counters of its account.
	AddUsage(ctx context.Context, pack string, u Usage) error
	Totals(ctx context.Context, pack, account string, now time.Time) (Totals, error)
	// AddMonth adds values to an account's month counter only, as the
	// correction from the bill does (count-prompt-cache D4): "usd" raises
	// the month total. Month reads the counter's values.
	AddMonth(ctx context.Context, pack, account string, at time.Time, vals map[string]float64) error
	Month(ctx context.Context, pack, account string, at time.Time) (map[string]float64, error)
	HourSummaries(ctx context.Context, pack string, hour time.Time) ([]Summary, error)
	Cutoffs(ctx context.Context, pack string) ([]Cutoff, error)
	PutCutoff(ctx context.Context, c Cutoff) error
	DeleteCutoff(ctx context.Context, pack, account string) error
	// GetMeta and PutMeta keep small engine state (reader position, stall
	// status, last summary hour) as JSON under a name.
	GetMeta(ctx context.Context, name string, v any) (bool, error)
	PutMeta(ctx context.Context, name string, v any) error
}

// Policies attaches and detaches a pack's deny policy on an account.
type Policies interface {
	Attach(ctx context.Context, policyID, account string) error
	Detach(ctx context.Context, policyID, account string) error
	// AttachedTo lists the accounts a policy is attached to (fix-cutoff-drift).
	AttachedTo(ctx context.Context, policyID string) (map[string]bool, error)
}

// Engine runs the fast path once per tick.
type Engine struct {
	Reader *Reader
	// Metrics read mantle usage and prompt-cache tokens, one reader per region
	// and kind (add-mantle-usage D1, count-prompt-cache D2).
	Metrics  []*MetricsReader
	Store    Store
	Policies Policies
	// Emit records an inbox event; Alert publishes a local alert. Neither
	// waits on Jennah.
	Emit  func(ctx context.Context, kind, id, scope string, detail map[string]any)
	Alert func(ctx context.Context, subject, msg string)
	Now   func() time.Time
}

// Event kinds the engine emits, defined with the inbox layout.
const (
	KindCutoff       = schema.KindCutoff
	KindWouldCutoff  = schema.KindWouldCutoff
	KindLift         = schema.KindCutoffLift
	KindTrailStall   = schema.KindTrailStall
	KindTrailResume  = schema.KindTrailResume
	KindUsage        = schema.KindUsage
	KindUnpriced     = schema.KindUnpricedModel
	KindUnpricedTier = schema.KindUnpricedTier
	KindUnmeasured   = schema.KindUnmeasuredCall
	KindDrift        = schema.KindDrift
)

// DetachedGrace is how long after attaching a cutoff the engine trusts it
// without seeing it listed, as AWS's listing can lag (fix-cutoff-drift).
const DetachedGrace = 5 * time.Minute

// StallAfter is how long without a new trail file before alerting.
const StallAfter = 30 * time.Minute

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now().UTC()
	}
	return time.Now().UTC()
}

// Tick reads new trail records, updates totals, cuts off or lifts, and
// writes hourly summaries. It never waits on Jennah.
func (e *Engine) Tick(ctx context.Context, runs []PackRun) error {
	now := e.now()
	var errs []error

	records, readErr := e.Reader.ReadNew(ctx, now)
	e.trackStall(ctx, now, readErr)
	for _, k := range e.Reader.Bad() {
		e.Alert(ctx, "guardrail: unreadable trail file", "The trail file "+k+" could not be parsed and was skipped; calls recorded in it are not counted.")
	}
	if readErr != nil {
		errs = append(errs, readErr)
	}
	read := e.readMetrics(ctx, now, &records)
	tiers, tiersErr := e.joinStreamTiers(ctx, now, records)
	if tiersErr != nil {
		errs = append(errs, tiersErr)
	}
	profiles, profilesErr := e.resolveProfiles(ctx, now, records)
	if profilesErr != nil {
		errs = append(errs, profilesErr)
	}

	var usageErr error
	unpriced := map[string]map[string]Usage{} // per pack: the first counted call of each unpriced model
	firsts := map[string]map[string]Usage{}   // per report: the first usage of each key (add-tier-pricing D5, D9)
	first := func(report, key string, u Usage) {
		if firsts[report] == nil {
			firsts[report] = map[string]Usage{}
		}
		if _, seen := firsts[report][key]; !seen {
			firsts[report][key] = u
		}
	}
	for _, run := range runs {
		hits := map[string]Hit{}
		active := map[string]bool{}
		for _, r := range records {
			if !run.Pack.Wants(r) {
				continue
			}
			u, h := run.Pack.Evaluate(r)
			if u != nil {
				if err := e.Store.AddUsage(ctx, run.Name, *u); err != nil {
					errs = append(errs, err)
					usageErr = err
				}
				active[u.Account] = true
				if u.Unpriced {
					if unpriced[run.Name] == nil {
						unpriced[run.Name] = map[string]Usage{}
					}
					if _, seen := unpriced[run.Name][u.Model]; !seen {
						unpriced[run.Name][u.Model] = *u
					}
				}
				if u.UnpricedTier != "" {
					first(KindUnpricedTier+"."+run.Name, u.Model+" "+u.UnpricedTier, *u)
				}
				if u.Unmeasured {
					first(KindUnmeasured+"."+run.Name, u.Account+" "+u.Model, *u)
				}
			}
			if h != nil {
				if _, seen := hits[h.Account]; !seen {
					hits[h.Account] = *h
				}
			}
		}
		recheck := map[string]bool{}
		if _, err := e.Store.GetMeta(ctx, RecheckMeta(run.Name), &recheck); err != nil {
			errs = append(errs, err)
		}
		for a := range recheck {
			active[a] = true
		}
		if err := e.evaluate(ctx, run, now, active, hits); err != nil {
			errs = append(errs, err)
		} else if len(recheck) > 0 {
			if err := e.Store.PutMeta(ctx, RecheckMeta(run.Name), map[string]bool{}); err != nil {
				errs = append(errs, err)
			}
		}
		if err := e.lifts(ctx, run, now); err != nil {
			errs = append(errs, err)
		}
		if err := e.summaries(ctx, run, now); err != nil {
			errs = append(errs, err)
		}
	}
	// Move the reader on only once every priced call is stored; otherwise the
	// same files are read again next tick. After a partial failure some calls
	// are counted twice, which can only cut off sooner, never later.
	if usageErr == nil {
		for _, run := range runs {
			if err := e.reportUnpriced(ctx, run, unpriced[run.Name], profiles); err != nil {
				errs = append(errs, err)
			}
			if err := e.reportUnpricedTiers(ctx, run, firsts[KindUnpricedTier+"."+run.Name]); err != nil {
				errs = append(errs, err)
			}
			if err := e.reportUnmeasured(ctx, run, firsts[KindUnmeasured+"."+run.Name]); err != nil {
				errs = append(errs, err)
			}
		}
		if tiersErr == nil {
			if err := tiers.save(ctx); err != nil {
				errs = append(errs, err)
			}
		}
		if profilesErr == nil {
			if err := profiles.save(ctx); err != nil {
				errs = append(errs, err)
			}
		}
		if err := e.noteUltrafast(ctx, now, records); err != nil {
			errs = append(errs, err)
		}
		if err := e.Reader.Commit(ctx); err != nil {
			errs = append(errs, err)
		}
		for _, m := range read {
			if err := m.Commit(ctx); err != nil {
				errs = append(errs, err)
			}
		}
	}
	e.trackCounting(ctx, now, usageErr)
	return errors.Join(errs...)
}

// RecheckMeta names a pack's accounts whose caps the next tick checks even
// without new usage, as after a correction raised a month total
// (count-prompt-cache D4).
func RecheckMeta(pack string) string { return "recheck." + pack }

func (e *Engine) evaluate(ctx context.Context, run PackRun, now time.Time, active map[string]bool, hits map[string]Hit) error {
	existing, err := e.Store.Cutoffs(ctx, run.Name)
	if err != nil {
		return fmt.Errorf("read cutoffs: %w", err)
	}
	cut := map[string]Cutoff{}
	for _, c := range existing {
		cut[c.Account] = c
	}
	var errs []error
	accounts := map[string]bool{}
	for a := range active {
		accounts[a] = true
	}
	for a := range hits {
		accounts[a] = true
	}
	for _, acct := range sortedKeys(accounts) {
		if c, ok := cut[acct]; ok && c.Attached {
			continue // already cut off
		}
		caps, covered := run.CapsFor(acct)
		enforce := run.DefaultEnforce
		if covered {
			enforce = caps.Enforce
		}
		var c *Cutoff
		if h, ok := hits[acct]; ok {
			c = &Cutoff{Rule: h.Rule, Detail: h.Detail}
		} else if covered {
			t, err := e.Store.Totals(ctx, run.Name, acct, now)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			for _, chk := range []struct {
				rule       string
				cap, total float64
			}{{"hourly_cap", caps.Hourly, t.Hour}, {"daily_cap", caps.Daily, t.Day}, {"monthly_cap", caps.Monthly, t.Month}} {
				if chk.cap > 0 && chk.total > chk.cap {
					c = &Cutoff{Rule: chk.rule, CapUSD: chk.cap, Detail: fmt.Sprintf("estimated %s %.2f USD, cap %.2f USD", strings.TrimSuffix(chk.rule, "_cap"), chk.total, chk.cap)}
					break
				}
			}
		}
		if c == nil {
			continue
		}
		if prev, ok := cut[acct]; ok && !prev.Attached && !enforce && prev.Rule == c.Rule && now.Sub(prev.At) < time.Hour {
			continue // dry-run already reported this within the hour
		}
		c.ID = fmt.Sprintf("%s:%s:%s", run.Name, acct, now.Format("20060102T1504"))
		c.Pack, c.Account, c.At, c.Attached = run.Name, acct, now, enforce
		if enforce {
			if err := e.Policies.Attach(ctx, run.PolicyID, acct); err != nil {
				errs = append(errs, fmt.Errorf("cut off %s: %w", acct, err))
				e.Alert(ctx, fmt.Sprintf("guardrail: could not cut off %s", acct), alerttext.WithError(fmt.Sprintf("The %s pack tried to cut off account %s (%s) and failed, so its AI access is not blocked. It tries again on the next run.", run.Name, acct, c.Detail), err))
				continue
			}
		}
		if err := e.Store.PutCutoff(ctx, *c); err != nil {
			errs = append(errs, err)
		}
		kind, verb := KindCutoff, "cut off"
		if !enforce {
			kind, verb = KindWouldCutoff, "would be cut off (dry-run)"
		}
		ev := map[string]any{"cutoff_id": c.ID, "pack": run.Name, "account": acct, "rule": c.Rule, "detail": c.Detail, "cap_usd": c.CapUSD}
		for k, v := range run.Detail {
			ev[k] = v
		}
		e.Emit(ctx, kind, c.ID, "account:"+acct, ev)
		e.Alert(ctx, fmt.Sprintf("guardrail: %s %s", acct, verb), fmt.Sprintf("The %s pack: account %s %s. Rule %s: %s. Cutoff id %s; to lift it, add it to the config's lifts and approve.", run.Name, acct, verb, c.Rule, c.Detail, c.ID))
	}
	return errors.Join(errs...)
}

// lifts detaches cutoffs named in the config's lifts, or whose cap has since
// been raised.
func (e *Engine) lifts(ctx context.Context, run PackRun, now time.Time) error {
	cuts, err := e.Store.Cutoffs(ctx, run.Name)
	if err != nil {
		return fmt.Errorf("read cutoffs: %w", err)
	}
	var errs []error
	// A cutoff detached outside the guard is a lift (fix-cutoff-drift D1).
	// The policy's accounts are read only while a cutoff is held; a failed
	// read forgets nothing.
	var attached map[string]bool
	for _, c := range cuts {
		if c.Attached {
			if a, err := e.Policies.AttachedTo(ctx, run.PolicyID); err == nil {
				attached = a
			}
			break
		}
	}
	for _, c := range cuts {
		reason := ""
		detached := false
		switch {
		case c.Attached && attached != nil && !attached[c.Account] && now.Sub(c.At) >= DetachedGrace:
			reason, detached = "detached outside the guard", true
		case run.Lifts[c.ID]:
			reason = "lift approved"
		case c.CapUSD > 0:
			caps, _ := run.CapsFor(c.Account)
			cur := map[string]float64{"hourly_cap": caps.Hourly, "daily_cap": caps.Daily, "monthly_cap": caps.Monthly}[c.Rule]
			if cur == 0 || cur > c.CapUSD {
				reason = "cap raised"
			}
		case !c.Attached && now.Sub(c.At) >= time.Hour:
			// A dry-run record only dedupes reports; let it expire.
			if err := e.Store.DeleteCutoff(ctx, run.Name, c.Account); err != nil {
				errs = append(errs, err)
			}
			continue
		}
		if reason == "" {
			continue
		}
		if c.Attached && !detached {
			if err := e.Policies.Detach(ctx, run.PolicyID, c.Account); err != nil {
				errs = append(errs, fmt.Errorf("lift %s: %w", c.ID, err))
				continue
			}
		}
		if err := e.Store.DeleteCutoff(ctx, run.Name, c.Account); err != nil {
			errs = append(errs, err)
			continue
		}
		if detached {
			e.Emit(ctx, KindLift, KindLift+":"+c.ID, "account:"+c.Account, map[string]any{"cutoff_id": c.ID, "pack": run.Name, "account": c.Account, "reason": reason})
			e.Emit(ctx, KindDrift, "drift:"+c.ID+":detached", "account:"+c.Account, map[string]any{"what": run.Name + " cutoff policy detached outside the guard", "cutoff_id": c.ID})
			e.Alert(ctx, fmt.Sprintf("guardrail: %s cutoff detached by hand", c.Account),
				fmt.Sprintf("The %s cutoff policy was detached from account %s outside the guard, so the guard counts cutoff %s as lifted. It watches the account again and cuts it off again on a new breach. If that was an emergency lift, bring the config in line once you can publish, and tell the approvers why.", run.Name, c.Account, c.ID))
			continue
		}
		if c.Attached {
			e.Emit(ctx, KindLift, KindLift+":"+c.ID, "account:"+c.Account, map[string]any{"cutoff_id": c.ID, "pack": run.Name, "account": c.Account, "reason": reason})
			e.Alert(ctx, fmt.Sprintf("guardrail: %s cutoff lifted", c.Account), fmt.Sprintf("The %s pack lifted cutoff %s on account %s: %s.", run.Name, c.ID, c.Account, reason))
		}
	}
	return errors.Join(errs...)
}

// SummaryDelay is how long after an hour ends its summaries are written, so
// trail files that land late are counted.
const SummaryDelay = 10 * time.Minute

func (e *Engine) summaries(ctx context.Context, run PackRun, now time.Time) error {
	hour := now.Add(-SummaryDelay).Truncate(time.Hour).Add(-time.Hour)
	var last time.Time
	name := "summary." + run.Name
	if _, err := e.Store.GetMeta(ctx, name, &last); err != nil {
		return err
	}
	if !last.Before(hour) {
		return nil
	}
	sums, err := e.Store.HourSummaries(ctx, run.Name, hour)
	if err != nil {
		return err
	}
	for _, s := range sums {
		e.Emit(ctx, KindUsage, fmt.Sprintf("%s:%s:%s:%s:%s", KindUsage, run.Name, s.Account, s.Model, hour.Format("2006010215")), "account:"+s.Account,
			map[string]any{"pack": run.Name, "account": s.Account, "model": s.Model, "hour": hour.Format(time.RFC3339), "calls": s.Calls, "input_tokens": s.In, "output_tokens": s.Out, "estimated_usd": s.USD})
	}
	return e.Store.PutMeta(ctx, name, hour)
}

type stallState struct {
	LastFile time.Time `json:"last_file"`
	Stalled  bool      `json:"stalled"`
	// Backlog is how many listed files the last run left unread at a limit
	// (bound-trail-reading D4).
	Backlog int `json:"backlog,omitempty"`
}

func (e *Engine) trackStall(ctx context.Context, now time.Time, readErr error) {
	var st stallState
	if ok, _ := e.Store.GetMeta(ctx, "stall", &st); !ok {
		st.LastFile = now // first run: start the clock now
	}
	if t := e.Reader.LastFile(); !t.IsZero() && t.After(st.LastFile) {
		st.LastFile = t
	}
	st.Backlog = e.Reader.Backlog()
	switch {
	case st.Stalled && now.Sub(st.LastFile) < StallAfter && readErr == nil:
		st.Stalled = false
		e.Emit(ctx, KindTrailResume, KindTrailResume+":"+now.Format("20060102T1504"), "", map[string]any{"at": now.Format(time.RFC3339)})
		e.Alert(ctx, "guardrail: trail resumed", "New CloudTrail files are arriving again; the fast packs are watching spend.")
	case !st.Stalled && (now.Sub(st.LastFile) >= StallAfter || isAccessError(readErr)):
		st.Stalled = true
		id := KindTrailStall + ":" + now.Format("20060102T1504")
		if d, ok := accessDenial(readErr); ok {
			// Access denied: say what was refused and what to check, with one
			// raw error on the last line (fix-trail-access-alert).
			e.Emit(ctx, KindTrailStall, id, "", map[string]any{"cause": d.cause(), "error": d.firstErr().Error(), "files": d.Files, "last_file": st.LastFile.Format(time.RFC3339)})
			e.Alert(ctx, "guardrail: trail stalled", alerttext.WithError("The guard can't read the organization trail, so AI spend is not being watched until it can; caps and totals are kept. "+d.cause()+" "+d.check(), d.firstErr()))
			break
		}
		cause := fmt.Sprintf("no new file since %s", st.LastFile.Format(time.RFC3339))
		e.Emit(ctx, KindTrailStall, id, "", map[string]any{"cause": cause, "last_file": st.LastFile.Format(time.RFC3339)})
		e.Alert(ctx, "guardrail: trail stalled", "The organization trail is not being read ("+cause+"). AI spend is not being watched until it resumes; caps and totals are kept.")
	}
	_ = e.Store.PutMeta(ctx, "stall", st)
}

type countingState struct {
	Failing bool      `json:"failing"`
	Since   time.Time `json:"since,omitempty"`
}

// trackCounting alerts once when the engine can't store priced calls, and
// again when it can.
func (e *Engine) trackCounting(ctx context.Context, now time.Time, usageErr error) {
	var st countingState
	if _, err := e.Store.GetMeta(ctx, "counting", &st); err != nil {
		return
	}
	switch {
	case usageErr != nil && !st.Failing:
		st = countingState{Failing: true, Since: now}
		e.Alert(ctx, "guardrail: AI spend not counted", alerttext.WithError("The guard reads the trail but can't store the spend of the calls in it, so caps are not being checked against new calls. It reads the same files again on every run until storing works, so no call is lost; a call may be counted twice, which can only cut off sooner.", usageErr))
	case usageErr == nil && st.Failing:
		e.Alert(ctx, "guardrail: AI spend counted again", fmt.Sprintf("The guard stores the spend of new calls again, after failing since %s. The calls from that time are counted now.", st.Since.Format(time.RFC3339)))
		st = countingState{}
	default:
		return
	}
	_ = e.Store.PutMeta(ctx, "counting", st)
}

// isAccessError reports whether a read failed for lack of permission, as when
// a bucket or key policy changes.
func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// UnpricedPack is a pack that can count calls to models with no price
// (add-unknown-model-policy): it says whether a model is priced, and the
// rates it counts unpriced models at.
type UnpricedPack interface {
	Priced(model string) bool
	UnknownRates() (inPer1K, outPer1K float64)
}

// unpricedSeen is a model the engine already reported as counted without a
// price.
type unpricedSeen struct {
	Account string    `json:"account"`
	At      time.Time `json:"at"`
}

// reportUnpriced reports each model counted without a price once: an
// unpriced_model event and an alert, the first time it is counted. Models the
// pack now prices are forgotten, so one that loses its price again is
// reported again (add-unknown-model-policy D5). It runs only when the tick's
// usage was stored, just before the reader commits, so a failed tick reports
// again rather than never.
func (e *Engine) reportUnpriced(ctx context.Context, run PackRun, counted map[string]Usage, profiles *appProfiles) error {
	pricer, ok := run.Pack.(UnpricedPack)
	if !ok {
		return nil
	}
	name := "unpriced." + run.Name
	seen := map[string]unpricedSeen{}
	if _, err := e.Store.GetMeta(ctx, name, &seen); err != nil {
		return fmt.Errorf("read %s: %w", name, err)
	}
	changed := false
	for m, info := range seen {
		if pricer.Priced(m) {
			delete(seen, m)
			changed = true
			continue
		}
		if resolved, ok := profiles.modelFor(info.Account, m); ok && pricer.Priced(resolved) {
			delete(seen, m)
			changed = true
		}
	}
	models := make([]string, 0, len(counted))
	for m := range counted {
		models = append(models, m)
	}
	sort.Strings(models)
	in, out := pricer.UnknownRates()
	for _, m := range models {
		if _, ok := seen[m]; ok {
			continue
		}
		u := counted[m]
		seen[m] = unpricedSeen{Account: u.Account, At: u.Time}
		changed = true
		e.Emit(ctx, KindUnpriced, fmt.Sprintf("%s:%s:%s", KindUnpriced, run.Name, m), "account:"+u.Account, map[string]any{
			"pack": run.Name, "model": m, "account": u.Account, "caller": u.Caller, "region": u.Region,
			"input_per_1k": in, "output_per_1k": out, "unknown_models": "count",
		})
		e.Alert(ctx, fmt.Sprintf("guardrail: model %s has no price", m), fmt.Sprintf(
			"Account %s called %s, which has no price. The %s pack counts calls to it at the highest known price, %s USD input and %s USD output per 1,000 tokens, against the account's caps, so its spend is likely overestimated. Price it for every guard with guardrail prices publish --overrides FILE --note TEXT, or for this payer org in the config's ai.prices.",
			u.Account, m, run.Name, decimal(in), decimal(out)))
	}
	if !changed {
		return nil
	}
	return e.Store.PutMeta(ctx, name, seen)
}

func decimal(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
