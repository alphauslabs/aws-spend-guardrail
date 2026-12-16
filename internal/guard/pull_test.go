package guard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alphauslabs/aws-spend-guardrail/schema"
	approvalv1 "github.com/alphauslabs/jennah-sdk-go/jennah/approval/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	bX = "guardrail-account-111122223333"
	bY = "guardrail-account-444455556666"
)

func doc(xCeiling, yCeiling string) string {
	return `{"payer_account_id":"123456789012","scopes":[
		{"account_id":"111122223333","ceiling_usd":` + xCeiling + `},
		{"account_id":"444455556666","ceiling_usd":` + yCeiling + `}]}`
}

func TestNoConfigNothingHappens(t *testing.T) {
	h := newHarness(t)
	h.pull()
	if h.budgets.puts != 0 || len(h.events.list) != 0 {
		t.Fatal("nothing should happen without a config")
	}
}

func TestFirstVersionAppliesAtOnce(t *testing.T) {
	h := newHarness(t)
	h.publish(doc("50000", "50000"))
	h.pull()
	if h.st().AppliedVersion != 1 || h.ceiling(bX) != 50000 || h.events.count(schema.KindConfigApplied) != 1 {
		t.Fatalf("state %+v events %v", h.st(), h.events.kinds())
	}
	if h.jennah.CreatedApprovals != 0 {
		t.Fatal("no approval for a first config")
	}
}

func TestTighteningAppliesOnNextPull(t *testing.T) {
	h := newHarness(t)
	h.publish(doc("50000", "50000"))
	h.pull()
	h.publish(doc("40000", "50000"))
	h.pull()
	if h.ceiling(bX) != 40000 || h.st().AppliedVersion != 2 || h.jennah.CreatedApprovals != 0 {
		t.Fatalf("ceiling %v state %+v", h.ceiling(bX), h.st())
	}
}

func TestInvalidVersionKeepsLastValid(t *testing.T) {
	h := newHarness(t)
	h.publish(doc("50000", "50000"))
	h.pull()
	h.publish(`{"payer_account_id":"123456789012","scopes":[{"account_id":"123456789012","ceiling_usd":1}]}`)
	h.pull()
	h.pull()
	if h.st().AppliedVersion != 1 || h.ceiling(bX) != 50000 {
		t.Fatalf("invalid version changed config: %+v", h.st())
	}
	if n := h.events.count(schema.KindConfigRejected); n != 1 {
		t.Fatalf("want one config_rejected, got %d", n)
	}
	if !h.alerts.has("version 2 is invalid") {
		t.Fatalf("no local alert: %v", h.alerts.list)
	}
}

func TestWrongPayerIsRejected(t *testing.T) {
	h := newHarness(t)
	h.publish(`{"payer_account_id":"999999999999","scopes":[]}`)
	h.pull()
	if h.st().AppliedVersion != 0 || h.events.count(schema.KindConfigRejected) != 1 {
		t.Fatalf("state %+v", h.st())
	}
}

func TestJennahUnreachableKeepsReconcilingLastConfig(t *testing.T) {
	h := newHarness(t)
	h.publish(doc("50000", "50000"))
	h.pull()
	delete(h.budgets.all, bX) // someone deleted the budget
	h.jennah.FailReads = true
	h.pull()
	if _, ok := h.budgets.all[bX]; !ok {
		t.Fatal("the guard should restore budgets from the last valid config while Jennah is down")
	}
	h.now = h.now.Add(RefreshAlertHold)
	h.pull()
	if !h.alerts.has("cannot read config from Jennah") {
		t.Fatalf("no alert: %v", h.alerts.list)
	}
}

func TestRestartReconcilesFromStoredState(t *testing.T) {
	h := newHarness(t)
	h.publish(doc("50000", "50000"))
	h.pull()
	h.jennah.FailReads = true
	delete(h.budgets.all, bY)
	h.g = h.newGuard() // a fresh process with the same state store
	h.pull()
	if _, ok := h.budgets.all[bY]; !ok {
		t.Fatal("restart should reconcile from stored config")
	}
}

func TestMixedVersionTightensNowAndRaisesOneApproval(t *testing.T) {
	h := newHarness(t)
	h.publish(doc("50000", "50000"))
	h.pull()
	h.publish(doc("40000", "60000"))
	h.pull()
	h.pull()
	if h.ceiling(bX) != 40000 {
		t.Fatalf("X should tighten at once, got %v", h.ceiling(bX))
	}
	if h.ceiling(bY) != 50000 {
		t.Fatalf("Y should wait for approval, got %v", h.ceiling(bY))
	}
	if h.jennah.CreatedApprovals != 1 {
		t.Fatalf("want one approval, got %d", h.jennah.CreatedApprovals)
	}
	a := h.jennah.Approval("guardrail:123456789012:msp_a:v2")
	if a == nil || a.GetPayload().GetFields()["config_version"].GetNumberValue() != 2 {
		t.Fatalf("approval payload: %v", a)
	}
	if h.events.count(schema.KindConfigPartial) != 1 || h.events.count(schema.KindLooseningRaised) != 1 {
		t.Fatalf("events: %v", h.events.kinds())
	}
}

func approveAndWait(h *harness, version string, wait time.Duration) {
	a := h.jennah.Approval("guardrail:123456789012:msp_a:v" + version)
	h.jennah.Decide(a.GetApprovalId(), approvalv1.ApprovalStatus_APPROVAL_STATUS_APPROVED)
	h.now = h.now.Add(wait)
}

func TestApprovedLooseningWaitsForTheDelay(t *testing.T) {
	h := newHarness(t)
	h.publish(doc("50000", "50000"))
	h.pull()
	h.publish(doc("50000", "60000"))
	h.pull()

	approveAndWait(h, "2", 10*time.Minute)
	h.pull()
	if h.ceiling(bY) != 50000 {
		t.Fatal("applied before the delay passed")
	}
	h.now = h.now.Add(20 * time.Minute) // 30 minutes after first seen
	h.pull()
	if h.ceiling(bY) != 60000 || h.st().AppliedVersion != 2 || h.st().Pending != nil {
		t.Fatalf("not applied after approval and delay: %+v", h.st())
	}
	if h.events.count(schema.KindLooseningOK) != 1 || h.events.count(schema.KindConfigApplied) != 2 {
		t.Fatalf("events: %v", h.events.kinds())
	}
}

func TestRejectedOrExpiredKeepsStricter(t *testing.T) {
	for _, tc := range []struct {
		status approvalv1.ApprovalStatus
		kind   string
	}{
		{approvalv1.ApprovalStatus_APPROVAL_STATUS_REJECTED, schema.KindLooseningDenied},
		{approvalv1.ApprovalStatus_APPROVAL_STATUS_EXPIRED, schema.KindLooseningExpired},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			h := newHarness(t)
			h.publish(doc("50000", "50000"))
			h.pull()
			h.publish(doc("50000", "60000"))
			h.pull()
			a := h.jennah.Approval("guardrail:123456789012:msp_a:v2")
			h.jennah.Decide(a.GetApprovalId(), tc.status)
			h.now = h.now.Add(3 * time.Hour)
			h.pull()
			h.pull()
			if h.ceiling(bY) != 50000 || h.st().AppliedVersion != 1 {
				t.Fatalf("loosening applied: %+v", h.st())
			}
			if h.events.count(tc.kind) != 1 || h.jennah.CreatedApprovals != 1 {
				t.Fatalf("events %v approvals %d", h.events.kinds(), h.jennah.CreatedApprovals)
			}
		})
	}
}

func TestNewerVersionSupersedesPendingApproval(t *testing.T) {
	h := newHarness(t)
	h.publish(doc("50000", "50000"))
	h.pull()
	h.publish(doc("50000", "60000"))
	h.pull()
	h.publish(doc("45000", "50000")) // v3, pure tightening relative to what is in force
	h.pull()
	a := h.jennah.Approval("guardrail:123456789012:msp_a:v2")
	if a.GetStatus() != approvalv1.ApprovalStatus_APPROVAL_STATUS_CANCELLED {
		t.Fatalf("v2 approval should be cancelled, is %v", a.GetStatus())
	}
	if h.st().AppliedVersion != 3 || h.ceiling(bX) != 45000 || h.ceiling(bY) != 50000 {
		t.Fatalf("state %+v", h.st())
	}
}

func TestRemovedScopeNeedsApproval(t *testing.T) {
	h := newHarness(t)
	h.publish(doc("50000", "50000"))
	h.pull()
	h.publish(`{"payer_account_id":"123456789012","scopes":[{"account_id":"111122223333","ceiling_usd":50000}]}`)
	h.pull()
	if _, ok := h.budgets.all[bY]; !ok {
		t.Fatal("a removed scope must stay until approved")
	}
	approveAndWait(h, "2", time.Hour)
	h.pull()
	if _, ok := h.budgets.all[bY]; ok {
		t.Fatal("approved removal should delete the budget")
	}
}

func TestPullErrorDoesNotLoseState(t *testing.T) {
	h := newHarness(t)
	h.publish(doc("50000", "50000"))
	h.pull()
	h.jennah.FailReads = true
	_ = h.g.Pull(context.Background())
	if h.st().AppliedVersion != 1 {
		t.Fatal("state lost")
	}
}

func countAlerts(h *harness, substr string) int {
	n := 0
	for _, a := range h.alerts.list {
		if strings.Contains(a, substr) {
			n++
		}
	}
	return n
}

func pullEvery5Minutes(h *harness, d time.Duration) {
	for end := h.now.Add(d); h.now.Before(end); h.now = h.now.Add(5 * time.Minute) {
		_ = h.g.Pull(context.Background())
	}
}

func TestTwoHourOutageSendsTwoAlerts(t *testing.T) {
	h := newHarness(t)
	h.publish(doc("50000", "50000"))
	h.pull()
	h.jennah.FailReads = true
	pullEvery5Minutes(h, 2*time.Hour)
	h.jennah.FailReads = false
	h.pull()
	if n := countAlerts(h, "config not refreshed"); n != 1 {
		t.Fatalf("want 1 start alert, got %d: %v", n, h.alerts.list)
	}
	if n := countAlerts(h, "still not refreshed"); n != 0 {
		t.Fatalf("no reminder within 6 hours, got %d", n)
	}
	if n := countAlerts(h, "recovered"); n != 1 || !strings.Contains(strings.Join(h.alerts.list, "\n"), "after failing for 2 hours (since ") {
		t.Fatalf("want 1 recovery alert naming the duration in words: %v", h.alerts.list)
	}
}

// A failure shorter than RefreshAlertHold, such as a Jennah deploy, sends
// neither an alert nor a recovery, and doesn't count toward a later one.
func TestShortRefreshFailureSendsNothing(t *testing.T) {
	h := newHarness(t)
	h.publish(doc("50000", "50000"))
	h.pull()
	for range 2 {
		h.jennah.FailReads = true
		pullEvery5Minutes(h, 10*time.Minute) // fails at 0 and 5 minutes
		h.jennah.FailReads = false
		pullEvery5Minutes(h, 5*time.Minute)
	}
	if n := countAlerts(h, "refresh"); n != 0 {
		t.Fatalf("want no alerts for short failures, got %d: %v", n, h.alerts.list)
	}
	if st := h.st(); !st.FailingSince.IsZero() || !st.LastFailureAlert.IsZero() {
		t.Fatalf("outage state not cleared: %v %v", st.FailingSince, st.LastFailureAlert)
	}
}

// The alert goes out on the run 10 minutes in, even when runs drift a little
// early, and survives a restart during the hold.
func TestRefreshAlertWaitsForTheHold(t *testing.T) {
	h := newHarness(t)
	h.publish(doc("50000", "50000"))
	h.pull()
	h.jennah.FailReads = true
	step := 5*time.Minute - 450*time.Millisecond
	_ = h.g.Pull(context.Background())
	h.now = h.now.Add(step)
	_ = h.g.Pull(context.Background())
	if n := countAlerts(h, "config not refreshed"); n != 0 {
		t.Fatalf("alerted within the hold: %v", h.alerts.list)
	}
	h.g = h.newGuard() // a fresh process, same state store
	h.now = h.now.Add(step)
	_ = h.g.Pull(context.Background())
	if n := countAlerts(h, "config not refreshed"); n != 1 || !strings.Contains(strings.Join(h.alerts.list, "\n"), "(10 minutes)") {
		t.Fatalf("want 1 alert at 10 minutes naming the duration: %v", h.alerts.list)
	}
}

// Only an unreachable Jennah is held: any other failure won't pass by itself.
func TestOtherRefreshFailuresAlertAtOnce(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"unavailable", status.Error(codes.Unavailable, "connection failure"), 0},
		{"timed out", context.DeadlineExceeded, 0},
		{"expired key", status.Error(codes.Unauthenticated, "key expired"), 1},
		{"no access", status.Error(codes.PermissionDenied, "no reach"), 1},
		{"bad approval count", errors.New("Jennah needs 1"), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			st := &State{}
			h.g.trackRefresh(context.Background(), st, fmt.Errorf("cannot read config from Jennah: %w", tc.err))
			if n := countAlerts(h, "config not refreshed"); n != tc.want {
				t.Fatalf("want %d alerts on the first failure, got %d: %v", tc.want, n, h.alerts.list)
			}
		})
	}
}

func TestLongOutageRemindsEverySixHours(t *testing.T) {
	h := newHarness(t)
	h.publish(doc("50000", "50000"))
	h.pull()
	h.jennah.FailReads = true
	pullEvery5Minutes(h, 13*time.Hour)
	if start, rem := countAlerts(h, "config not refreshed"), countAlerts(h, "still not refreshed"); start != 1 || rem != 2 {
		t.Fatalf("want 1 start and 2 reminders, got %d and %d", start, rem)
	}
	all := strings.Join(h.alerts.list, "\n")
	if !strings.Contains(all, " UTC on ") || !strings.Contains(all, "(6 hours)") || !strings.Contains(all, "(12 hours)") || strings.Contains(all, "0m0s") {
		t.Fatalf("want reminders with the start in UTC and the duration in words: %v", h.alerts.list)
	}
}

func TestRestartDuringOutageSendsNoNewStartAlert(t *testing.T) {
	h := newHarness(t)
	h.publish(doc("50000", "50000"))
	h.pull()
	h.jennah.FailReads = true
	pullEvery5Minutes(h, 30*time.Minute)
	h.g = h.newGuard() // a fresh process, same state store
	pullEvery5Minutes(h, 30*time.Minute)
	if n := countAlerts(h, "config not refreshed"); n != 1 {
		t.Fatalf("a restart should not repeat the start alert, got %d", n)
	}
}

func TestExclusionOnlyVersionAppliesWithoutApproval(t *testing.T) {
	h := newHarness(t)
	h.publish(doc("50000", "50000"))
	h.pull()
	h.publish(`{"payer_account_id":"123456789012","excluded_accounts":["999988887777"],"scopes":[
		{"account_id":"111122223333","ceiling_usd":50000},
		{"account_id":"444455556666","ceiling_usd":50000}]}`)
	h.pull()
	if st := h.st(); st.AppliedVersion != 2 || len(st.Effective.ExcludedAccounts) != 1 || h.jennah.CreatedApprovals != 0 {
		t.Fatalf("state %+v approvals %d", st, h.jennah.CreatedApprovals)
	}
}

// A version over the enforcing-scope limit is refused like any invalid
// version, and the applied config stays (add-enforcing-scope-limit).
func TestOverLimitVersionKeepsLastValid(t *testing.T) {
	h := newHarness(t)
	h.publish(doc("50000", "50000"))
	h.pull()
	var b strings.Builder
	b.WriteString(`{"payer_account_id":"123456789012","defaults":{"mode":"enforce"},"scopes":[`)
	for i := 0; i < 101; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`{"account_id":"2000000` + strings.Repeat("0", 5-len(itoa(i))) + itoa(i) + `","ceiling_usd":10}`)
	}
	b.WriteString("]}")
	h.publish(b.String())
	h.pull()
	if h.st().AppliedVersion != 1 || h.ceiling(bX) != 50000 || h.budgets.puts != 2 {
		t.Fatalf("over-limit version changed config: %+v puts=%d", h.st(), h.budgets.puts)
	}
	if !h.alerts.has("101 scopes enforce") {
		t.Fatalf("alert lacks the limit message: %v", h.alerts.list)
	}
}

func itoa(i int) string { return strconv.Itoa(i) }

// AppliedAt records when the version in force was applied in full, and a
// version whose loosening waits for approval doesn't move it
// (fix-stale-raise-lift D2).
func TestAppliedAtFollowsFullApplies(t *testing.T) {
	h := newHarness(t)
	t0 := h.now
	h.publish(doc("50000", "50000"))
	h.pull()
	if !h.st().AppliedAt.Equal(t0) {
		t.Fatalf("first version applied at %v, want %v", h.st().AppliedAt, t0)
	}
	h.now = h.now.Add(time.Hour)
	h.pull()
	if !h.st().AppliedAt.Equal(t0) {
		t.Fatalf("a pull with no new version moved AppliedAt to %v", h.st().AppliedAt)
	}
	h.publish(doc("40000", "60000")) // tightens X now, raises Y after approval
	h.pull()
	if !h.st().AppliedAt.Equal(t0) {
		t.Fatalf("a pending loosening moved AppliedAt to %v", h.st().AppliedAt)
	}
	approveAndWait(h, "2", time.Hour)
	h.pull()
	if h.st().AppliedVersion != 2 || !h.st().AppliedAt.Equal(h.now) {
		t.Fatalf("approved version: applied %d at %v, want 2 at %v", h.st().AppliedVersion, h.st().AppliedAt, h.now)
	}
	var old State
	if err := json.Unmarshal([]byte(`{"applied_version":3}`), &old); err != nil || !old.AppliedAt.IsZero() {
		t.Fatalf("state without applied_at: %v, %v", old.AppliedAt, err)
	}
}
