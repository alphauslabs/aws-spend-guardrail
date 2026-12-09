package activity_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/alphauslabs/aws-spend-guardrail/internal/activity"
	"github.com/alphauslabs/aws-spend-guardrail/internal/activity/activitytest"
)

func TestParseFileApplicationInferenceProfileAndCreate(t *testing.T) {
	now := time.Date(2026, 12, 9, 8, 35, 0, 0, time.UTC)
	profileARN := "arn:aws:bedrock:ap-northeast-1:" + acct1 + ":application-inference-profile/a1b2c3d4e5f6"
	fmARN := "arn:aws:bedrock:ap-northeast-1::foundation-model/anthropic.claude-opus-5-5"
	copyFrom := "arn:aws:bedrock:ap-northeast-1:" + acct1 + ":inference-profile/jp.anthropic.claude-opus-5-5"

	converse := map[string]any{
		"eventTime":          now.Format(time.RFC3339),
		"eventSource":        "bedrock.amazonaws.com",
		"eventName":          "Converse",
		"eventType":          "AwsApiCall",
		"eventCategory":      "Management",
		"awsRegion":          "ap-northeast-1",
		"recipientAccountId": acct1,
		"userIdentity":       map[string]any{"type": "AssumedRole", "arn": "arn:aws:sts::" + acct1 + ":assumed-role/app/s1"},
		"requestParameters":  map[string]any{"modelId": profileARN},
		"additionalEventData": map[string]any{
			"inputTokens":  14163,
			"outputTokens": 2108,
		},
		"resources": []map[string]any{
			{"accountId": acct1, "type": "AWS::Bedrock::Model", "ARN": fmARN},
		},
	}
	create := map[string]any{
		"eventTime":          now.Add(-time.Hour).Format(time.RFC3339),
		"eventSource":        "bedrock.amazonaws.com",
		"eventName":          "CreateInferenceProfile",
		"eventType":          "AwsApiCall",
		"eventCategory":      "Management",
		"awsRegion":          "ap-northeast-1",
		"recipientAccountId": acct1,
		"userIdentity":       map[string]any{"type": "AssumedRole", "arn": "arn:aws:sts::" + acct1 + ":assumed-role/admin/s1"},
		"requestParameters":  map[string]any{"modelSource": map[string]any{"copyFrom": copyFrom}},
		"responseElements":   map[string]any{"inferenceProfileArn": profileARN, "status": "ACTIVE"},
	}
	createDenied := map[string]any{
		"eventTime":          now.Add(-30 * time.Minute).Format(time.RFC3339),
		"eventSource":        "bedrock.amazonaws.com",
		"eventName":          "CreateInferenceProfile",
		"eventType":          "AwsApiCall",
		"eventCategory":      "Management",
		"awsRegion":          "ap-northeast-1",
		"recipientAccountId": acct1,
		"errorCode":          "AccessDeniedException",
		"requestParameters":  map[string]any{"modelSource": map[string]any{"copyFrom": copyFrom}},
		"responseElements":   nil,
	}
	// A non-Bedrock record whose responseElements is not a JSON object must
	// still parse without failing the record.
	nonObjectResp := map[string]any{
		"eventTime":          now.Format(time.RFC3339),
		"eventSource":        "s3.amazonaws.com",
		"eventName":          "PutObject",
		"eventType":          "AwsApiCall",
		"awsRegion":          "ap-northeast-1",
		"recipientAccountId": acct1,
		"responseElements":   "ok",
	}

	recs, err := activity.ParseFile(activitytest.TrailFile(converse, create, createDenied, nonObjectResp))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 4 {
		t.Fatalf("got %d records, want 4", len(recs))
	}
	if recs[0].ModelID != profileARN || recs[0].ResourceModelARN != fmARN {
		t.Errorf("Converse: model %q resource %q, want %q and %q", recs[0].ModelID, recs[0].ResourceModelARN, profileARN, fmARN)
	}
	if recs[1].ModelID != profileARN || recs[1].ResourceModelARN != copyFrom {
		t.Errorf("CreateInferenceProfile: model %q resource %q, want %q and %q", recs[1].ModelID, recs[1].ResourceModelARN, profileARN, copyFrom)
	}
	if recs[2].ModelID != "" || recs[2].ResourceModelARN != "" {
		t.Errorf("refused CreateInferenceProfile must not set profile fields: %+v", recs[2])
	}
	if recs[3].EventName != "PutObject" {
		t.Errorf("non-object responseElements record dropped: %+v", recs[3])
	}
}

type profileRecordPack struct {
	seen   *[]string
	priced map[string]bool
}

func (profileRecordPack) Wants(r activity.Record) bool {
	return r.EventSource == activity.CacheSource || (r.EventSource == "bedrock.amazonaws.com" && r.EventName == "Converse")
}

func (p profileRecordPack) Evaluate(r activity.Record) (*activity.Usage, *activity.Hit) {
	*p.seen = append(*p.seen, r.Account+"|"+r.EventName+"|"+r.ModelID+"->"+r.ResourceModelARN)
	model := r.ModelID
	if r.ResourceModelARN != "" {
		model = r.ResourceModelARN
	}
	unpriced := !p.priced[model]
	return &activity.Usage{Account: r.Account, Time: r.EventTime, Model: model, Region: r.Region, Calls: 1, Unpriced: unpriced}, nil
}

func (p profileRecordPack) Priced(m string) bool           { return p.priced[m] }
func (profileRecordPack) UnknownRates() (float64, float64) { return 0.015, 0.075 }

// Application inference profiles learned from CreateInferenceProfile or from
// runtime resources[] resolve bare profile ids in AWS/Bedrock cache metrics
// and runtime calls without resources[], scoped by account and region, and
// clear stale unpriced entries once learned.
func TestResolveProfilesAcrossTrailAndMetrics(t *testing.T) {
	w := newWorld(t)
	src := &fakeMetrics{}
	w.e.Metrics = []*activity.MetricsReader{{
		Region: "ap-northeast-1", Source: src, Store: w.store, Kind: activity.MetricsCache, Every: 1,
	}}
	p1ARN := "arn:aws:bedrock:ap-northeast-1:" + acct1 + ":application-inference-profile/a1b2c3d4e5f6"
	p2ARN := "arn:aws:bedrock:ap-northeast-1:" + acct1 + ":application-inference-profile/k9m8n7p6q5r4"
	copyFrom := "arn:aws:bedrock:ap-northeast-1:" + acct1 + ":inference-profile/jp.anthropic.claude-opus-5-5"
	fmARN := "arn:aws:bedrock:ap-northeast-1::foundation-model/anthropic.claude-opus-5-5"

	var seen []string
	pack := profileRecordPack{seen: &seen, priced: map[string]bool{copyFrom: true, fmARN: true}}

	// Tick 0: a cache metric for a1b2c3d4e5f6 arrives before any trail record,
	// so it is reported once as unpriced.
	src.points = []activity.MetricPoint{{Account: acct1, Model: "a1b2c3d4e5f6", Minute: w.now.Add(-time.Minute), CacheRead: 1000}}
	if err := w.tickWith(pack); err != nil {
		t.Fatal(err)
	}
	if w.count("unpriced_model unpriced_model:ai:a1b2c3d4e5f6") != 1 {
		t.Fatalf("expected initial unpriced report: %v", w.events)
	}

	// Tick 1: CreateInferenceProfile for a1b2c3d4e5f6 and Converse with
	// resources[] for k9m8n7p6q5r4 arrive in the trail (advance past the
	// reader's 10-minute new-region discovery interval).
	w.now = w.now.Add(11 * time.Minute)
	src.points = nil
	w.bucket.Put(activitytest.TrailKey(base, acct1, "ap-northeast-1", w.now.Add(-time.Minute), "p1"), activitytest.TrailFile(
		map[string]any{
			"eventTime": w.now.Add(-time.Minute).Format(time.RFC3339), "eventSource": "bedrock.amazonaws.com",
			"eventName": "CreateInferenceProfile", "eventType": "AwsApiCall", "awsRegion": "ap-northeast-1",
			"recipientAccountId": acct1,
			"requestParameters":  map[string]any{"modelSource": map[string]any{"copyFrom": copyFrom}},
			"responseElements":   map[string]any{"inferenceProfileArn": p1ARN, "status": "ACTIVE"},
		},
		map[string]any{
			"eventTime": w.now.Add(-time.Minute).Format(time.RFC3339), "eventSource": "bedrock.amazonaws.com",
			"eventName": "Converse", "eventType": "AwsApiCall", "awsRegion": "ap-northeast-1",
			"recipientAccountId":  acct1,
			"requestParameters":   map[string]any{"modelId": p2ARN},
			"additionalEventData": map[string]any{"inputTokens": 100, "outputTokens": 20},
			"resources":           []map[string]any{{"ARN": fmARN}},
		},
	), w.now)
	if err := w.tickWith(pack); err != nil {
		t.Fatal(err)
	}

	// Tick 1 cleared the stale unpriced entry for a1b2c3d4e5f6 because the
	// learned profile maps it to a priced model.
	unpricedSeen := map[string]any{}
	if _, err := w.store.GetMeta(context.Background(), "unpriced.ai", &unpricedSeen); err != nil {
		t.Fatal(err)
	}
	if _, stillThere := unpricedSeen["a1b2c3d4e5f6"]; stillThere {
		t.Fatalf("stale unpriced entry not cleared after learning profile: %v", unpricedSeen)
	}

	// Tick 2: cache metrics for both profiles, a cache metric for another
	// account with the same bare id (must not collide), and a Converse call
	// for a1b2c3d4e5f6 without resources[].
	seen = nil
	w.now = w.now.Add(time.Minute)
	src.points = []activity.MetricPoint{
		{Account: acct1, Model: "a1b2c3d4e5f6", Minute: w.now.Add(-time.Minute), CacheRead: 5000},
		{Account: acct1, Model: "k9m8n7p6q5r4", Minute: w.now.Add(-time.Minute), CacheWrite: 2000},
		{Account: acct2, Model: "a1b2c3d4e5f6", Minute: w.now.Add(-time.Minute), CacheRead: 1000},
	}
	w.bucket.Put(activitytest.TrailKey(base, acct1, "ap-northeast-1", w.now.Add(-time.Minute), "p2"), activitytest.TrailFile(
		map[string]any{
			"eventTime": w.now.Add(-time.Minute).Format(time.RFC3339), "eventSource": "bedrock.amazonaws.com",
			"eventName": "Converse", "eventType": "AwsApiCall", "awsRegion": "ap-northeast-1",
			"recipientAccountId":  acct1,
			"requestParameters":   map[string]any{"modelId": p1ARN},
			"additionalEventData": map[string]any{"inputTokens": 50, "outputTokens": 10},
		},
	), w.now)
	if err := w.tickWith(pack); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(seen, "\n")
	for _, want := range []string{
		acct1 + "|Converse|" + p1ARN + "->" + copyFrom,
		acct1 + "|CacheTokens|a1b2c3d4e5f6->" + copyFrom,
		acct1 + "|CacheTokens|k9m8n7p6q5r4->" + fmARN,
		acct2 + "|CacheTokens|a1b2c3d4e5f6->",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in:\n%s", want, joined)
		}
	}
	// Verify AppProfiles helper exposes the persisted map.
	got, err := activity.AppProfiles(context.Background(), w.store)
	if err != nil {
		t.Fatal(err)
	}
	if got[acct1+"|ap-northeast-1|a1b2c3d4e5f6"] != copyFrom || got[acct1+"|ap-northeast-1|k9m8n7p6q5r4"] != fmARN {
		t.Fatalf("persisted profiles %v", got)
	}
}
