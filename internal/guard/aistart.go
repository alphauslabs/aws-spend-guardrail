package guard

import (
	"context"
	"fmt"
	"time"
)

// metaAIStart keeps whether the AI guard is failing to start, across the
// function's instances (fix-ai-guard-start D3).
const metaAIStart = "ai_start"

type aiStartState struct {
	Failing bool      `json:"failing,omitempty"`
	Since   time.Time `json:"since,omitempty"`
	Error   string    `json:"error,omitempty"`
}

// StartAI starts the AI guard if it isn't running: at setup, and at the
// start of every trail run while it isn't, so a failure at start recovers
// within a minute of its cause going away (fix-ai-guard-start D2). It alerts
// once when the start first fails, across instances and retries, and once
// when it starts after a failure (D3).
func (g *Guard) StartAI(ctx context.Context) {
	if g.AIStart == nil || g.Fast != nil {
		return
	}
	fast, err := g.AIStart(ctx)
	var st aiStartState
	_, readErr := g.State.Meta(ctx, metaAIStart, &st)
	if err != nil {
		switch {
		case readErr != nil:
			// The state can't be read: alert once per instance, as before.
			if !g.aiStartAlerted {
				g.aiStartAlerted = true
				g.alert(ctx, "guardrail: AI guard not started", AINotStarted(err))
			}
		case !st.Failing:
			g.alert(ctx, "guardrail: AI guard not started", AINotStarted(err))
			_ = g.State.SetMeta(ctx, metaAIStart, aiStartState{Failing: true, Since: g.now().UTC(), Error: err.Error()})
		}
		return
	}
	g.Fast = fast
	if readErr == nil && st.Failing {
		g.alert(ctx, "guardrail: AI guard started", fmt.Sprintf(
			"The AI guard started and watches AI spend again. It was off for %s, since %s, so calls in that time were not counted toward caps.",
			offFor(g.now().Sub(st.Since)), st.Since.UTC().Format("2006-01-02 15:04 UTC")))
		_ = g.State.SetMeta(ctx, metaAIStart, aiStartState{})
	}
}

// AINotStarted is the alert body when the AI guard can't start; the budget
// guard keeps working.
func AINotStarted(err error) string {
	return withError("The AI guard could not start, so AI spend is not being watched. The budget guard keeps working. The guard tries again every minute, and alerts again when the AI guard starts.", err)
}

// offFor writes how long the AI guard was off, in whole minutes.
func offFor(d time.Duration) string {
	if d < time.Minute {
		return "less than a minute"
	}
	return durationWords(d.Truncate(time.Minute))
}
