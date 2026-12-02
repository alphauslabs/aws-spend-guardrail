package guard

import (
	"testing"
	"time"

	"github.com/alphauslabs/aws-spend-guardrail/schema"
)

// raiseTooLowInPeriod freezes X at a 45000 threshold with 46000 spent, then
// applies a raise to a 45900 threshold in the same period, which the budget's
// own figure shows is not enough.
func raiseTooLowInPeriod(t *testing.T) *harness {
	t.Helper()
	h := actionFrozenX(t)
	h.publish(enforceDoc("51000", "stay_frozen")) // threshold 45900 < 46000
	h.pull()
	approveAndWait(h, "2", time.Hour)
	h.pull()
	if h.st().AppliedVersion != 2 || len(h.budgets.releases) != 0 || len(h.state.frozen) != 1 {
		t.Fatalf("setup: applied %d, releases %v, frozen %d", h.st().AppliedVersion, h.budgets.releases, len(h.state.frozen))
	}
	return h
}

// newPeriodWithLowSpend starts the next month: AWS resets X's executed action,
// detaching its policy, and both the budget and Cost Explorer read the new
// month's spend so far.
func newPeriodWithLowSpend(h *harness, spend float64) {
	nextMonth(h)
	periodReset(h, 0)
	h.budgets.setActual(bX, spend)
	h.spend.byAccount[tX.ID] = spend
}

// The e2e case of 2026-12-01: a raise that wasn't enough in its own month must
// not lift a stay_frozen freeze at the next month, when spend starts again
// from near zero. The freeze is carried and the raise is settled.
func TestRaiseFromLastMonthDoesNotLiftAtNewMonth(t *testing.T) {
	h := raiseTooLowInPeriod(t)
	newPeriodWithLowSpend(h, 19)
	h.pull()
	if len(h.budgets.releases) != 0 || h.events.count(schema.KindLift) != 0 {
		t.Fatalf("lifted at the new month: releases %v, events %v", h.budgets.releases, h.events.kinds())
	}
	if !h.org.isAttached("p-styleB", tX) || periodCarries(h) != 1 {
		t.Fatalf("not carried: attached %v, events %v", h.org.isAttached("p-styleB", tX), h.events.kinds())
	}
	if f := h.state.frozen[tX]; f.ThresholdUSD != 45900 {
		t.Fatalf("raise not settled: freeze threshold %v", f.ThresholdUSD)
	}
	before := h.spend.calls
	for i := 0; i < 24; i++ {
		h.now = h.now.Add(5 * time.Minute)
		h.pull()
	}
	if n := h.spend.calls - before; n != 0 || len(h.budgets.releases) != 0 {
		t.Fatalf("settled raise read again or lifted: %d reads, releases %v", n, h.budgets.releases)
	}
}

// State from a guard before this fix has no AppliedAt; it reads as applied
// before the new period, so the old raise is settled, not lifted.
func TestZeroAppliedAtSettlesAtNewMonth(t *testing.T) {
	h := raiseTooLowInPeriod(t)
	st := h.st()
	st.AppliedAt = time.Time{}
	if err := h.state.Save(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	newPeriodWithLowSpend(h, 19)
	h.pull()
	if len(h.budgets.releases) != 0 || h.state.frozen[tX].ThresholdUSD != 45900 {
		t.Fatalf("releases %v, freeze %+v", h.budgets.releases, h.state.frozen[tX])
	}
}

// A raise applied during the new month still ends a stay_frozen freeze when
// the new month's spend is below it.
func TestRaiseInNewMonthLifts(t *testing.T) {
	h := raiseTooLowInPeriod(t)
	newPeriodWithLowSpend(h, 19)
	h.pull()
	h.now = h.now.Add(time.Hour)
	h.publish(enforceDoc("60000", "stay_frozen")) // threshold 54000
	h.pull()
	approveAndWait(h, "3", time.Hour)
	h.pull()
	if len(h.budgets.releases) != 1 {
		t.Fatalf("not lifted: %v", h.events.kinds())
	}
	_, d := lastEvent(h, schema.KindLift)
	if d["reason"] != "budget_raised" || d["actual_usd"] != 19.0 {
		t.Fatalf("lift detail %v", d)
	}
}

// The first reconcile of a new period attaches an AWS-reset stay_frozen freeze
// again before any lift decision, even with no raise at all.
func TestNewPeriodCarriesBeforeRaiseCheck(t *testing.T) {
	h := actionFrozenX(t)
	newPeriodWithLowSpend(h, 19)
	h.pull()
	if !h.org.isAttached("p-styleB", tX) || periodCarries(h) != 1 || len(h.budgets.releases) != 0 {
		t.Fatalf("attached %v, carries %d, releases %v", h.org.isAttached("p-styleB", tX), periodCarries(h), h.budgets.releases)
	}
}
