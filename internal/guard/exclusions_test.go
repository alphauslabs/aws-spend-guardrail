package guard

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/alphauslabs/aws-spend-guardrail/config"
	"github.com/alphauslabs/aws-spend-guardrail/schema"
)

func TestExclusionSet(t *testing.T) {
	org := &fakeOrg{ous: map[string][]string{
		// AccountsInOU returns members at any depth, as the real walk does.
		"ou-ab12-11112222": {"222200000001", "222200000002", "111122223333"},
	}, ouErr: map[string]error{}}
	g := &Guard{Org: org}
	eff := &config.Resolved{
		PayerAccountID:   "123456789012",
		ExcludedAccounts: []string{"999988887777"},
		ExcludedOUs:      []string{"ou-ab12-11112222"},
		Scopes:           []config.ResolvedScope{{Target: config.Target{Kind: "account", ID: "111122223333"}}},
	}
	e, err := g.exclusionsFor(context.Background(), eff)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{
		"123456789012": true,  // the payer
		"999988887777": true,  // listed
		"222200000001": true,  // in the excluded OU
		"222200000002": true,  // below it
		"111122223333": false, // an account scope stays protected
		"333300000000": false, // elsewhere
	} {
		if e.Excluded(id) != want {
			t.Errorf("%s excluded = %v, want %v", id, !want, want)
		}
	}

	// An OU the organization doesn't have excludes nothing and is stale.
	org.ouErr["ou-ab12-11112222"] = fmt.Errorf("list: %w", ErrOUNotFound)
	e, err = g.exclusionsFor(context.Background(), eff)
	if err != nil || e.Excluded("222200000001") || len(e.Stale) != 1 || e.Stale[0] != "ou-ab12-11112222" {
		t.Fatalf("not found: err %v, stale %v", err, e)
	}

	// Any other error fails the set.
	org.ouErr["ou-ab12-11112222"] = errors.New("TooManyRequestsException")
	if _, err := g.exclusionsFor(context.Background(), eff); err == nil {
		t.Fatal("a throttled read must fail the set")
	}
}

const excludedOU = "ou-ab12-11112222"

// excludedOUDoc scopes the two harness accounts and excludes excludedOU.
const excludedOUDoc = `{"payer_account_id":"123456789012","excluded_ous":["` + excludedOU + `"],"scopes":[
	{"account_id":"111122223333","ceiling_usd":50000},{"account_id":"444455556666","ceiling_usd":50000}]}`

// A new account in an excluded OU is never reported; moved out, it is.
func TestExcludedOUAccountsAreNotReported(t *testing.T) {
	h := coverageHarness(t, Account{ID: "222200000001", Name: "sp-fees-1", State: "ACTIVE"})
	h.org.ous[excludedOU] = []string{"222200000001"}
	h.publish(excludedOUDoc)
	h.pull()
	daily(h)
	if got := eventsOf(h, schema.KindUnprotected); len(got) != 0 {
		t.Fatalf("an account in an excluded OU was reported: %v", got)
	}
	h.org.ous[excludedOU] = nil
	h.now = h.now.Add(24 * time.Hour)
	daily(h)
	if got := eventsOf(h, schema.KindUnprotected); len(got) != 1 || !strings.HasPrefix(got[0], "unprotected_account:222200000001:") {
		t.Fatalf("moved out of the OU: %v", got)
	}
}

// An excluded OU that is gone is reported once and excludes nothing.
func TestDeletedExcludedOUIsStale(t *testing.T) {
	h := coverageHarness(t, Account{ID: "222200000001", Name: "sp-fees-1", State: "ACTIVE"})
	h.org.ouErr[excludedOU] = fmt.Errorf("list: %w", ErrOUNotFound)
	h.publish(excludedOUDoc)
	h.pull()
	daily(h)
	stale := eventsOf(h, schema.KindStaleScope)
	if len(stale) != 1 || !strings.HasPrefix(stale[0], "stale_scope:"+excludedOU+":") {
		t.Fatalf("stale events %v", stale)
	}
	_, d := lastEvent(h, schema.KindStaleScope)
	if d["ou_id"] != excludedOU || d["what"] != staleExcludedOU {
		t.Fatalf("detail %v", d)
	}
	if !h.alerts.has("1 excluded OU(s) not in the organization") || h.alerts.has("stale scope(s)") {
		t.Fatalf("alerts %v", h.alerts.list)
	}
	if got := eventsOf(h, schema.KindUnprotected); len(got) != 1 {
		t.Fatalf("its former account must be reported: %v", got)
	}
	h.now = h.now.Add(24 * time.Hour)
	daily(h)
	if n := len(eventsOf(h, schema.KindStaleScope)); n != 1 {
		t.Fatalf("reported again: %d", n)
	}
}

// A failed read of an excluded OU reports nothing new; the next run does.
func TestThrottledExcludedOUReportsNothing(t *testing.T) {
	h := coverageHarness(t, Account{ID: "555566667777", Name: "new", State: "ACTIVE"})
	h.org.ouErr[excludedOU] = errors.New("TooManyRequestsException")
	h.publish(excludedOUDoc)
	h.pull()
	if err := h.g.Daily(context.Background()); err == nil || !strings.Contains(err.Error(), "TooManyRequestsException") {
		t.Fatalf("daily: %v", err)
	}
	if err := h.g.CheckCoverage(context.Background()); err == nil {
		t.Fatal("the account-event check must fail too")
	}
	if got := eventsOf(h, schema.KindUnprotected); len(got) != 0 {
		t.Fatalf("reported during a failed read: %v", got)
	}
	delete(h.org.ouErr, excludedOU)
	h.now = h.now.Add(24 * time.Hour)
	daily(h)
	if got := eventsOf(h, schema.KindUnprotected); len(got) != 1 {
		t.Fatalf("the next run must report: %v", got)
	}
}

// An account in an excluded OU isn't reported as not sharing mantle usage.
func TestExcludedOUAccountsAreNotMantleReported(t *testing.T) {
	h := coverageHarness(t, Account{ID: "222200000001", Name: "sp-fees-1", State: "ACTIVE"})
	withFast(t, h)
	h.org.ous[excludedOU] = []string{"222200000001"}
	h.g.Fast.MetricRegions = []string{"us-east-1"}
	h.g.Fast.MantleLinks = func(context.Context, string) (string, map[string]bool, error) {
		return "arn:aws:oam:us-east-1:" + payer + ":sink/s1", map[string]bool{"111122223333": true, "444455556666": true}, nil
	}
	h.publish(`{"payer_account_id":"` + payer + `","excluded_ous":["` + excludedOU + `"],"scopes":[{"account_id":"111122223333","ceiling_usd":100},{"account_id":"444455556666","ceiling_usd":100}],"ai":{"defaults":{"mode":"dry-run"}}}`)
	h.pull()
	daily(h)
	if got := eventsOf(h, schema.KindMantleUnlinked); len(got) != 0 {
		t.Fatalf("events %v", got)
	}
}

// An account in an excluded OU gets no monthly AI correction.
func TestExcludedOUAccountsAreNotCorrected(t *testing.T) {
	h := coverageHarness(t, Account{ID: "222200000001", Name: "sp-fees-1", State: "ACTIVE"})
	withFast(t, h)
	h.org.ous[excludedOU] = []string{"222200000001"}
	h.publish(`{"payer_account_id":"` + payer + `","excluded_ous":["` + excludedOU + `"],"scopes":[{"account_id":"111122223333","ceiling_usd":5000}],"ai":{"scopes":[{"account_id":"111122223333","monthly_usd":1000}]}}`)
	h.pull()
	h.g.Fast.BedrockCost = func(context.Context, time.Time, time.Time) (map[string]BedrockBill, error) {
		return map[string]BedrockBill{"222200000001": {USD: 50, Services: []string{"Amazon Bedrock"}}}, nil
	}
	daily(h)
	if m := monthOf(t, h, "222200000001"); m["corrected_usd"] != 0 {
		t.Fatalf("corrected: %v", m)
	}
	if got := eventsOf(h, schema.KindCostCorrected); len(got) != 0 {
		t.Fatalf("events %v", got)
	}
}
