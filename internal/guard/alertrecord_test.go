package guard

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/alphauslabs/aws-spend-guardrail/schema"
)

// Each send is its own event: the same alert sent twice, hours apart, is two
// events; a refused alert is recorded as not delivered, with its error
// (record-alerts-in-inbox D2).
func TestRecordAlert(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.g.RecordAlert(ctx, "[123456789012] guardrail: config refresh failing", "body", nil)
	h.now = h.now.Add(6 * time.Hour)
	h.g.RecordAlert(ctx, "[123456789012] guardrail: config refresh failing", "body", nil)
	h.g.RecordAlert(ctx, "[123456789012] guardrail: other", "body", errors.New("sns: throttled"))
	var got []map[string]any
	ids := map[string]bool{}
	for _, e := range h.events.list {
		if e.Kind != schema.KindAlert {
			continue
		}
		ids[e.ID] = true
		var d map[string]any
		_ = json.Unmarshal(e.Detail, &d)
		got = append(got, d)
	}
	if len(got) != 3 || len(ids) != 3 {
		t.Fatalf("%d alert events, %d ids", len(got), len(ids))
	}
	if got[2]["delivered"] != false || got[2]["error"] != "sns: throttled" || got[0]["delivered"] != true || got[0]["error"] != nil {
		t.Fatalf("details %v", got)
	}
}
