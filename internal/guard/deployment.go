package guard

import (
	"context"
	"fmt"
	"time"
)

// MinTemplateRevision is the lowest stack template revision this code needs
// (add-guard-upgrades D2). Bump it, and TEMPLATE_REVISION in
// guard/template.yaml, whenever the code needs a template resource,
// permission, parameter, or environment variable older templates lack, or
// a stack must take a template change (revision 9: the one-guard claim,
// refuse-second-guard; revision 10: ExportDailyCosts, add-daily-cost-extract;
// revision 11: MantleRegions renamed MetricRegions, count-prompt-cache).
const MinTemplateRevision = 11

// kindDeployment keys the deployment mismatches already alerted, one per pair
// of values, in the reported store.
const kindDeployment = "deployment"

// labelMismatch reports whether the stack's GuardVersion label differs from
// the version built into the code; "dev" or an empty label on either side is
// not a mismatch.
func (g *Guard) labelMismatch() bool {
	a, b := g.S.StackGuardVersion, g.S.GuardVersion
	return a != "" && b != "" && a != "dev" && b != "dev" && a != b
}

// DeploymentAlertHold is how long a deployment mismatch must last before the
// guard alerts on it (hold-deployment-alerts D1). A stack update changes the
// function's settings a few seconds before its code, so an instance started
// in between sees the new label with the old code; that instance gets no
// further invocations once the update completes, so its mismatch never lasts.
const DeploymentAlertHold = 10 * time.Minute

// seenPrefix marks the first sighting of a held mismatch in the reported
// store, under the same kind as the alert key it precedes.
const seenPrefix = "seen:"

// CheckDeployment alerts once for each stack that doesn't match its code: a
// template older than the code needs (D2), or a GuardVersion label that
// differs from the built-in version (D4). Each alert waits until the mismatch
// has lasted DeploymentAlertHold. The guard keeps running either way. Called
// at cold start, after SetCodeHash.
func (g *Guard) CheckDeployment(ctx context.Context) {
	g.deploymentHeld = g.checkDeployment(ctx)
}

// CheckHeldDeployment checks again a mismatch this instance saw and hasn't
// alerted yet (hold-deployment-alerts D2). Called at the start of every
// invocation; with nothing held it does nothing.
func (g *Guard) CheckHeldDeployment(ctx context.Context) {
	if g.deploymentHeld {
		g.deploymentHeld = g.checkDeployment(ctx)
	}
}

// checkDeployment reports whether a mismatch is still waiting to be alerted.
func (g *Guard) checkDeployment(ctx context.Context) bool {
	type mismatch struct{ key, subject, msg string }
	var found []mismatch
	if have := g.S.TemplateRevision; have < MinTemplateRevision {
		haveText := fmt.Sprintf("revision %d", have)
		if have == 0 {
			haveText = "no revision (a template from before revisions were recorded)"
		}
		found = append(found, mismatch{fmt.Sprintf("template:%d<%d", have, MinTemplateRevision), "guardrail: stack template is older than this guard needs",
			fmt.Sprintf("The guard's code (%s) needs stack template revision %d, and the stack has %s. Update the stack with this release's template.yaml (see docs/upgrade.md). Until then the guard keeps running, but features whose resources or permissions the old template lacks fail with their own errors.",
				g.S.GuardVersion, MinTemplateRevision, haveText)})
	}
	if g.labelMismatch() {
		found = append(found, mismatch{fmt.Sprintf("label:%s!=%s", g.S.StackGuardVersion, g.S.GuardVersion), "guardrail: stack GuardVersion label is stale",
			fmt.Sprintf("The stack's GuardVersion parameter says %s, but the running code is %s. Events report %s. Set GuardVersion to %s when you next update the stack.",
				g.S.StackGuardVersion, g.S.GuardVersion, g.S.GuardVersion, g.S.GuardVersion)})
	}
	if len(found) == 0 {
		return false
	}
	seen, err := g.State.Reported(ctx, kindDeployment)
	if err != nil {
		return true // alert later rather than on every invocation while state is unreadable
	}
	now := g.now()
	held := false
	for _, m := range found {
		if _, ok := seen[m.key]; ok {
			continue
		}
		first, ok := seen[seenPrefix+m.key]
		if !ok {
			_ = g.State.MarkReported(ctx, kindDeployment, seenPrefix+m.key, now)
			held = true
			continue
		}
		if now.Sub(first) < DeploymentAlertHold {
			held = true
			continue
		}
		g.alert(ctx, m.subject, m.msg)
		_ = g.State.MarkReported(ctx, kindDeployment, m.key, now)
		_ = g.State.ClearReported(ctx, kindDeployment, seenPrefix+m.key)
	}
	return held
}
