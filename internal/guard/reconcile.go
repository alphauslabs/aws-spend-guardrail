package guard

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/alphauslabs/aws-spend-guardrail/config"
	"github.com/alphauslabs/aws-spend-guardrail/schema"
)

// BudgetPrefix starts the name of every budget the guard owns.
const BudgetPrefix = "guardrail-"

// BudgetName is the name of the budget for a target.
func BudgetName(t config.Target) string { return BudgetPrefix + t.Kind + "-" + t.ID }

// Specs turns an effective config into the budgets that should exist, with OU
// membership read from the organization.
func (g *Guard) Specs(ctx context.Context, eff *config.Resolved) ([]BudgetSpec, error) {
	var out []BudgetSpec
	for _, s := range eff.Scopes {
		accounts := []string{s.Target.ID}
		if s.Target.Kind == "ou" {
			var err error
			accounts, err = g.Org.AccountsInOU(ctx, s.Target.ID)
			if err != nil {
				return nil, fmt.Errorf("list accounts in %s: %w", s.Target.ID, err)
			}
			sort.Strings(accounts)
		}
		policy := ""
		if s.Mode == config.ModeEnforce {
			policy = g.policyFor(s.FreezeStyle) // only enforcing scopes get an action
		}
		out = append(out, BudgetSpec{
			Name:         BudgetName(s.Target),
			Target:       s.Target,
			Accounts:     accounts,
			LimitUSD:     s.CeilingUSD,
			Period:       s.Period,
			ThresholdPct: s.ThresholdPct,
			PolicyID:     policy,
			Enforce:      s.Mode == config.ModeEnforce,
		})
	}
	return out, nil
}

// Reconcile makes guard-owned budgets match the effective config, then lifts
// freezes whose budget was raised above current spend. Budgets the guard
// doesn't own are never touched.
func (g *Guard) Reconcile(ctx context.Context, eff *config.Resolved) error {
	want, err := g.Specs(ctx, eff)
	if err != nil {
		return err
	}
	runStart := g.now() // budgets read from here on may be after a watch began
	have, err := g.Budgets.ListOwned(ctx)
	if err != nil {
		return fmt.Errorf("list budgets: %w", err)
	}
	existing := map[string]BudgetStatus{}
	for _, b := range have {
		existing[b.Spec.Name] = b
	}
	frozenBefore, err := g.State.ListFrozen(ctx)
	if err != nil {
		return fmt.Errorf("list frozen: %w", err)
	}
	isFrozen := map[config.Target]bool{}
	for _, f := range frozenBefore {
		isFrozen[f.Target] = true
	}
	var errs []error
	var reset []BudgetSpec      // updated with their freeze action executed
	var limited []limitedAction // budget written, action refused at AWS's limit
	failed := map[string]bool{}
	wanted := map[string]bool{}
	for _, w := range want {
		wanted[w.Name] = true
		e, ok := existing[w.Name]
		if ok && sameSpec(e.Spec, w) {
			continue
		}
		if err := g.Budgets.Put(ctx, w); err != nil {
			if errors.Is(err, ErrBudgetActionLimit) {
				limited = append(limited, limitedAction{w, err})
				g.startSpendWatch(ctx, w.Name)
				continue
			}
			failed[w.Name] = true
			errs = append(errs, fmt.Errorf("put %s: %w", w.Name, err))
			continue
		}
		g.startSpendWatch(ctx, w.Name)
		_ = g.State.ClearReported(ctx, reportedLiftCheck, w.Name) // a raise is checked at once
		if ok && e.ActionExecuted && isFrozen[w.Target] {
			reset = append(reset, w)
		}
	}
	frozen, err := g.State.ListFrozen(ctx)
	if err != nil {
		return fmt.Errorf("list frozen: %w", err)
	}
	for name, e := range existing {
		if !wanted[name] {
			// A removed scope (an approved loosening) is lifted before its
			// budget goes, so no freeze is left without a budget behind it.
			for _, f := range frozen {
				if f.Target == e.Spec.Target {
					if err := g.lift(ctx, f, e.Spec, "scope_removed", nil); err != nil {
						errs = append(errs, err)
					}
				}
			}
			if err := g.Budgets.Delete(ctx, name); err != nil {
				errs = append(errs, fmt.Errorf("delete %s: %w", name, err))
			}
		}
	}
	if err := g.reportActionLimit(ctx, limited, failed); err != nil {
		errs = append(errs, err)
	}
	// Before the raise check, so a freeze AWS reset at a new period is in
	// force again before any lift decision (fix-stale-raise-lift D3).
	if err := g.carryPeriodResets(ctx, eff); err != nil {
		errs = append(errs, err)
	}
	if err := g.liftRaised(ctx, eff, want, existing); err != nil {
		errs = append(errs, err)
	}
	if err := g.carryFreezes(ctx, reset, want); err != nil {
		errs = append(errs, err)
	}
	if err := g.watchSpend(ctx, eff, want, existing, runStart); err != nil {
		errs = append(errs, err)
	}
	if len(errs) > 0 {
		err := errors.Join(errs...)
		g.alert(ctx, "guardrail: reconcile incomplete", withError(
			"The guard could not finish making AWS Budgets match the config in force. It tries again on its next run, within about 5 minutes.", err))
		return err
	}
	return nil
}

func sameSpec(a, b BudgetSpec) bool {
	return a.Name == b.Name && a.Target == b.Target && a.LimitUSD == b.LimitUSD &&
		a.Period == b.Period && a.ThresholdPct == b.ThresholdPct && a.PolicyID == b.PolicyID &&
		a.Enforce == b.Enforce && strings.Join(a.Accounts, ",") == strings.Join(b.Accounts, ",")
}

// reportedLiftCheck records, per budget name, when Cost Explorer was last read
// to see whether a raise lifts its frozen scope.
const reportedLiftCheck = "lift_check"

// liftRaised lifts a frozen scope whose threshold was raised above both its
// threshold at freeze time and current spend. Spend comes from Cost Explorer,
// not the budget: updating a budget zeroes its spend until AWS recalculates,
// so the budget's figure would lift a freeze that is still over the new
// threshold on every run after the raise.
//
// A budget's figure can read low after an update but never high, so one at or
// over the new threshold keeps the freeze without a paid Cost Explorer read.
// Otherwise Cost Explorer is read at most every SpendCheckEvery per budget; a
// new raise clears that, so it is checked on the run that makes it. existing
// is the budgets as read at the start of the run.
//
// A raise is judged once (fix-stale-raise-lift). A Cost Explorer read that
// finds spend still at or over the new threshold settles it: the freeze takes
// the new threshold, so only a later, higher one is checked again (D1). The
// budget's own figure only skips the read and never settles, since early in a
// new period it can still show the last period's spend. A stay_frozen freeze
// in a new period whose raise was applied before the period began is settled
// without a read, so a new period's low spend can't count as that raise (D2).
func (g *Guard) liftRaised(ctx context.Context, eff *config.Resolved, want []BudgetSpec, existing map[string]BudgetStatus) error {
	frozen, err := g.State.ListFrozen(ctx)
	if err != nil {
		return fmt.Errorf("list frozen: %w", err)
	}
	checked, err := g.State.Reported(ctx, reportedLiftCheck)
	if err != nil {
		return err
	}
	st, err := g.State.Load(ctx)
	if err != nil {
		return fmt.Errorf("load state: %w", err)
	}
	now := g.now()
	specs := map[config.Target]BudgetSpec{}
	for _, w := range want {
		specs[w.Target] = w
	}
	scopes := map[config.Target]config.ResolvedScope{}
	if eff != nil {
		for _, s := range eff.Scopes {
			scopes[s.Target] = s
		}
	}
	var errs []error
	for _, f := range frozen {
		w, ok := specs[f.Target]
		if !ok {
			continue // scope removed: lifted with its budget above
		}
		threshold := w.LimitUSD * float64(w.ThresholdPct) / 100
		if threshold <= f.ThresholdUSD {
			continue // not raised, or the raise is settled: no spend read needed
		}
		if sc, ok := scopes[f.Target]; ok && inNewPeriod(f, sc, now) && st.AppliedAt.Before(PeriodStart(sc.Period, now)) {
			// Raised in an earlier period and not enough then (D2). A zero
			// AppliedAt, from an older guard, reads as earlier too.
			if err := g.State.SettleFrozen(ctx, f.Target, threshold); err != nil {
				errs = append(errs, fmt.Errorf("settle raise of %s: %w", f.Target, err))
			}
			continue
		}
		if e, ok := existing[w.Name]; ok && e.ActualUSD >= threshold {
			continue // still over by the budget's own figure
		}
		if last, ok := checked[w.Name]; ok && now.Sub(last) < SpendCheckEvery {
			continue
		}
		actual, ok := g.spendFor(ctx, w, "lift")
		if !ok {
			continue // a failed read is retried on the next run
		}
		_ = g.State.MarkReported(ctx, reportedLiftCheck, w.Name, now)
		if actual >= threshold {
			// Not enough: settled, so a later drop in spend, such as a new
			// period, doesn't count as this raise (D1).
			if err := g.State.SettleFrozen(ctx, f.Target, threshold); err != nil {
				errs = append(errs, fmt.Errorf("settle raise of %s: %w", f.Target, err))
			}
			_ = g.State.ClearReported(ctx, reportedLiftCheck, w.Name)
			continue
		}
		_ = g.State.ClearReported(ctx, reportedLiftCheck, w.Name)
		if err := g.lift(ctx, f, w, "budget_raised", map[string]any{
			"actual_usd": actual, "threshold_usd": threshold, "spend_source": SpendSourceCostExplorer,
		}); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (g *Guard) lift(ctx context.Context, f Frozen, w BudgetSpec, reason string, detail map[string]any) error {
	how, err := g.Budgets.Release(ctx, w)
	if err != nil {
		return fmt.Errorf("lift %s: %w", f.Target, err)
	}
	if err := g.State.ClearFrozen(ctx, f.Target); err != nil {
		return fmt.Errorf("clear frozen %s: %w", f.Target, err)
	}
	if detail == nil {
		detail = map[string]any{}
	}
	detail["reason"] = reason
	detail["how"] = how
	detail["frozen_since"] = f.Since
	g.emit(ctx, schema.KindLift, fmt.Sprintf("%s:%s:%d", schema.KindLift, f.Target, f.Since.Unix()), f.Target.String(), 0, detail)
	g.alert(ctx, "guardrail: freeze lifted", fmt.Sprintf("The freeze on %s was lifted, so it can make new spend again. %s",
		targetRef(f.Target), liftReason(reason)))
	return nil
}

// Teardown runs when the stack is deleted: lift every recorded freeze, then
// delete every guard-owned budget. Budgets the guard doesn't own are left.
func (g *Guard) Teardown(ctx context.Context) error {
	have, err := g.Budgets.ListOwned(ctx)
	if err != nil {
		return fmt.Errorf("list budgets: %w", err)
	}
	frozen, err := g.State.ListFrozen(ctx)
	if err != nil {
		return fmt.Errorf("list frozen: %w", err)
	}
	byTarget := map[config.Target]BudgetSpec{}
	for _, b := range have {
		byTarget[b.Spec.Target] = b.Spec
	}
	var errs []error
	for _, f := range frozen {
		spec, ok := byTarget[f.Target]
		if !ok {
			spec = BudgetSpec{Name: BudgetName(f.Target), Target: f.Target, PolicyID: f.PolicyID}
		}
		if err := g.lift(ctx, f, spec, "stack_deleted", nil); err != nil {
			errs = append(errs, err)
		}
	}
	for _, b := range have {
		if err := g.Budgets.Delete(ctx, b.Spec.Name); err != nil {
			errs = append(errs, fmt.Errorf("delete %s: %w", b.Spec.Name, err))
		}
	}
	if err := g.teardownAI(ctx); err != nil {
		errs = append(errs, err)
	}
	// AWS refuses to delete an attached policy (add-ai-blocked).
	if g.Blocks != nil {
		if err := g.Blocks.DetachFromRoot(ctx); err != nil {
			errs = append(errs, fmt.Errorf("detach the AI block policy: %w", err))
		}
	}
	return errors.Join(errs...)
}

// teardownAI detaches the AI cutoff policy from every account it is attached
// to, as AWS reports it, so the stack can delete the policy even if the
// guard's own records were lost.
func (g *Guard) teardownAI(ctx context.Context) error {
	if g.Fast == nil || g.Fast.AIPolicyID == "" {
		return nil
	}
	targets, err := g.Org.PolicyTargets(ctx, g.Fast.AIPolicyID)
	if err != nil {
		return fmt.Errorf("list AI cutoff targets: %w", err)
	}
	var errs []error
	for _, t := range targets {
		if err := g.Fast.Engine.Policies.Detach(ctx, g.Fast.AIPolicyID, t.ID); err != nil {
			errs = append(errs, fmt.Errorf("detach AI cutoff from %s: %w", t.ID, err))
			continue
		}
		_ = g.Fast.Engine.Store.DeleteCutoff(ctx, "ai", t.ID)
		g.alert(ctx, fmt.Sprintf("guardrail: %s cutoff lifted", t.ID), "The AI cutoff on account "+t.ID+" was lifted because the guard's stack is being deleted.")
	}
	return errors.Join(errs...)
}
