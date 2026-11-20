package config

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestAISchemaAgreesWithGo(t *testing.T) {
	var s struct {
		Properties struct {
			AI struct {
				Properties map[string]struct {
					Items struct {
						Pattern string `json:"pattern"`
					} `json:"items"`
				} `json:"properties"`
			} `json:"ai"`
		} `json:"properties"`
		Defs struct {
			Caps   struct{ Properties map[string]json.RawMessage } `json:"ai_caps"`
			Scope  struct{ Properties map[string]json.RawMessage } `json:"ai_scope"`
			Caller struct {
				Properties map[string]struct {
					Pattern string `json:"pattern"`
				} `json:"properties"`
			} `json:"ai_caller"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(SchemaJSON, &s); err != nil {
		t.Fatal(err)
	}
	var aiNames []string
	for k := range s.Properties.AI.Properties {
		aiNames = append(aiNames, k)
	}
	sameSet(t, "ai fields", aiNames, aiFields)
	sameSet(t, "ai cap fields", keys(s.Defs.Caps.Properties), capFields)
	sameSet(t, "ai scope fields", keys(s.Defs.Scope.Properties), aiScopeFld)
	var callerNames []string
	for k, p := range s.Defs.Caller.Properties {
		callerNames = append(callerNames, k)
		if (k == "role" || k == "user") && p.Pattern != IAMNamePattern {
			t.Errorf("caller %s pattern: schema %q, Go %q", k, p.Pattern, IAMNamePattern)
		}
	}
	sameSet(t, "ai caller fields", callerNames, callerFlds)
	if got := s.Properties.AI.Properties["lifts"].Items.Pattern; got != LiftIDPattern {
		t.Errorf("lift pattern: schema %q, Go %q", got, LiftIDPattern)
	}
	if got := s.Properties.AI.Properties["regions"].Items.Pattern; got != regionRe.String() {
		t.Errorf("region pattern: schema %q, Go %q", got, regionRe.String())
	}
	if got := s.Properties.AI.Properties["api_key_callers"].Items.Pattern; got != iamCallRe.String() {
		t.Errorf("caller pattern: schema %q, Go %q", got, iamCallRe.String())
	}
}

func TestMinimalAISection(t *testing.T) {
	d := mustParse(t, `{"payer_account_id":"123456789012","scopes":[],"ai":{"defaults":{"monthly_usd":500},"scopes":[{"account_id":"111122223333"}]}}`)
	ai := d.Resolve().AI
	s, ok := ai.Scope(Target{Kind: "account", ID: "111122223333"})
	if !ok || s.MonthlyUSD != 500 || s.HourlyUSD != 0 || s.Mode != ModeDryRun {
		t.Fatalf("resolved AI scope: %+v %v", s, ok)
	}
	if ai.Models != nil || ai.Regions != nil || ai.APIKeyCallers != nil {
		t.Fatalf("absent allowlists must stay nil (any): %+v", ai)
	}
	if d := mustParse(t, `{"payer_account_id":"123456789012","scopes":[]}`); d.Resolve().AI != nil {
		t.Fatal("no ai section resolves to nil")
	}
}

func TestAIValidation(t *testing.T) {
	base := `{"payer_account_id":"123456789012","scopes":[],"ai":`
	cases := []struct{ ai, field, msg string }{
		{`{"scopes":[{"account_id":"111122223333","hourly_usd":-1}]}`, "ai.scopes[0].hourly_usd", "must not be negative"},
		{`{"defaults":{"daily_usd":"5"}}`, "ai.defaults.daily_usd", "must be a number"},
		{`{"scopes":[{"account_id":"111122223333"},{"account_id":"111122223333"}]}`, "ai.scopes[1]", "already an AI scope"},
		{`{"scopes":[{"ou_id":"r-ab12"}]}`, "ai.scopes[0].ou_id", "organization root"},
		{`{"prices":{"amazon.nova-micro-v1:0":{"input_per_1k":0.1}}}`, "ai.prices.amazon.nova-micro-v1:0.output_per_1k", "is required"},
		{`{"prices":{"m":{"input_per_1k":-0.1,"output_per_1k":0.1}}}`, "ai.prices.m.input_per_1k", "must not be negative"},
		{`{"lifts":["ai:1111:x"]}`, "ai.lifts[0]", "cutoff id"},
		{`{"regions":["useast1"]}`, "ai.regions[0]", "AWS region"},
		{`{"api_key_callers":["bob"]}`, "ai.api_key_callers[0]", "IAM user or role ARN"},
		{`{"models":["a","a"]}`, "ai.models[1]", "listed twice"},
		{`{"budget":1}`, "ai.budget", "unknown field"},
		{`{"scopes":[{"account_id":"111122223333","mode":"off"}]}`, "ai.scopes[0].mode", "must be one of"},
	}
	for _, c := range cases {
		probs := problems(t, base+c.ai+`}`, Options{})
		if !hasProblem(probs, c.field, c.msg) {
			t.Errorf("%s: want %q at %q, got %v", c.ai, c.msg, c.field, probs)
		}
	}
}

// ai.unknown_models (add-unknown-model-policy): resolved to cutoff when
// absent, and only cutoff or count are accepted.
func TestUnknownModelsSetting(t *testing.T) {
	parse := func(ai string) (*Resolved, error) {
		d, err := Parse([]byte(`{"payer_account_id":"123456789012","scopes":[],"ai":`+ai+`}`), Options{})
		if err != nil {
			return nil, err
		}
		return d.Resolve(), nil
	}
	for ai, want := range map[string]string{`{}`: UnknownCutoff, `{"unknown_models":"cutoff"}`: UnknownCutoff, `{"unknown_models":"count"}`: UnknownCount} {
		r, err := parse(ai)
		if err != nil || r.AI.UnknownModels != want || r.AI.CountsUnknown() != (want == UnknownCount) {
			t.Errorf("%s: %+v %v", ai, r, err)
		}
	}
	_, err := parse(`{"unknown_models":"allow"}`)
	if err == nil || !strings.Contains(err.Error(), "ai.unknown_models") || !strings.Contains(err.Error(), `"cutoff" (the default) or "count"`) {
		t.Errorf("allow: %v", err)
	}
	var none *ResolvedAI
	if none.CountsUnknown() {
		t.Error("no AI section counts nothing")
	}
}

// Caller caps (add-caller-caps): resolved per scope, sorted by key, with no
// caps inherited from the defaults.
func TestCallersResolve(t *testing.T) {
	d := mustParse(t, `{"payer_account_id":"123456789012","scopes":[],"ai":{"defaults":{"daily_usd":100},"scopes":[
		{"account_id":"111122223333","callers":[{"user":"BedrockAPIKey_ab12","monthly_usd":100},{"role":"app-chatbot","daily_usd":20}]},
		{"ou_id":"ou-ab12-cd34ef56","mode":"enforce","callers":[{"role":"app-chatbot","hourly_usd":2}]}]}}`)
	ai := d.Resolve().AI
	acct, _ := ai.Scope(Target{Kind: "account", ID: "111122223333"})
	want := []ResolvedAICaller{{Key: "role/app-chatbot", DailyUSD: 20}, {Key: "user/BedrockAPIKey_ab12", MonthlyUSD: 100}}
	if fmt.Sprint(acct.Callers) != fmt.Sprint(want) {
		t.Fatalf("account callers: %+v", acct.Callers)
	}
	ou, _ := ai.Scope(Target{Kind: "ou", ID: "ou-ab12-cd34ef56"})
	c, ok := ou.Caller("role/app-chatbot")
	if !ok || c.HourlyUSD != 2 || c.DailyUSD != 0 {
		t.Fatalf("ou caller: %+v %v", c, ok)
	}
	if _, ok := ou.Caller("user/x"); ok {
		t.Fatal("unnamed caller found")
	}
}

func TestCallerValidation(t *testing.T) {
	base := `{"payer_account_id":"123456789012","scopes":[],"ai":{"scopes":[{"account_id":"111122223333","daily_usd":50,"callers":[`
	cases := []struct{ callers, field, msg string }{
		{`{"role":"a","user":"b","daily_usd":1}`, "ai.scopes[0].callers[0]", "not both"},
		{`{"daily_usd":1}`, "ai.scopes[0].callers[0]", "role or user is required"},
		{`{"role":"arn:aws:iam::111122223333:role/app-chatbot","daily_usd":1}`, "ai.scopes[0].callers[0].role", "name, not its ARN"},
		{`{"user":"bad name","daily_usd":1}`, "ai.scopes[0].callers[0].user", "IAM user name"},
		{`{"role":"a","daily_usd":-1}`, "ai.scopes[0].callers[0].daily_usd", "must not be negative"},
		{`{"role":"a"}`, "ai.scopes[0].callers[0]", "at least one of"},
		{`{"role":"a","cap":1}`, "ai.scopes[0].callers[0].cap", "unknown field"},
		{`{"role":"a","daily_usd":1},{"role":"a","hourly_usd":1}`, "ai.scopes[0].callers[1]", "already listed"},
		{`{"role":"a","daily_usd":80}`, "ai.scopes[0].callers[0].daily_usd", "above the scope's daily_usd of $50.00"},
	}
	for _, c := range cases {
		probs := problems(t, base+c.callers+`]}]}}`, Options{})
		if !hasProblem(probs, c.field, c.msg) {
			t.Errorf("%s: want %q at %q, got %v", c.callers, c.msg, c.field, probs)
		}
	}
	// A cap above the defaults' is refused too; with no scope cap any fits.
	if probs := problems(t, `{"payer_account_id":"123456789012","scopes":[],"ai":{"defaults":{"hourly_usd":5},"scopes":[{"account_id":"111122223333","callers":[{"role":"a","hourly_usd":6,"monthly_usd":900}]}]}}`, Options{}); !hasProblem(probs, "ai.scopes[0].callers[0].hourly_usd", "above") || len(probs) != 1 {
		t.Errorf("defaults: %v", probs)
	}
	mustParse(t, `{"payer_account_id":"123456789012","scopes":[],"ai":{"scopes":[{"account_id":"111122223333","daily_usd":50,"callers":[{"role":"a.b@c_d-e","daily_usd":50},{"user":"a.b@c_d-e","hourly_usd":1}]}]}}`)
}

func TestCallerLiftIDs(t *testing.T) {
	for id, ok := range map[string]bool{
		"ai:111122223333:20261120T0930":                         true,
		"ai:111122223333:20261120T0930:role/app-chatbot":        true,
		"ai:111122223333:20261120T0930:user/BedrockAPIKey_ab12": true,
		"ai:111122223333:20261120T0930:group/x":                 false,
		"ai:111122223333:20261120T0930:role/":                   false,
		"ai:111122223333:20261120T0930:role/a/b":                false,
	} {
		if liftIDRe.MatchString(id) != ok {
			t.Errorf("%s: want %v", id, ok)
		}
	}
}
