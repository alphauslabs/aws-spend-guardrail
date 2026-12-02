package awsx

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/alphauslabs/aws-spend-guardrail/internal/guard"
	"github.com/alphauslabs/aws-spend-guardrail/internal/jennah"
	"github.com/alphauslabs/aws-spend-guardrail/schema"
	"github.com/aws/aws-sdk-go-v2/service/sns"
)

type failingSNS struct{}

func (failingSNS) Publish(context.Context, *sns.PublishInput, ...func(*sns.Options)) (*sns.PublishOutput, error) {
	return nil, errors.New("sns: throttled")
}

type recorded struct {
	subject, msg string
	err          error
}

// The hook sees the alert exactly as sent: account names, the payer prefix,
// and the subject trimmed to SNS's limit (record-alerts-in-inbox D1).
func TestAlertsRecordWhatWasSent(t *testing.T) {
	f := &fakeSNSPublish{}
	var got []recorded
	a := &Alerts{API: f, Prefix: "[339712710400]", Names: namesOf(map[string]string{"730335604511": "e2enormal"}),
		Record: func(_ context.Context, s, m string, err error) { got = append(got, recorded{s, m, err}) }}
	if err := a.Alert(context.Background(), "guardrail: 730335604511 cut off", "Account 730335604511 is cut off."); err != nil {
		t.Fatal(err)
	}
	long := "guardrail: " + strings.Repeat("x", 200)
	if err := a.Alert(context.Background(), long, "body"); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].subject != "[339712710400] guardrail: 730335604511 (e2enormal) cut off" ||
		got[0].msg != "Account 730335604511 (e2enormal) is cut off." || got[0].err != nil {
		t.Fatalf("recorded %+v", got)
	}
	if got[1].subject != f.subject || len(got[1].subject) != maxSubject {
		t.Fatalf("trimmed subject: recorded %q, sent %q", got[1].subject, f.subject)
	}
}

// A refused alert is recorded with its error, and the error is still returned.
func TestAlertsRecordRefusedAlert(t *testing.T) {
	var got []recorded
	a := &Alerts{API: failingSNS{}, Record: func(_ context.Context, s, m string, err error) { got = append(got, recorded{s, m, err}) }}
	err := a.Alert(context.Background(), "guardrail: test", "body")
	if err == nil || len(got) != 1 || got[0].err == nil {
		t.Fatalf("err %v, recorded %+v", err, got)
	}
}

type sink struct{ list []jennah.Event }

func (s *sink) Emit(_ context.Context, e jennah.Event) error { s.list = append(s.list, e); return nil }

// Wired as in guard/main.go, an alert the guard sends reaches the inbox as an
// alert event carrying the text as emailed. The AI guard's engine alerts
// through the same guard helper (internal/guard/fast.go), so this is its path.
func TestGuardAlertsAreRecordedAsEvents(t *testing.T) {
	f := &fakeSNSPublish{}
	ev := &sink{}
	alerts := &Alerts{API: f, Prefix: "[339712710400]"}
	g := &guard.Guard{S: guard.Settings{GuardVersion: "v-test"}, Alerts: alerts, Events: ev,
		Now: func() time.Time { return time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC) }}
	alerts.Record = g.RecordAlert
	g.SetCodeHash(context.Background(), "", errors.New("no lambda access")) // alerts locally
	if len(ev.list) != 1 || ev.list[0].Kind != schema.KindAlert || ev.list[0].GuardVersion != "v-test" {
		t.Fatalf("events %+v", ev.list)
	}
	var d map[string]any
	if err := json.Unmarshal(ev.list[0].Detail, &d); err != nil {
		t.Fatal(err)
	}
	if d["subject"] != f.subject || d["message"] != f.msg || d["delivered"] != true {
		t.Fatalf("detail %v, sent %q / %q", d, f.subject, f.msg)
	}
}
