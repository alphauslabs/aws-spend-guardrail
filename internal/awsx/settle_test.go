package awsx

import (
	"context"
	"testing"
	"time"

	"github.com/alphauslabs/aws-spend-guardrail/config"
	"github.com/alphauslabs/aws-spend-guardrail/internal/guard"
)

// SettleFrozen changes only the threshold of an existing freeze record, and
// leaves a target without one alone (fix-stale-raise-lift D1).
func TestSettleFrozen(t *testing.T) {
	ctx := context.Background()
	st := &State{API: newFakeDDB(), Table: "t"}
	at := time.Date(2026, 11, 13, 3, 2, 13, 0, time.UTC)
	x := config.Target{Kind: "account", ID: "111122223333"}
	f := guard.Frozen{Target: x, Since: at, PeriodStart: at, PolicyID: "p-b", ThresholdUSD: 7, How: "budget action"}
	if err := st.MarkFrozen(ctx, f); err != nil {
		t.Fatal(err)
	}
	if err := st.SettleFrozen(ctx, x, 7.2); err != nil {
		t.Fatal(err)
	}
	other := config.Target{Kind: "account", ID: "999999999999"}
	if err := st.SettleFrozen(ctx, other, 5); err != nil {
		t.Fatal(err)
	}
	got, err := st.ListFrozen(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := f
	want.ThresholdUSD = 7.2
	if len(got) != 1 || !got[0].Since.Equal(want.Since) || !got[0].PeriodStart.Equal(want.PeriodStart) ||
		got[0].Target != want.Target || got[0].PolicyID != want.PolicyID || got[0].How != want.How || got[0].ThresholdUSD != 7.2 {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
