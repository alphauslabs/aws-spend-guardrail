package config

import (
	"encoding/json"
	"testing"
)

func aiDoc(t *testing.T, ai string) *Resolved {
	t.Helper()
	return mustParse(t, `{"payer_account_id":"123456789012","scopes":[],"ai":`+ai+`}`).Resolve()
}

func only1(t *testing.T, ch []Change) Change {
	t.Helper()
	if len(ch) != 1 {
		t.Fatalf("want one change, got %v", ch)
	}
	return ch[0]
}

func TestAIChangeClassification(t *testing.T) {
	const acct = `{"account_id":"111122223333"`
	cases := []struct {
		name, from, to string
		dir            Direction
	}{
		{"lower cap", `{"scopes":[` + acct + `,"monthly_usd":500}]}`, `{"scopes":[` + acct + `,"monthly_usd":400}]}`, Tightening},
		{"new cap", `{"scopes":[` + acct + `}]}`, `{"scopes":[` + acct + `,"hourly_usd":5}]}`, Tightening},
		{"higher cap", `{"scopes":[` + acct + `,"monthly_usd":500}]}`, `{"scopes":[` + acct + `,"monthly_usd":600}]}`, Loosening},
		{"removed cap", `{"scopes":[` + acct + `,"daily_usd":50}]}`, `{"scopes":[` + acct + `}]}`, Loosening},
		{"to enforce", `{"scopes":[` + acct + `}]}`, `{"scopes":[` + acct + `,"mode":"enforce"}]}`, Tightening},
		{"to dry-run", `{"scopes":[` + acct + `,"mode":"enforce"}]}`, `{"scopes":[` + acct + `}]}`, Loosening},
		{"scope added", `{}`, `{"scopes":[` + acct + `}]}`, Tightening},
		{"scope removed", `{"scopes":[` + acct + `}]}`, `{}`, Loosening},
		{"allowlist set", `{}`, `{"models":["m1"]}`, Tightening},
		{"allowlist dropped", `{"models":["m1"]}`, `{}`, Loosening},
		{"model added", `{"models":["m1"]}`, `{"models":["m1","m2"]}`, Loosening},
		{"model removed", `{"models":["m1","m2"]}`, `{"models":["m1"]}`, Tightening},
		{"region added", `{"regions":["us-east-1"]}`, `{"regions":["us-east-1","eu-west-1"]}`, Loosening},
		{"api key caller added", `{}`, `{"api_key_callers":["arn:aws:iam::111122223333:user/ci"]}`, Loosening},
		{"api key caller removed", `{"api_key_callers":["arn:aws:iam::111122223333:user/ci"]}`, `{}`, Tightening},
		{"higher price", `{"prices":{"m1":{"input_per_1k":1,"output_per_1k":1}}}`, `{"prices":{"m1":{"input_per_1k":2,"output_per_1k":1}}}`, Tightening},
		{"lower price", `{"prices":{"m1":{"input_per_1k":1,"output_per_1k":1}}}`, `{"prices":{"m1":{"input_per_1k":1,"output_per_1k":0.5}}}`, Loosening},
		{"new price override", `{}`, `{"prices":{"m1":{"input_per_1k":9,"output_per_1k":9}}}`, Loosening},
		{"removed price override", `{"prices":{"m1":{"input_per_1k":9,"output_per_1k":9}}}`, `{}`, Loosening},
		{"default mode to enforce", `{}`, `{"defaults":{"mode":"enforce"}}`, Tightening},
		{"default mode to dry-run", `{"defaults":{"mode":"enforce"}}`, `{}`, Loosening},
		{"lift added", `{}`, `{"lifts":["ai:111122223333:20261111T0930"]}`, Loosening},
		{"lift removed", `{"lifts":["ai:111122223333:20261111T0930"]}`, `{}`, Notice},
		{"caller added", `{"scopes":[` + acct + `}]}`, `{"scopes":[` + acct + `,"callers":[{"role":"a","daily_usd":5}]}]}`, Tightening},
		{"caller removed", `{"scopes":[` + acct + `,"callers":[{"role":"a","daily_usd":5}]}]}`, `{"scopes":[` + acct + `}]}`, Loosening},
		{"caller cap lowered", `{"scopes":[` + acct + `,"callers":[{"role":"a","daily_usd":5}]}]}`, `{"scopes":[` + acct + `,"callers":[{"role":"a","daily_usd":4}]}]}`, Tightening},
		{"caller cap added", `{"scopes":[` + acct + `,"callers":[{"role":"a","daily_usd":5}]}]}`, `{"scopes":[` + acct + `,"callers":[{"role":"a","daily_usd":5,"hourly_usd":1}]}]}`, Tightening},
		{"caller cap raised", `{"scopes":[` + acct + `,"callers":[{"role":"a","daily_usd":5}]}]}`, `{"scopes":[` + acct + `,"callers":[{"role":"a","daily_usd":6}]}]}`, Loosening},
		{"caller cap removed", `{"scopes":[` + acct + `,"callers":[{"user":"a","daily_usd":5,"hourly_usd":1}]}]}`, `{"scopes":[` + acct + `,"callers":[{"user":"a","daily_usd":5}]}]}`, Loosening},
		{"caller lift added", `{}`, `{"lifts":["ai:111122223333:20261111T0930:role/a"]}`, Loosening},
	}
	for _, c := range cases {
		ch := only1(t, Diff(aiDoc(t, c.from), aiDoc(t, c.to)))
		if ch.Direction != c.dir {
			t.Errorf("%s: got %s (%s), want %s", c.name, ch.Direction, ch, c.dir)
		}
	}
}

func TestStricterAIWaitsForLoosening(t *testing.T) {
	a := aiDoc(t, `{"scopes":[{"account_id":"111122223333","monthly_usd":500,"hourly_usd":10}],"models":["m1"],"api_key_callers":["arn:aws:iam::111122223333:user/ci"]}`)
	d := aiDoc(t, `{"scopes":[{"account_id":"111122223333","monthly_usd":400,"hourly_usd":20,"mode":"enforce"}],"models":["m1","m2"],"lifts":["ai:111122223333:20261111T0930"]}`)
	got := Stricter(a, d).AI
	s, _ := got.Scope(Target{Kind: "account", ID: "111122223333"})
	if s.MonthlyUSD != 400 || s.HourlyUSD != 10 || s.Mode != ModeEnforce {
		t.Fatalf("scope: %+v", s)
	}
	if len(got.Models) != 1 || got.Models[0] != "m1" || got.APIKeyCallers != nil || got.Lifts != nil {
		t.Fatalf("loosening applied early: %+v", got)
	}
	if !HasLoosening(Diff(a, d)) || Equal(a, d) {
		t.Fatal("mixed version must be a loosening and not equal")
	}
}

func TestEmptyAllowlistSurvivesASave(t *testing.T) {
	r := aiDoc(t, `{"models":[]}`)
	raw, _ := json.Marshal(r)
	var back Resolved
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.AI.Models == nil {
		t.Fatal(`an empty allowlist ("no model") came back as nil ("any model")`)
	}
	if aiDoc(t, `{}`).AI.Models != nil {
		t.Fatal("an absent allowlist must resolve to nil")
	}
}

// Counting unpriced models loosens; going back to cutoff tightens. State saved
// before the setting existed (empty) reads as cutoff (add-unknown-model-policy D6).
func TestUnknownModelsClassified(t *testing.T) {
	cutoff := &ResolvedAI{Mode: ModeDryRun, UnknownModels: UnknownCutoff}
	count := &ResolvedAI{Mode: ModeDryRun, UnknownModels: UnknownCount}
	legacy := &ResolvedAI{Mode: ModeDryRun}
	ch := aiChanges(cutoff, count)
	if len(ch) != 1 || ch[0].Field != FieldAIUnknown || ch[0].Direction != Loosening ||
		ch[0].Sentence() != "Count calls to models with no price at the highest known price instead of cutting off the account." {
		t.Fatalf("to count: %+v", ch)
	}
	ch = aiChanges(count, cutoff)
	if len(ch) != 1 || ch[0].Direction != Tightening || ch[0].Sentence() != "Cut off an account that calls a model with no price, instead of counting the call." {
		t.Fatalf("to cutoff: %+v", ch)
	}
	if ch := aiChanges(legacy, cutoff); len(ch) != 0 || !equalAI(legacy, cutoff) {
		t.Fatalf("legacy state must equal cutoff: %+v", ch)
	}
	if s := stricterAI(cutoff, count); s.UnknownModels != UnknownCutoff {
		t.Fatalf("count waits for approval: %+v", s)
	}
	if s := stricterAI(count, count); s.UnknownModels != UnknownCount {
		t.Fatalf("count kept: %+v", s)
	}
}

// Caller loosening waits for approval in the stricter config (add-caller-caps D7).
func TestStricterKeepsCallerCaps(t *testing.T) {
	a := aiDoc(t, `{"scopes":[{"account_id":"111122223333","callers":[{"role":"a","daily_usd":5,"hourly_usd":1},{"role":"gone","daily_usd":3}]}]}`)
	d := aiDoc(t, `{"scopes":[{"account_id":"111122223333","callers":[{"role":"a","daily_usd":9},{"role":"new","monthly_usd":7}]}]}`)
	s, _ := Stricter(a, d).AI.Scope(Target{Kind: "account", ID: "111122223333"})
	want := []ResolvedAICaller{{Key: "role/a", HourlyUSD: 1, DailyUSD: 5}, {Key: "role/gone", DailyUSD: 3}, {Key: "role/new", MonthlyUSD: 7}}
	if len(s.Callers) != len(want) {
		t.Fatalf("callers: %+v", s.Callers)
	}
	for i := range want {
		if s.Callers[i] != want[i] {
			t.Errorf("caller %d: got %+v, want %+v", i, s.Callers[i], want[i])
		}
	}
	ch := Diff(a, d)
	if !HasLoosening(ch) {
		t.Fatal("raising and removing caller caps must be a loosening")
	}
	for _, c := range ch {
		if c.Caller == "" {
			t.Errorf("caller change without a caller: %s", c)
		}
	}
}
