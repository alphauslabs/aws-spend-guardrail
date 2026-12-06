package guard

import (
	"context"
	"testing"
	"time"
)

// persist runs the deployment check as a mismatch that lasts would see it: a
// cold start, an invocation once the hold is over, and a later cold start.
func persist(h *harness) {
	ctx := context.Background()
	h.g.CheckDeployment(ctx)
	h.now = h.now.Add(DeploymentAlertHold)
	h.g.CheckHeldDeployment(ctx)
	h.now = h.now.Add(time.Hour)
	h.g.CheckDeployment(ctx) // a second cold start: no repeat
	h.g.CheckHeldDeployment(ctx)
}

func TestTemplateRevisionCheck(t *testing.T) {
	type tcase struct {
		have  int
		alert bool
		text  string
	}
	cases := []tcase{
		{0, true, "no revision (a template from before revisions were recorded)"},
		{MinTemplateRevision, false, ""},
		{MinTemplateRevision + 1, false, ""}, // a rollback onto a newer template is fine
	}
	if MinTemplateRevision > 1 {
		cases = append(cases, tcase{MinTemplateRevision - 1, true, ""})
	}
	for _, tc := range cases {
		h := newHarness(t)
		h.g.S.GuardVersion, h.g.S.TemplateRevision = "v0.2.0", tc.have
		persist(h)
		if n := countAlerts(h, "stack template is older than this guard needs"); (n == 1) != tc.alert || n > 1 {
			t.Errorf("revision %d: %d alerts: %v", tc.have, n, h.alerts.list)
		}
		if tc.text != "" && !h.alerts.has(tc.text) {
			t.Errorf("revision %d: alert lacks %q: %v", tc.have, tc.text, h.alerts.list)
		}
		d := h.g.selfReport(nil)
		if _, needed := d["template_revision_needed"]; needed != tc.alert || d["template_revision"] != tc.have {
			t.Errorf("revision %d: self report %v", tc.have, d)
		}
	}
}

func TestStaleGuardVersionLabel(t *testing.T) {
	for _, tc := range []struct {
		stack, code string
		alert       bool
	}{
		{"v0.2.0", "v0.2.0", false},
		{"v0.1.0", "v0.2.0", true},
		{"dev", "v0.2.0", false},
		{"v0.1.0", "dev", false},
		{"", "v0.2.0", false},
	} {
		h := newHarness(t)
		h.g.S.TemplateRevision = MinTemplateRevision
		h.g.S.StackGuardVersion, h.g.S.GuardVersion = tc.stack, tc.code
		persist(h)
		if n := countAlerts(h, "GuardVersion label is stale"); (n == 1) != tc.alert || n > 1 {
			t.Errorf("%q vs %q: %d alerts", tc.stack, tc.code, n)
		}
		d := h.g.selfReport(nil)
		if _, has := d["stack_guard_version"]; has != tc.alert || d["guard_version"] != tc.code {
			t.Errorf("%q vs %q: self report %v", tc.stack, tc.code, d)
		}
	}
	// A new pair after an update alerts again.
	h := newHarness(t)
	h.g.S.TemplateRevision = MinTemplateRevision
	h.g.S.StackGuardVersion, h.g.S.GuardVersion = "v0.1.0", "v0.2.0"
	persist(h)
	h.g.S.GuardVersion = "v0.3.0"
	persist(h)
	if n := countAlerts(h, "GuardVersion label is stale"); n != 2 {
		t.Errorf("%d alerts for two pairs", n)
	}
}

// The first run after the code changes writes a heartbeat, so an upgrade shows
// in Jennah at once (add-guard-upgrades).
func TestNewCodeWritesAHeartbeat(t *testing.T) {
	h := newHarness(t)
	h.g.S.CodeSHA256 = "old="
	freezeX(h, 46000)
	before := len(h.heartbeats())
	h.g.heartbeatIfChanged(context.Background())
	if len(h.heartbeats()) != before {
		t.Fatal("no change, yet a heartbeat was written")
	}
	h.g.S.CodeSHA256, h.g.S.GuardVersion = "new=", "v0.2.0"
	h.g.heartbeatIfChanged(context.Background())
	hb := h.lastHeartbeat()
	if len(h.heartbeats()) != before+1 || hb["code_sha256"] != "new=" || hb["guard_version"] != "v0.2.0" || hb["reason"] != HeartbeatChange {
		t.Fatalf("heartbeat after new code: %v", hb)
	}
}

// A mismatch is alerted only once it has lasted DeploymentAlertHold
// (hold-deployment-alerts).
func TestDeploymentAlertWaitsForTheHold(t *testing.T) {
	ctx := context.Background()
	const stale = "GuardVersion label is stale"
	start := func() *harness {
		h := newHarness(t)
		h.g.S.TemplateRevision = MinTemplateRevision
		h.g.S.StackGuardVersion, h.g.S.GuardVersion = "v0.2.0", "v0.1.0"
		return h
	}

	t.Run("a run during a stack update", func(t *testing.T) {
		h := start()
		h.g.CheckDeployment(ctx)
		h.g.CheckHeldDeployment(ctx)
		if n := countAlerts(h, stale); n != 0 {
			t.Fatalf("%d alerts on first sighting", n)
		}
		// The update completes: the next instance runs the new code.
		h.now = h.now.Add(time.Hour)
		next := h.newGuard()
		next.S.TemplateRevision = MinTemplateRevision
		next.S.StackGuardVersion, next.S.GuardVersion = "v0.2.0", "v0.2.0"
		next.CheckDeployment(ctx)
		next.CheckHeldDeployment(ctx)
		if n := countAlerts(h, stale); n != 0 {
			t.Fatalf("%d alerts after the update", n)
		}
	})

	t.Run("a label that stays stale", func(t *testing.T) {
		h := start()
		h.g.CheckDeployment(ctx)
		h.now = h.now.Add(DeploymentAlertHold - time.Minute)
		h.g.CheckHeldDeployment(ctx)
		if n := countAlerts(h, stale); n != 0 {
			t.Fatalf("%d alerts before the hold ends", n)
		}
		h.now = h.now.Add(time.Minute)
		h.g.CheckHeldDeployment(ctx)
		h.g.CheckHeldDeployment(ctx)
		if n := countAlerts(h, stale); n != 1 {
			t.Fatalf("%d alerts once the hold ends", n)
		}
		if _, left := h.state.reported[kindDeployment][seenPrefix+"label:v0.2.0!=v0.1.0"]; left {
			t.Error("first sighting not cleared after the alert")
		}
	})

	t.Run("seen again after a fresh start", func(t *testing.T) {
		h := start()
		h.g.CheckDeployment(ctx)
		h.now = h.now.Add(30 * time.Minute)
		h.g = h.newGuard()
		h.g.S.TemplateRevision = MinTemplateRevision
		h.g.S.StackGuardVersion, h.g.S.GuardVersion = "v0.2.0", "v0.1.0"
		h.g.CheckDeployment(ctx)
		if n := countAlerts(h, stale); n != 1 {
			t.Fatalf("%d alerts on the later cold start", n)
		}
	})

	t.Run("the template check waits too", func(t *testing.T) {
		h := newHarness(t)
		h.g.S.TemplateRevision = MinTemplateRevision - 1
		h.g.CheckDeployment(ctx)
		const older = "stack template is older than this guard needs"
		if n := countAlerts(h, older); n != 0 {
			t.Fatalf("%d alerts on first sighting", n)
		}
		h.now = h.now.Add(DeploymentAlertHold)
		h.g.CheckHeldDeployment(ctx)
		if n := countAlerts(h, older); n != 1 {
			t.Fatalf("%d alerts once the hold ends", n)
		}
	})

	t.Run("no mismatch reads no state", func(t *testing.T) {
		h := newHarness(t)
		h.g.S.TemplateRevision = MinTemplateRevision
		h.g.S.StackGuardVersion, h.g.S.GuardVersion = "v0.1.0", "v0.1.0"
		h.g.CheckDeployment(ctx)
		for i := 0; i < 5; i++ {
			h.g.CheckHeldDeployment(ctx)
		}
		if h.state.reads != 0 {
			t.Fatalf("%d state reads with no mismatch", h.state.reads)
		}
		// Once alerted, invocations stop reading too.
		h.g.S.StackGuardVersion = "v0.0.9"
		persist(h)
		reads := h.state.reads
		h.g.CheckHeldDeployment(ctx)
		if h.state.reads != reads {
			t.Fatal("an alerted mismatch is still read on each invocation")
		}
	})
}
