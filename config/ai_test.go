package config

import (
	"encoding/json"
	"math"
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
			Caps  struct{ Properties map[string]json.RawMessage } `json:"ai_caps"`
			Scope struct{ Properties map[string]json.RawMessage } `json:"ai_scope"`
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
		{`{"prices":{"m":{"input_per_1k":0.1,"output_per_1k":0.1,"cache_read_per_1k":-1}}}`, "ai.prices.m.cache_read_per_1k", "must not be negative"},
		{`{"prices":{"m":{"input_per_1k":0.1,"output_per_1k":0.1,"cache_hit_per_1k":1}}}`, "ai.prices.m.cache_hit_per_1k", "unknown field"},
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

// ai.unmeasured_calls (add-tier-pricing D9): resolved to cutoff when unset,
// and any other value refused.
func TestUnmeasuredCallsSetting(t *testing.T) {
	parse := func(ai string) (*Resolved, error) {
		d, err := Parse([]byte(`{"payer_account_id":"123456789012","scopes":[],"ai":`+ai+`}`), Options{})
		if err != nil {
			return nil, err
		}
		return d.Resolve(), nil
	}
	for ai, want := range map[string]string{`{}`: UnmeasuredCutoff, `{"unmeasured_calls":"cutoff"}`: UnmeasuredCutoff, `{"unmeasured_calls":"allow"}`: UnmeasuredAllow} {
		r, err := parse(ai)
		if err != nil || r.AI.UnmeasuredCalls != want || r.AI.AllowsUnmeasured() != (want == UnmeasuredAllow) {
			t.Fatalf("%s: %+v %v", ai, r, err)
		}
	}
	_, err := parse(`{"unmeasured_calls":"count"}`)
	if err == nil || !strings.Contains(err.Error(), "ai.unmeasured_calls") || !strings.Contains(err.Error(), `"cutoff" (the default) or "allow"`) {
		t.Fatalf("bad value: %v", err)
	}
}

func TestCacheRateFallback(t *testing.T) {
	var p ModelPrice
	if err := json.Unmarshal([]byte(`{"input_per_1k":0.003,"output_per_1k":0.015}`), &p); err != nil {
		t.Fatal(err)
	}
	if p.CacheRead() != 0.003 || math.Abs(p.CacheWrite()-0.00375) > 1e-12 {
		t.Fatalf("fallback: read %v write %v, want 0.003 and 0.00375", p.CacheRead(), p.CacheWrite())
	}
	out, _ := json.Marshal(p)
	if string(out) != `{"input_per_1k":0.003,"output_per_1k":0.015}` {
		t.Fatalf("a price without cache rates re-encodes as %s", out)
	}
	p.CacheReadPer1K, p.CacheWritePer1K = 0.0005, 0.00625
	if p.CacheRead() != 0.0005 || p.CacheWrite() != 0.00625 {
		t.Fatalf("listed: read %v write %v", p.CacheRead(), p.CacheWrite())
	}
	m := ModelPrice{InputPer1K: 0.004, CacheWritePer1K: 0.001}.Max(p)
	if m != (ModelPrice{InputPer1K: 0.004, OutputPer1K: 0.015, CacheReadPer1K: 0.0005, CacheWritePer1K: 0.00625}) {
		t.Fatalf("Max = %+v", m)
	}
}
