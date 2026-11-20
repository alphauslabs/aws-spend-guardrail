package activity

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/alphauslabs/aws-spend-guardrail/internal/alerttext"
)

// Caller caps (add-caller-caps): a role or IAM user named in an AI scope has
// its own totals in each account, and passing one of its caps cuts off that
// caller only, through the caller cutoff policies on the organization root.

// CallerPolicies keeps the caller cutoff policies (add-caller-caps D5, D6).
type CallerPolicies interface {
	// Slots is how many caller cutoff policies there are.
	Slots() int
	// Fits reports whether one policy can deny all these unique ids within
	// AWS's size limit.
	Fits(ids []string) bool
	// Sync makes each policy deny the unique ids of the enforced caller
	// cutoffs placed in it, attached to the root while it denies any. It is
	// called on every tick, and writes only what changed.
	Sync(ctx context.Context, cutoffs []Cutoff) error
}

// CallerPack is the store name of a pack's caller cutoffs.
func CallerPack(pack string) string { return pack + "-caller" }

// seenCallers is, per account and caller key, the unique ids a tick's priced
// calls carried ("" for a call without one).
type seenCallers map[string]map[string]map[string]bool

func (s seenCallers) add(acct, key, id string) {
	if s[acct] == nil {
		s[acct] = map[string]map[string]bool{}
	}
	if s[acct][key] == nil {
		s[acct][key] = map[string]bool{}
	}
	s[acct][key][id] = true
}

// callerWords names a caller key in text: "role app-chatbot".
func callerWords(key string) string { return strings.Replace(key, "/", " ", 1) }

func (e *Engine) callerFailed(ctx context.Context, err error) {
	var st struct{ Failing bool }
	_, _ = e.Store.GetMeta(ctx, "callerpolicies.failing", &st)
	if !st.Failing {
		e.Alert(ctx, "guardrail: caller cutoff policies not updated", alerttext.WithError("The guard can't write or attach the caller cutoff policies, so caller cutoffs or lifts may not be in force. It tries again on every run.", err))
		_ = e.Store.PutMeta(ctx, "callerpolicies.failing", struct{ Failing bool }{true})
	}
}

func (e *Engine) callerSynced(ctx context.Context) {
	var st struct{ Failing bool }
	if ok, _ := e.Store.GetMeta(ctx, "callerpolicies.failing", &st); ok && st.Failing {
		e.Alert(ctx, "guardrail: caller cutoff policies updated again", "The guard keeps the caller cutoff policies in step with its caller cutoffs again.")
		_ = e.Store.PutMeta(ctx, "callerpolicies.failing", struct{ Failing bool }{false})
	}
}

// evaluateCallers checks the caps of each named caller seen this tick, cuts
// off those past a cap, adds unique ids new to a cut-off caller, lifts, and
// keeps the caller cutoff policies in step.
func (e *Engine) evaluateCallers(ctx context.Context, run PackRun, now time.Time, seen seenCallers) error {
	if run.CallersFor == nil {
		return nil
	}
	pack := CallerPack(run.Name)
	existing, err := e.Store.Cutoffs(ctx, pack)
	if err != nil {
		return fmt.Errorf("read caller cutoffs: %w", err)
	}
	accounts, err := e.Store.Cutoffs(ctx, run.Name)
	if err != nil {
		return fmt.Errorf("read cutoffs: %w", err)
	}
	accountCut := map[string]bool{}
	for _, c := range accounts {
		if c.Attached {
			accountCut[c.Account] = true
		}
	}
	cuts := map[string]Cutoff{}
	for _, c := range existing {
		cuts[c.Key()] = c
	}
	var errs []error

	acctList := make([]string, 0, len(seen))
	for a := range seen {
		acctList = append(acctList, a)
	}
	sort.Strings(acctList)
	for _, acct := range acctList {
		named := run.CallersFor(acct)
		keys := make([]string, 0, len(seen[acct]))
		for k := range seen[acct] {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, key := range keys {
			caps, ok := named[key]
			if !ok {
				continue
			}
			ids := sortedKeys(seen[acct][key])
			if ids[0] == "" {
				ids = ids[1:]
			}
			ck := CallerTotalsKey(acct, key)
			if prev, ok := cuts[ck]; ok && prev.Attached {
				// Already cut off: a call can still come from an id the policy
				// doesn't hold, after the role was created again (D4).
				if err := e.addCallerIDs(ctx, run, acct, prev, ids, cuts, now); err != nil {
					errs = append(errs, err)
				}
				continue
			}
			if accountCut[acct] {
				continue // the whole account is cut off already
			}
			t, err := e.Store.Totals(ctx, run.Name, ck, now)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			var c *Cutoff
			for _, chk := range []struct {
				rule       string
				cap, total float64
			}{{"hourly_cap", caps.Hourly, t.Hour}, {"daily_cap", caps.Daily, t.Day}, {"monthly_cap", caps.Monthly, t.Month}} {
				if chk.cap > 0 && chk.total > chk.cap {
					c = &Cutoff{Rule: chk.rule, CapUSD: chk.cap, Detail: fmt.Sprintf("%s: estimated %s %.2f USD, cap %.2f USD", callerWords(key), strings.TrimSuffix(chk.rule, "_cap"), chk.total, chk.cap)}
					break
				}
			}
			if c == nil {
				continue
			}
			if prev, ok := cuts[ck]; ok && !prev.Attached && !caps.Enforce && prev.Rule == c.Rule && now.Sub(prev.At) < time.Hour {
				continue // dry-run already reported this within the hour
			}
			c.ID = fmt.Sprintf("%s:%s:%s:%s", run.Name, acct, now.Format("20060102T1504"), key)
			c.Pack, c.Account, c.Caller, c.At, c.Attached, c.UniqueIDs = pack, acct, key, now, caps.Enforce, ids
			if caps.Enforce {
				why := ""
				switch {
				case len(ids) == 0:
					why = "its calls carry no unique IAM id to deny it by"
				default:
					c.Policy = placeCaller(run.CallerPolicies, cuts, ids)
					if c.Policy == 0 {
						why = "the caller cutoff policies are full"
					}
				}
				if why != "" {
					if err := e.cutCallerAccount(ctx, run, acct, key, c, why, now); err != nil {
						errs = append(errs, err)
					}
					accountCut[acct] = true
					continue
				}
			}
			if err := e.Store.PutCutoff(ctx, *c); err != nil {
				errs = append(errs, err)
				continue
			}
			cuts[ck] = *c
			e.reportCallerCutoff(ctx, run, *c)
		}
	}

	if err := e.callerLifts(ctx, run, now, cuts); err != nil {
		errs = append(errs, err)
	}
	if run.CallerPolicies != nil {
		var held []Cutoff
		for _, c := range cuts {
			if c.Attached && c.Policy > 0 {
				held = append(held, c)
			}
		}
		sort.Slice(held, func(i, j int) bool { return held[i].Key() < held[j].Key() })
		if err := run.CallerPolicies.Sync(ctx, held); err != nil {
			e.callerFailed(ctx, err)
			errs = append(errs, fmt.Errorf("caller cutoff policies: %w", err))
		} else {
			e.callerSynced(ctx)
		}
	}
	return errors.Join(errs...)
}

// placeCaller returns the lowest-numbered policy with room for a caller's ids
// beside the callers already in it, or 0 (D6).
func placeCaller(p CallerPolicies, cuts map[string]Cutoff, ids []string) int {
	if p == nil {
		return 0
	}
	for slot := 1; slot <= p.Slots(); slot++ {
		if p.Fits(append(policyIDs(cuts, slot), ids...)) {
			return slot
		}
	}
	return 0
}

// policyIDs lists the unique ids the enforced cutoffs in one policy deny.
func policyIDs(cuts map[string]Cutoff, slot int) []string {
	var out []string
	for _, c := range cuts {
		if c.Attached && c.Policy == slot {
			out = append(out, c.UniqueIDs...)
		}
	}
	return out
}

// addCallerIDs adds unique ids seen from a cut-off caller to its cutoff,
// keeping its id. When its policy has no room for them, the account is cut off
// instead.
func (e *Engine) addCallerIDs(ctx context.Context, run PackRun, acct string, c Cutoff, ids []string, cuts map[string]Cutoff, now time.Time) error {
	have := map[string]bool{}
	for _, id := range c.UniqueIDs {
		have[id] = true
	}
	var add []string
	for _, id := range ids {
		if !have[id] {
			add = append(add, id)
		}
	}
	if len(add) == 0 {
		return nil
	}
	if run.CallerPolicies == nil || !run.CallerPolicies.Fits(append(policyIDs(cuts, c.Policy), add...)) {
		ac := &Cutoff{Rule: c.Rule, CapUSD: c.CapUSD, Detail: c.Detail}
		return e.cutCallerAccount(ctx, run, acct, c.Caller, ac, "its caller cutoff policy has no room for its new unique IAM id", now)
	}
	c.UniqueIDs = append(append([]string{}, c.UniqueIDs...), add...)
	sort.Strings(c.UniqueIDs)
	if err := e.Store.PutCutoff(ctx, c); err != nil {
		return err
	}
	cuts[c.Key()] = c
	e.Emit(ctx, KindCallerID, fmt.Sprintf("%s:%s", c.ID, strings.Join(add, ",")), "account:"+acct,
		map[string]any{"cutoff_id": c.ID, "account": acct, "caller": c.Caller, "added_ids": add})
	e.Alert(ctx, fmt.Sprintf("guardrail: %s in %s denied again", callerWords(c.Caller), acct),
		fmt.Sprintf("Calls from %s in account %s came with a unique IAM id its cutoff %s didn't hold, as when a role is deleted and created again with the same name. The guard added it to the cutoff, so those calls are refused within minutes.", callerWords(c.Caller), acct, c.ID))
	return nil
}

// cutCallerAccount cuts off a caller's whole account when the caller itself
// can't be cut off, naming the caller and why (D6). Failing open isn't an
// option: the caller's cap has passed.
func (e *Engine) cutCallerAccount(ctx context.Context, run PackRun, acct, key string, c *Cutoff, why string, now time.Time) error {
	ac := &Cutoff{Rule: c.Rule, CapUSD: 0, Detail: fmt.Sprintf("%s; the whole account is cut off because %s", c.Detail, why)}
	return e.cutAccount(ctx, run, acct, ac, true, now, map[string]any{"caller": key, "caller_kind": strings.SplitN(key, "/", 2)[0], "caller_cutoff_failed": why})
}

func (e *Engine) reportCallerCutoff(ctx context.Context, run PackRun, c Cutoff) {
	kind, verb := KindCutoff, "cut off"
	if !c.Attached {
		kind, verb = KindWouldCutoff, "would be cut off (dry-run)"
	}
	kindName, name, _ := strings.Cut(c.Caller, "/")
	ev := map[string]any{"cutoff_id": c.ID, "pack": run.Name, "account": c.Account, "caller": c.Caller, "caller_kind": kindName, "caller_name": name,
		"rule": c.Rule, "detail": c.Detail, "cap_usd": c.CapUSD, "unique_ids": c.UniqueIDs}
	if c.Policy > 0 {
		ev["policy"] = c.Policy
	}
	for k, v := range run.Detail {
		ev[k] = v
	}
	e.Emit(ctx, kind, c.ID, "account:"+c.Account, ev)
	e.Alert(ctx, fmt.Sprintf("guardrail: %s in %s %s", callerWords(c.Caller), c.Account, verb),
		fmt.Sprintf("The %s pack: %s in account %s %s; the account's other callers are not. Rule %s: %s. Cutoff id %s; to lift it, add it to the config's lifts and approve.", run.Name, callerWords(c.Caller), c.Account, verb, c.Rule, c.Detail, c.ID))
}

// callerLifts lifts caller cutoffs named in the config's lifts, whose cap was
// raised or removed, or whose caller entry was removed; dry-run records expire
// after an hour.
func (e *Engine) callerLifts(ctx context.Context, run PackRun, now time.Time, cuts map[string]Cutoff) error {
	pack := CallerPack(run.Name)
	keys := make([]string, 0, len(cuts))
	for k := range cuts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var errs []error
	for _, k := range keys {
		c := cuts[k]
		reason := ""
		caps, named := run.CallersFor(c.Account)[c.Caller]
		switch {
		case run.Lifts[c.ID]:
			reason = "lift approved"
		case !named:
			reason = "caller entry removed"
		case c.CapUSD > 0:
			cur := map[string]float64{"hourly_cap": caps.Hourly, "daily_cap": caps.Daily, "monthly_cap": caps.Monthly}[c.Rule]
			if cur == 0 || cur > c.CapUSD {
				reason = "cap raised"
			}
		}
		if !c.Attached && (reason != "" || now.Sub(c.At) >= time.Hour) {
			if err := e.Store.DeleteCutoff(ctx, pack, c.Key()); err != nil {
				errs = append(errs, err)
				continue
			}
			delete(cuts, k)
			continue
		}
		if reason == "" {
			continue
		}
		if err := e.Store.DeleteCutoff(ctx, pack, c.Key()); err != nil {
			errs = append(errs, err)
			continue
		}
		delete(cuts, k)
		e.Emit(ctx, KindLift, KindLift+":"+c.ID, "account:"+c.Account, map[string]any{"cutoff_id": c.ID, "pack": run.Name, "account": c.Account, "caller": c.Caller, "reason": reason})
		e.Alert(ctx, fmt.Sprintf("guardrail: %s in %s cutoff lifted", callerWords(c.Caller), c.Account),
			fmt.Sprintf("The %s pack lifted cutoff %s on %s in account %s: %s.", run.Name, c.ID, callerWords(c.Caller), c.Account, reason))
	}
	return errors.Join(errs...)
}
