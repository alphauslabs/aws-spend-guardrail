package activity_test

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/alphauslabs/aws-spend-guardrail/internal/activity"
	"github.com/alphauslabs/aws-spend-guardrail/internal/activity/activitytest"
	"github.com/alphauslabs/aws-spend-guardrail/internal/packs/ai"
)

// callerPricePack is pricePack naming the caller as the AI pack does.
type callerPricePack struct{ pricePack }

func (p callerPricePack) Evaluate(r activity.Record) (*activity.Usage, *activity.Hit) {
	u, h := p.pricePack.Evaluate(r)
	if u != nil {
		u.CallerKey, u.CallerID = ai.CallerOf(r.CallerARN, r.PrincipalID)
	}
	return u, h
}

// fakeCallerPolicies holds at most perPolicy unique ids in each of slots
// policies.
type fakeCallerPolicies struct {
	slots, perPolicy int
	held             map[int][]string // what the last Sync left in each policy
	syncs            int
	err              error
}

func (f *fakeCallerPolicies) Slots() int             { return f.slots }
func (f *fakeCallerPolicies) Fits(ids []string) bool { return len(ids) <= f.perPolicy }
func (f *fakeCallerPolicies) Sync(_ context.Context, cuts []activity.Cutoff) error {
	f.syncs++
	if f.err != nil {
		return f.err
	}
	f.held = map[int][]string{}
	for _, c := range cuts {
		f.held[c.Policy] = append(f.held[c.Policy], c.UniqueIDs...)
	}
	for _, v := range f.held {
		sort.Strings(v)
	}
	return nil
}

type callerWorld struct {
	*world
	callers map[string]map[string]activity.Caps // account -> caller key -> caps
	cp      *fakeCallerPolicies
}

func newCallerWorld(t *testing.T) *callerWorld {
	return &callerWorld{world: newWorld(t), callers: map[string]map[string]activity.Caps{}, cp: &fakeCallerPolicies{slots: 3, perPolicy: 2}}
}

func (w *callerWorld) runs() []activity.PackRun {
	r := w.world.runs()
	r[0].Pack = callerPricePack{}
	r[0].CallersFor = func(a string) map[string]activity.Caps { return w.callers[a] }
	r[0].CallerPolicies = w.cp
	return r
}

func (w *callerWorld) run() {
	w.t.Helper()
	if err := w.e.Tick(context.Background(), w.runs()); err != nil {
		w.t.Fatalf("tick: %v", err)
	}
}

// roleCall writes one file with a call by a role session carrying principal.
func (w *callerWorld) roleCall(account, role, principal string, tokens int64) {
	w.n++
	rec := activitytest.BedrockCall(account, "us-east-1", "m", "arn:aws:sts::"+account+":assumed-role/"+role+"/s", w.now.Add(-time.Minute), tokens, 10, false)
	if principal != "" {
		rec = activitytest.WithPrincipal(rec, principal+":s")
	}
	w.bucket.Put(activitytest.TrailKey(base, account, "us-east-1", w.now.Add(-time.Minute), string(rune('a'+w.n))), activitytest.TrailFile(rec), w.now)
}

func (w *callerWorld) next() { w.now = w.now.Add(time.Minute) }

func (w *callerWorld) callerCuts() []activity.Cutoff {
	cuts, _ := w.store.Cutoffs(context.Background(), activity.CallerPack("ai"))
	return cuts
}

const roleA, roleB = "AROAEXAMPLEROLEAAAAA", "AROAEXAMPLEROLEBBBBB"

func TestCallerCapCutsOffOnlyThatCaller(t *testing.T) {
	w := newCallerWorld(t)
	w.caps[acct1] = activity.Caps{Daily: 100, Enforce: true}
	w.callers[acct1] = map[string]activity.Caps{"role/app-chatbot": {Daily: 5, Enforce: true}}
	w.roleCall(acct1, "app-chatbot", roleA, 3000)
	w.roleCall(acct1, "app-search", roleB, 9000)
	w.run()
	if len(w.callerCuts()) != 0 {
		t.Fatalf("cut off under the cap: %v", w.events)
	}
	w.roleCall(acct1, "app-chatbot", roleA, 3000)
	w.next()
	w.run()
	cuts := w.callerCuts()
	if len(cuts) != 1 || cuts[0].ID != "ai:"+acct1+":20261111T1001:role/app-chatbot" || cuts[0].Policy != 1 || !cuts[0].Attached {
		t.Fatalf("caller cutoffs %+v", cuts)
	}
	if got := w.cp.held[1]; len(got) != 1 || got[0] != roleA {
		t.Fatalf("policy 1 holds %v", w.cp.held)
	}
	if w.policies.Attached["p-ai/"+acct1] || w.count("cutoff ai:"+acct1+":20261111T1001:role/app-chatbot") != 1 {
		t.Fatalf("account cut off, or no caller cutoff event: %v %v", w.policies.Calls, w.events)
	}
	acctTotals, _ := w.store.Totals(context.Background(), "ai", acct1, w.now)
	roleTotals, _ := w.store.Totals(context.Background(), "ai", activity.CallerTotalsKey(acct1, "role/app-chatbot"), w.now)
	other, _ := w.store.Totals(context.Background(), "ai", activity.CallerTotalsKey(acct1, "role/app-search"), w.now)
	if acctTotals.Day != 15 || roleTotals.Day != 6 || other.Day != 0 {
		t.Fatalf("totals: account %v, role %v, unnamed role %v", acctTotals.Day, roleTotals.Day, other.Day)
	}
	// More calls: no second cutoff.
	w.roleCall(acct1, "app-chatbot", roleA, 3000)
	w.next()
	w.run()
	if len(w.callerCuts()) != 1 || w.count("cutoff ") != 1 {
		t.Fatalf("cut off twice: %v", w.events)
	}
}

func TestCallerDryRunReportsHourly(t *testing.T) {
	w := newCallerWorld(t)
	w.callers[acct1] = map[string]activity.Caps{"role/app": {Hourly: 1}}
	for i := 0; i < 4; i++ {
		w.roleCall(acct1, "app", roleA, 2000)
		w.run()
		w.next()
	}
	if w.count("would_cutoff ") != 1 || len(w.cp.held) != 0 || len(w.policies.Calls) != 0 {
		t.Fatalf("dry-run: %v %v %v", w.events, w.cp.held, w.policies.Calls)
	}
	w.now = w.now.Add(time.Hour)
	w.roleCall(acct1, "app", roleA, 2000)
	w.run()
	if w.count("would_cutoff ") != 2 {
		t.Fatalf("dry-run not reported again after the hour: %v", w.events)
	}
}

func TestCallerSkippedWhileAccountIsCutOff(t *testing.T) {
	w := newCallerWorld(t)
	w.caps[acct1] = activity.Caps{Hourly: 1, Enforce: true}
	w.callers[acct1] = map[string]activity.Caps{"role/app": {Hourly: 1, Enforce: true}}
	w.roleCall(acct1, "app", roleA, 2000)
	w.run()
	if !w.policies.Attached["p-ai/"+acct1] || len(w.callerCuts()) != 0 {
		t.Fatalf("account %v, callers %+v", w.policies.Calls, w.callerCuts())
	}
}

func TestCallerLifts(t *testing.T) {
	for _, tc := range []struct {
		name string
		lift func(w *callerWorld, id string)
	}{
		{"lift approved", func(w *callerWorld, id string) { w.lifts[id] = true }},
		{"cap raised", func(w *callerWorld, _ string) {
			w.callers[acct1]["role/app"] = activity.Caps{Hourly: 10, Enforce: true}
		}},
		{"cap removed", func(w *callerWorld, _ string) {
			w.callers[acct1]["role/app"] = activity.Caps{Daily: 10, Enforce: true}
		}},
		{"caller entry removed", func(w *callerWorld, _ string) { delete(w.callers[acct1], "role/app") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newCallerWorld(t)
			w.callers[acct1] = map[string]activity.Caps{"role/app": {Hourly: 1, Enforce: true}}
			w.roleCall(acct1, "app", roleA, 2000)
			w.run()
			first := w.callerCuts()[0].ID
			tc.lift(w, first)
			w.next()
			w.run()
			if len(w.callerCuts()) != 0 || w.count("cutoff_lifted ") != 1 || len(w.cp.held) != 0 {
				t.Fatalf("not lifted: %+v %v %v", w.callerCuts(), w.events, w.cp.held)
			}
			if tc.name != "lift approved" {
				return
			}
			// A new breach after the lift gets a new cutoff id.
			w.next()
			w.roleCall(acct1, "app", roleA, 1000)
			w.run()
			if cuts := w.callerCuts(); len(cuts) != 1 || cuts[0].ID == first {
				t.Fatalf("after a new breach: %+v", cuts)
			}
		})
	}
}

func TestCallerCreatedAgainIsDeniedByItsNewID(t *testing.T) {
	w := newCallerWorld(t)
	w.callers[acct1] = map[string]activity.Caps{"role/app": {Hourly: 1, Enforce: true}}
	w.roleCall(acct1, "app", roleA, 2000)
	w.run()
	id := w.callerCuts()[0].ID
	w.next()
	w.roleCall(acct1, "app", roleB, 100) // the role was deleted and created again
	w.run()
	cuts := w.callerCuts()
	if len(cuts) != 1 || cuts[0].ID != id || len(cuts[0].UniqueIDs) != 2 {
		t.Fatalf("cutoffs %+v", cuts)
	}
	if got := w.cp.held[1]; len(got) != 2 || got[0] != roleA || got[1] != roleB {
		t.Fatalf("policy 1 holds %v", w.cp.held)
	}
	if w.count("caller_id_added ") != 1 {
		t.Fatalf("events %v", w.events)
	}
}

func TestCallerPoliciesFillInOrderThenFallBack(t *testing.T) {
	w := newCallerWorld(t)
	w.cp = &fakeCallerPolicies{slots: 2, perPolicy: 1}
	w.callers[acct1] = map[string]activity.Caps{"role/a": {Hourly: 1, Enforce: true}, "role/b": {Hourly: 1, Enforce: true}}
	w.callers[acct2] = map[string]activity.Caps{"role/c": {Hourly: 1, Enforce: true}}
	w.roleCall(acct1, "a", roleA, 2000)
	w.run()
	w.next()
	w.roleCall(acct1, "b", roleB, 2000)
	w.run()
	if w.cp.held[1][0] != roleA || w.cp.held[2][0] != roleB {
		t.Fatalf("not filled in order: %v", w.cp.held)
	}
	// Both policies are full: the third caller's account is cut off instead.
	w.next()
	w.roleCall(acct2, "c", "AROAEXAMPLEROLECCCCC", 2000)
	w.run()
	if !w.policies.Attached["p-ai/"+acct2] || len(w.callerCuts()) != 2 {
		t.Fatalf("no account fallback: %v %+v", w.policies.Calls, w.callerCuts())
	}
	found := false
	for _, a := range w.alerts {
		found = found || strings.Contains(a, acct2+" cut off")
	}
	if !found {
		t.Fatalf("alerts %v", w.alerts)
	}
	// Lifting the first frees its room; the second stays where it is.
	w.lifts[w.callerCuts()[0].ID] = true
	w.next()
	w.run()
	if len(w.cp.held[1]) != 0 || w.cp.held[2][0] != roleB {
		t.Fatalf("after a lift: %v", w.cp.held)
	}
}

func TestCallerWithoutUniqueIDCutsOffTheAccount(t *testing.T) {
	w := newCallerWorld(t)
	w.callers[acct1] = map[string]activity.Caps{"role/app": {Hourly: 1, Enforce: true}}
	w.roleCall(acct1, "app", "", 2000)
	w.run()
	if !w.policies.Attached["p-ai/"+acct1] || len(w.callerCuts()) != 0 {
		t.Fatalf("account %v, callers %+v", w.policies.Calls, w.callerCuts())
	}
}

func TestCallerPolicyFailureAlertsOnceAndRetries(t *testing.T) {
	w := newCallerWorld(t)
	w.cp.err = errors.New("AccessDeniedException")
	w.callers[acct1] = map[string]activity.Caps{"role/app": {Hourly: 1, Enforce: true}}
	w.roleCall(acct1, "app", roleA, 2000)
	if err := w.e.Tick(context.Background(), w.runs()); err == nil {
		t.Fatal("want an error")
	}
	w.next()
	_ = w.e.Tick(context.Background(), w.runs())
	n := 0
	for _, a := range w.alerts {
		if a == "guardrail: caller cutoff policies not updated" {
			n++
		}
	}
	if n != 1 || w.cp.syncs != 2 {
		t.Fatalf("alerts %v, syncs %d", w.alerts, w.cp.syncs)
	}
	w.cp.err = nil
	w.next()
	w.run()
	if w.cp.held[1][0] != roleA || w.alerts[len(w.alerts)-1] != "guardrail: caller cutoff policies updated again" {
		t.Fatalf("held %v, alerts %v", w.cp.held, w.alerts)
	}
}
