package config

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// AI pack settings, as written in a document's "ai" section.

// AICaps are spend caps in USD. Zero means no cap.
type AICaps struct {
	HourlyUSD  float64 `json:"hourly_usd,omitempty"`
	DailyUSD   float64 `json:"daily_usd,omitempty"`
	MonthlyUSD float64 `json:"monthly_usd,omitempty"`
	Mode       string  `json:"mode,omitempty"`
	// Blocked lists the kinds of Bedrock use the guard can't count that are
	// denied (add-ai-blocked D1). Nil inherits the defaults' list; an empty
	// list blocks nothing. A pointer keeps an explicit [] when re-encoded.
	Blocked *[]string `json:"blocked,omitempty"`
}

// Kinds of Bedrock use the guard can't count, which ai.*.blocked can deny
// (add-ai-blocked).
const (
	BlockAgents               = "agents"
	BlockKnowledgeBases       = "knowledge_bases"
	BlockBidirectionalStreams = "bidirectional_streams"
	BlockAsyncInvoke          = "async_invoke"
)

// BlockKinds are the values ai.*.blocked accepts.
var BlockKinds = []string{BlockAgents, BlockKnowledgeBases, BlockBidirectionalStreams, BlockAsyncInvoke}

// AIScope is the AI caps for one account or OU.
type AIScope struct {
	AccountID string `json:"account_id,omitempty"`
	OUID      string `json:"ou_id,omitempty"`
	AICaps
	// Callers caps named roles and IAM users, each per account the scope
	// covers (add-caller-caps D1).
	Callers []AICaller `json:"callers,omitempty"`
}

// AICaller is one caller's caps inside an AI scope: an IAM role or IAM user
// named by its name, not its ARN. Zero means no cap.
type AICaller struct {
	Role       string  `json:"role,omitempty"`
	User       string  `json:"user,omitempty"`
	HourlyUSD  float64 `json:"hourly_usd,omitempty"`
	DailyUSD   float64 `json:"daily_usd,omitempty"`
	MonthlyUSD float64 `json:"monthly_usd,omitempty"`
}

// Key is how the guard names the caller: role/<name> or user/<name>.
func (c AICaller) Key() string {
	if c.User != "" {
		return CallerUser + "/" + c.User
	}
	return CallerRole + "/" + c.Role
}

// Caller kinds, the first part of a caller key.
const (
	CallerRole = "role"
	CallerUser = "user"
)

// ResolvedAICaller is a caller's caps as the guard applies them.
type ResolvedAICaller struct {
	Key        string  `json:"key"`
	HourlyUSD  float64 `json:"hourly_usd,omitempty"`
	DailyUSD   float64 `json:"daily_usd,omitempty"`
	MonthlyUSD float64 `json:"monthly_usd,omitempty"`
}

// Target returns what the AI scope covers.
func (s AIScope) Target() Target {
	if s.OUID != "" {
		return Target{Kind: "ou", ID: s.OUID}
	}
	return Target{Kind: "account", ID: s.AccountID}
}

// ModelPrice is a model's price in USD per 1,000 tokens.
type ModelPrice struct {
	InputPer1K  float64 `json:"input_per_1k"`
	OutputPer1K float64 `json:"output_per_1k"`
}

// AISection is the "ai" section of a document.
type AISection struct {
	Defaults *AICaps   `json:"defaults,omitempty"`
	Scopes   []AIScope `json:"scopes,omitempty"`
	// Models and Regions are allowlists; nil means any model the price table
	// knows, and any region.
	Models  []string `json:"models,omitempty"`
	Regions []string `json:"regions,omitempty"`
	// APIKeyCallers may use Bedrock API keys; nobody else may.
	APIKeyCallers []string              `json:"api_key_callers,omitempty"`
	Prices        map[string]ModelPrice `json:"prices,omitempty"`
	Lifts         []string              `json:"lifts,omitempty"`
	// UnknownModels is how a call to a model with no price is treated:
	// UnknownCutoff (the default) or UnknownCount (add-unknown-model-policy).
	UnknownModels string `json:"unknown_models,omitempty"`
}

// How a call to a model with no price is treated (add-unknown-model-policy D1).
const (
	UnknownCutoff = "cutoff" // trip the unknown_model rule
	UnknownCount  = "count"  // count it at the highest known price
)

// ResolvedAIScope is an AI scope with defaults applied.
type ResolvedAIScope struct {
	Target     Target  `json:"target"`
	HourlyUSD  float64 `json:"hourly_usd"`
	DailyUSD   float64 `json:"daily_usd"`
	MonthlyUSD float64 `json:"monthly_usd"`
	Mode       string  `json:"mode"`
	// Blocked is the scope's blocked kinds, sorted, after inheriting the
	// defaults; nil or empty blocks nothing (add-ai-blocked D1).
	Blocked []string `json:"blocked,omitempty"`
	// Callers are the scope's caller caps, sorted by key; they take the
	// scope's mode and inherit no caps (add-caller-caps).
	Callers []ResolvedAICaller `json:"callers,omitempty"`
}

// Caller returns the scope's caps for a caller key, if it names it.
func (s ResolvedAIScope) Caller(key string) (ResolvedAICaller, bool) {
	for _, c := range s.Callers {
		if c.Key == key {
			return c, true
		}
	}
	return ResolvedAICaller{}, false
}

// Blocks reports whether the scope denies a kind: only in enforce mode
// (add-ai-blocked D2).
func (s ResolvedAIScope) Blocks(kind string) bool {
	return s.Mode == ModeEnforce && contains(s.Blocked, kind)
}

// ResolvedAI is the AI section as the guard applies it: sorted, defaults
// applied, nil allowlists kept nil (any).
type ResolvedAI struct {
	// Mode is ai.defaults.mode: how tripwires act on accounts no AI scope
	// covers. Dry-run unless set.
	Mode   string            `json:"mode"`
	Scopes []ResolvedAIScope `json:"scopes,omitempty"`
	// Models and Regions are nil for "any" and empty for "none", so they keep
	// no omitempty: a saved empty list must not come back as "any".
	Models        []string              `json:"models"`
	Regions       []string              `json:"regions"`
	APIKeyCallers []string              `json:"api_key_callers,omitempty"`
	Prices        map[string]ModelPrice `json:"prices,omitempty"`
	Lifts         []string              `json:"lifts,omitempty"`
	// UnknownModels is UnknownCutoff or UnknownCount. State saved before
	// add-unknown-model-policy has it empty; read it with CountsUnknown.
	UnknownModels string `json:"unknown_models,omitempty"`
}

// CountsUnknown reports whether calls to models with no price are counted at
// the highest known price instead of tripping (add-unknown-model-policy).
func (r *ResolvedAI) CountsUnknown() bool {
	return r != nil && r.UnknownModels == UnknownCount
}

// Scope returns the AI scope for a target, if present.
func (r *ResolvedAI) Scope(t Target) (ResolvedAIScope, bool) {
	if r == nil {
		return ResolvedAIScope{}, false
	}
	for _, s := range r.Scopes {
		if s.Target == t {
			return s, true
		}
	}
	return ResolvedAIScope{}, false
}

func sortedCopy(in []string) []string {
	if in == nil {
		return nil
	}
	out := append([]string{}, in...)
	sort.Strings(out)
	return out
}

func (a *AISection) resolve() *ResolvedAI {
	if a == nil {
		return nil
	}
	r := &ResolvedAI{
		Models:        sortedCopy(a.Models),
		Regions:       sortedCopy(a.Regions),
		APIKeyCallers: sortedCopy(a.APIKeyCallers),
		Lifts:         sortedCopy(a.Lifts),
		UnknownModels: a.UnknownModels,
	}
	if r.UnknownModels == "" {
		r.UnknownModels = UnknownCutoff
	}
	if len(a.Prices) > 0 {
		r.Prices = map[string]ModelPrice{}
		for k, v := range a.Prices {
			r.Prices[k] = v
		}
	}
	var def AICaps
	if a.Defaults != nil {
		def = *a.Defaults
	}
	r.Mode = def.Mode
	if r.Mode == "" {
		r.Mode = ModeDryRun
	}
	for _, s := range a.Scopes {
		pick := func(v, d float64) float64 {
			if v != 0 {
				return v
			}
			return d
		}
		mode := s.Mode
		if mode == "" {
			mode = def.Mode
		}
		if mode == "" {
			mode = ModeDryRun
		}
		blocked := def.Blocked
		if s.Blocked != nil {
			blocked = s.Blocked
		}
		var bl []string
		if blocked != nil && len(*blocked) > 0 {
			bl = sortedCopy(*blocked)
		}
		r.Scopes = append(r.Scopes, ResolvedAIScope{
			Target:     s.Target(),
			HourlyUSD:  pick(s.HourlyUSD, def.HourlyUSD),
			DailyUSD:   pick(s.DailyUSD, def.DailyUSD),
			MonthlyUSD: pick(s.MonthlyUSD, def.MonthlyUSD),
			Mode:       mode,
			Blocked:    bl,
			Callers:    resolveCallers(s.Callers),
		})
	}
	sort.Slice(r.Scopes, func(i, j int) bool { return r.Scopes[i].Target.String() < r.Scopes[j].Target.String() })
	return r
}

func resolveCallers(in []AICaller) []ResolvedAICaller {
	if len(in) == 0 {
		return nil
	}
	out := make([]ResolvedAICaller, 0, len(in))
	for _, c := range in {
		out = append(out, ResolvedAICaller{Key: c.Key(), HourlyUSD: c.HourlyUSD, DailyUSD: c.DailyUSD, MonthlyUSD: c.MonthlyUSD})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// LiftIDPattern is the shape of a cutoff id: ai:<account>:<UTC minute>, and
// for a caller cutoff :role/<name> or :user/<name> after it (add-caller-caps D4).
const LiftIDPattern = `^ai:[0-9]{12}:[0-9]{8}T[0-9]{4}(:(role|user)/[A-Za-z0-9+=,.@_-]{1,64})?$`

// IAMNamePattern is the shape of an IAM role or user name.
const IAMNamePattern = `^[A-Za-z0-9+=,.@_-]{1,64}$`

var (
	liftIDRe   = regexp.MustCompile(LiftIDPattern)
	regionRe   = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-[0-9]$`)
	iamCallRe  = regexp.MustCompile(`^arn:aws[a-z-]*:(iam|sts)::[0-9]{12}:[A-Za-z0-9+=,.@_/-]+$`)
	iamNameRe  = regexp.MustCompile(IAMNamePattern)
	aiFields   = []string{"defaults", "scopes", "models", "regions", "api_key_callers", "prices", "lifts", "unknown_models"}
	capFields  = []string{"hourly_usd", "daily_usd", "monthly_usd", "mode", "blocked"}
	aiScopeFld = append([]string{"account_id", "ou_id", "callers"}, capFields...)
	callerFlds = []string{"role", "user", "hourly_usd", "daily_usd", "monthly_usd"}
)

// ai checks the "ai" section's shape.
func (c *checker) ai(v json.RawMessage) {
	obj := c.object("ai", v)
	if obj == nil {
		return
	}
	c.unknown("ai", obj, aiFields)
	if d, ok := obj["defaults"]; ok {
		if o := c.object("ai.defaults", d); o != nil {
			c.unknown("ai.defaults", o, capFields)
			c.caps("ai.defaults", o)
		}
	}
	if sv, ok := obj["scopes"]; ok {
		var list []json.RawMessage
		if err := json.Unmarshal(sv, &list); err != nil || isNull(sv) {
			c.add("ai.scopes", "must be an array")
		} else {
			for i, s := range list {
				f := fmt.Sprintf("ai.scopes[%d]", i)
				o := c.object(f, s)
				if o == nil {
					continue
				}
				c.unknown(f, o, aiScopeFld)
				acct, hasAcct := o["account_id"]
				ou, hasOU := o["ou_id"]
				switch {
				case hasAcct && hasOU:
					c.add(f, "set account_id or ou_id, not both")
				case !hasAcct && !hasOU:
					c.add(f, "account_id or ou_id is required")
				case hasAcct:
					c.pattern(join(f, "account_id"), acct, accountIDRe, "a 12-digit account id")
				default:
					c.pattern(join(f, "ou_id"), ou, ouIDRe, "an OU id like ou-ab12-cd34ef56")
				}
				c.caps(f, o)
				if cv, ok := o["callers"]; ok {
					c.callers(join(f, "callers"), cv)
				}
			}
		}
	}
	c.strings("ai.models", obj, nil, "")
	c.strings("ai.regions", obj, regionRe, "an AWS region like us-east-1")
	c.strings("ai.api_key_callers", obj, iamCallRe, "an IAM user or role ARN")
	c.strings("ai.lifts", obj, liftIDRe, "a cutoff id like ai:111122223333:20261111T0930 or ai:111122223333:20261111T0930:role/app-chatbot")
	if pv, ok := obj["prices"]; ok {
		if o := c.object("ai.prices", pv); o != nil {
			names := make([]string, 0, len(o))
			for k := range o {
				names = append(names, k)
			}
			sort.Strings(names)
			for _, k := range names {
				f := "ai.prices." + k
				po := c.object(f, o[k])
				if po == nil {
					continue
				}
				c.unknown(f, po, []string{"input_per_1k", "output_per_1k"})
				for _, n := range []string{"input_per_1k", "output_per_1k"} {
					raw, ok := po[n]
					if !ok {
						c.add(join(f, n), "is required")
						continue
					}
					c.nonNegative(join(f, n), raw)
				}
			}
		}
	}
}

// callers checks an AI scope's caller entries (add-caller-caps D8).
func (c *checker) callers(field string, raw json.RawMessage) {
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil || isNull(raw) {
		c.add(field, "must be an array")
		return
	}
	for i, v := range list {
		f := fmt.Sprintf("%s[%d]", field, i)
		o := c.object(f, v)
		if o == nil {
			continue
		}
		c.unknown(f, o, callerFlds)
		role, hasRole := o["role"]
		user, hasUser := o["user"]
		switch {
		case hasRole && hasUser:
			c.add(f, "set role or user, not both")
		case !hasRole && !hasUser:
			c.add(f, "role or user is required")
		case hasRole:
			c.iamName(join(f, "role"), role, "role")
		default:
			c.iamName(join(f, "user"), user, "user")
		}
		hasCap := false
		for _, n := range []string{"hourly_usd", "daily_usd", "monthly_usd"} {
			if raw, ok := o[n]; ok {
				c.nonNegative(join(f, n), raw)
				var v float64
				if json.Unmarshal(raw, &v) == nil && v > 0 {
					hasCap = true
				}
			}
		}
		if !hasCap {
			c.add(f, "set at least one of hourly_usd, daily_usd, and monthly_usd")
		}
	}
}

func (c *checker) iamName(field string, raw json.RawMessage, kind string) {
	s, ok := c.str(field, raw)
	if !ok {
		return
	}
	switch {
	case strings.HasPrefix(s, "arn:"):
		c.add(field, fmt.Sprintf("give the %s's name, not its ARN, got %q", kind, s))
	case !iamNameRe.MatchString(s):
		c.add(field, fmt.Sprintf("must be an IAM %s name, got %q", kind, s))
	}
}

func (c *checker) caps(parent string, o map[string]json.RawMessage) {
	for _, n := range []string{"hourly_usd", "daily_usd", "monthly_usd"} {
		if raw, ok := o[n]; ok {
			c.nonNegative(join(parent, n), raw)
		}
	}
	if raw, ok := o["mode"]; ok {
		if s, ok := c.str(join(parent, "mode"), raw); ok && !contains(enums["mode"], s) {
			c.add(join(parent, "mode"), fmt.Sprintf("must be one of %s, got %q", strings.Join(enums["mode"], ", "), s))
		}
	}
	if raw, ok := o["blocked"]; ok {
		f := join(parent, "blocked")
		var list []json.RawMessage
		if err := json.Unmarshal(raw, &list); err != nil || isNull(raw) {
			c.add(f, "must be an array of strings")
			return
		}
		seen := map[string]bool{}
		for i, v := range list {
			fi := fmt.Sprintf("%s[%d]", f, i)
			s, ok := c.str(fi, v)
			if !ok {
				continue
			}
			if !contains(BlockKinds, s) {
				c.add(fi, fmt.Sprintf("must be one of %s, got %q", strings.Join(BlockKinds, ", "), s))
			}
			if seen[s] {
				c.add(fi, "is listed twice")
			}
			seen[s] = true
		}
	}
}

func (c *checker) nonNegative(field string, raw json.RawMessage) {
	var n float64
	if err := json.Unmarshal(raw, &n); err != nil || isNull(raw) {
		c.add(field, "must be a number")
	} else if n < 0 {
		c.add(field, fmt.Sprintf("must not be negative, got %v", n))
	}
}

// strings checks an optional array of strings, each matching re when given.
func (c *checker) strings(field string, obj map[string]json.RawMessage, re *regexp.Regexp, what string) {
	raw, ok := obj[strings.TrimPrefix(field, "ai.")]
	if !ok {
		return
	}
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil || isNull(raw) {
		c.add(field, "must be an array of strings")
		return
	}
	seen := map[string]bool{}
	for i, v := range list {
		f := fmt.Sprintf("%s[%d]", field, i)
		s, ok := c.str(f, v)
		if !ok {
			continue
		}
		if s == "" {
			c.add(f, "must not be empty")
		} else if re != nil && !re.MatchString(s) {
			c.add(f, fmt.Sprintf("must be %s, got %q", what, s))
		}
		if seen[s] {
			c.add(f, "is listed twice")
		}
		seen[s] = true
	}
}

// aiSemantics checks rules that need the parsed section.
func aiSemantics(a *AISection) []Problem {
	if a == nil {
		return nil
	}
	var probs []Problem
	if u := a.UnknownModels; u != "" && u != UnknownCutoff && u != UnknownCount {
		probs = append(probs, Problem{Field: "ai.unknown_models", Message: fmt.Sprintf("%q is not one of the two values: \"cutoff\" (the default) or \"count\"", u)})
	}
	seen := map[Target]int{}
	for i, s := range a.Scopes {
		t := s.Target()
		if prev, ok := seen[t]; ok {
			probs = append(probs, Problem{Field: fmt.Sprintf("ai.scopes[%d]", i), Message: fmt.Sprintf("%s %s is already an AI scope at ai.scopes[%d]", t.Kind, t.ID, prev)})
			continue
		}
		seen[t] = i
		if t.Kind == "ou" && strings.HasPrefix(t.ID, "r-") {
			probs = append(probs, Problem{Field: fmt.Sprintf("ai.scopes[%d].ou_id", i), Message: "the organization root cannot be an AI scope; name OUs or accounts instead"})
		}
		probs = append(probs, callerSemantics(fmt.Sprintf("ai.scopes[%d]", i), s, a.Defaults)...)
	}
	return probs
}

// callerSemantics refuses a caller named twice in a scope, and a caller cap
// above the scope's cap for the same window (add-caller-caps D8).
func callerSemantics(field string, s AIScope, defaults *AICaps) []Problem {
	var probs []Problem
	var def AICaps
	if defaults != nil {
		def = *defaults
	}
	pick := func(v, d float64) float64 {
		if v != 0 {
			return v
		}
		return d
	}
	scope := map[string]float64{"hourly_usd": pick(s.HourlyUSD, def.HourlyUSD), "daily_usd": pick(s.DailyUSD, def.DailyUSD), "monthly_usd": pick(s.MonthlyUSD, def.MonthlyUSD)}
	seen := map[string]int{}
	for i, c := range s.Callers {
		f := fmt.Sprintf("%s.callers[%d]", field, i)
		if c.Role == "" && c.User == "" {
			continue // already reported
		}
		k := c.Key()
		if prev, ok := seen[k]; ok {
			probs = append(probs, Problem{Field: f, Message: fmt.Sprintf("%s is already listed at %s.callers[%d]", k, field, prev)})
			continue
		}
		seen[k] = i
		for _, w := range []struct {
			name string
			v    float64
		}{{"hourly_usd", c.HourlyUSD}, {"daily_usd", c.DailyUSD}, {"monthly_usd", c.MonthlyUSD}} {
			if sc := scope[w.name]; sc > 0 && w.v > sc {
				probs = append(probs, Problem{Field: join(f, w.name), Message: fmt.Sprintf("$%s is above the scope's %s of $%s", money(w.v), w.name, money(sc))})
			}
		}
	}
	return probs
}
