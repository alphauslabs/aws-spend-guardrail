package guard

import (
	"context"
	"errors"
	"testing"
	"time"
)

// starter returns an AIStart that fails until ok is set, then returns fast.
func starter(fast *FastPath, ok *bool, calls *int) func(context.Context) (*FastPath, error) {
	return func(context.Context) (*FastPath, error) {
		*calls++
		if !*ok {
			return nil, errors.New("find the region of trail bucket b: AccessDenied")
		}
		return fast, nil
	}
}

// A failed start is retried on each trail run, alerting once for the failure
// across instances, and once when it starts (fix-ai-guard-start D2, D3).
func TestAIStartRetriedAndAlertedOnce(t *testing.T) {
	h := newHarness(t)
	withFast(t, h)
	fast := h.g.Fast
	h.g.Fast = nil
	h.publish(`{"payer_account_id":"` + payer + `","scopes":[],"ai":{"defaults":{"mode":"dry-run"}}}`)
	h.pull()
	ok, calls := false, 0

	h.g.AIStart = starter(fast, &ok, &calls)
	h.g.StartAI(context.Background()) // setup
	h.trail()                         // a minute later, still failing
	if h.g.Fast != nil || calls != 2 || h.alerts.count("AI guard not started") != 1 {
		t.Fatalf("fast %v, calls %d, alerts %v", h.g.Fast, calls, h.alerts.list)
	}
	if !h.alerts.has("tries again every minute") {
		t.Errorf("alert text: %v", h.alerts.list)
	}

	// A new instance, still failing: no second alert.
	h.g = h.newGuard()
	h.g.AIStart = starter(fast, &ok, &calls)
	h.g.StartAI(context.Background())
	h.now = h.now.Add(17 * time.Minute)
	h.trail()
	if h.alerts.count("AI guard not started") != 1 {
		t.Fatalf("alerted again from a new instance: %v", h.alerts.list)
	}

	// The cause goes away: the next trail run starts it, and says so once.
	ok = true
	h.trail()
	if h.g.Fast != fast || h.alerts.count("AI guard started") != 1 || !h.alerts.has("It was off for 17 minutes") {
		t.Fatalf("fast %v, alerts %v", h.g.Fast == fast, h.alerts.list)
	}
	h.trail()
	if calls != 5 || h.alerts.count("AI guard started") != 1 {
		t.Fatalf("started again: calls %d, alerts %v", calls, h.alerts.list)
	}

	// A later failure, after a restart, is a new failure: alerted again.
	ok = false
	h.g = h.newGuard()
	h.g.AIStart = starter(fast, &ok, &calls)
	h.g.StartAI(context.Background())
	if h.alerts.count("AI guard not started") != 2 {
		t.Fatalf("a new failure must alert: %v", h.alerts.list)
	}
}

// A start that succeeds the first time alerts nothing.
func TestAIStartFirstTimeIsQuiet(t *testing.T) {
	h := newHarness(t)
	withFast(t, h)
	fast := h.g.Fast
	h.g.Fast = nil
	ok, calls := true, 0
	h.g.AIStart = starter(fast, &ok, &calls)
	h.g.StartAI(context.Background())
	if h.g.Fast != fast || len(h.alerts.list) != 0 {
		t.Fatalf("fast %v, alerts %v", h.g.Fast == fast, h.alerts.list)
	}
}

type metaFails struct{ StateStore }

func (metaFails) Meta(context.Context, string, any) (bool, error) {
	return false, errors.New("dynamodb: throttled")
}

// When the state can't be read, the guard alerts once per instance rather
// than staying silent (fix-ai-guard-start D3).
func TestAIStartAlertsWhenStateUnreadable(t *testing.T) {
	h := newHarness(t)
	h.g.State = metaFails{h.g.State}
	ok, calls := false, 0
	h.g.AIStart = starter(nil, &ok, &calls)
	for i := 0; i < 3; i++ {
		h.g.StartAI(context.Background())
	}
	if calls != 3 || h.alerts.count("AI guard not started") != 1 {
		t.Fatalf("calls %d, alerts %v", calls, h.alerts.list)
	}
}
