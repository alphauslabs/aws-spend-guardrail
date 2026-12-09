package activity

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

// metaAppProfiles names the remembered Bedrock application inference profile
// mappings ("account|region|profile_id" -> underlying model ARN).
const metaAppProfiles = "app_profiles"

// maxAppProfiles caps the remembered profiles so the state item stays well
// under DynamoDB's 400 KB limit; the least recently seen go first.
const maxAppProfiles = 5000

// appProfileTouchInterval is how old a profile's last-seen timestamp must be
// before another call refreshes it in the store, avoiding a write on every
// one-minute tick for steady traffic.
const appProfileTouchInterval = 24 * time.Hour

const appProfileMarker = ":application-inference-profile/"

// AppProfileID extracts the profile id from a Bedrock application inference
// profile ARN.
func AppProfileID(s string) (string, bool) {
	if !strings.HasPrefix(s, "arn:") {
		return "", false
	}
	i := strings.Index(s, appProfileMarker)
	if i < 0 {
		return "", false
	}
	id := s[i+len(appProfileMarker):]
	if id == "" || strings.Contains(id, "/") {
		return "", false
	}
	return id, true
}

// IsAppProfileID reports whether s has the shape of a bare Bedrock application
// inference profile id (lowercase alphanumeric, e.g. "a1b2c3d4e5f6"):
// foundation models and system inference profiles always carry a provider
// prefix separated by a dot.
func IsAppProfileID(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

type appProfile struct {
	Model string `json:"m"` // resolved foundation-model or system inference-profile ARN
	At    int64  `json:"a"` // Unix seconds last seen
}

type appProfiles struct {
	store    Store
	profiles map[string]appProfile
	changed  bool
}

// resolveProfiles learns Bedrock application inference profile mappings from
// CloudTrail records (CreateInferenceProfile and runtime calls whose
// resources[] names the underlying foundation model) and populates
// ResourceModelARN on records that only carry the profile ARN or bare profile
// id (such as AWS/Bedrock CloudWatch metrics).
func (e *Engine) resolveProfiles(ctx context.Context, now time.Time, records []Record) (*appProfiles, error) {
	ap := &appProfiles{store: e.Store, profiles: map[string]appProfile{}}
	if _, err := e.Store.GetMeta(ctx, metaAppProfiles, &ap.profiles); err != nil {
		// Without stored state, still learn and resolve within this tick.
		ap.profiles = map[string]appProfile{}
		for _, r := range records {
			ap.learn(r, now)
		}
		ap.resolve(records)
		return ap, fmt.Errorf("read %s: %w", metaAppProfiles, err)
	}
	if ap.profiles == nil {
		ap.profiles = map[string]appProfile{}
	}
	for _, r := range records {
		ap.learn(r, now)
	}
	ap.resolve(records)
	ap.trim()
	return ap, nil
}

func (ap *appProfiles) learn(r Record, now time.Time) {
	if r.ErrorCode != "" || r.EventCategory == CategoryMetric || r.EventSource != "bedrock.amazonaws.com" {
		return
	}
	if r.ResourceModelARN == "" || r.Account == "" || r.Region == "" {
		return
	}
	id, ok := AppProfileID(r.ModelID)
	if !ok && r.EventName != "CreateInferenceProfile" && len(r.ModelID) == 12 && IsAppProfileID(r.ModelID) {
		id, ok = r.ModelID, true
	}
	if !ok {
		return
	}
	k := r.Account + "|" + r.Region + "|" + id
	if cur, exists := ap.profiles[k]; exists && cur.Model == r.ResourceModelARN && now.Unix()-cur.At < int64(appProfileTouchInterval/time.Second) {
		return
	}
	ap.profiles[k] = appProfile{Model: r.ResourceModelARN, At: now.Unix()}
	ap.changed = true
}

func (ap *appProfiles) resolve(records []Record) {
	for i := range records {
		r := &records[i]
		if r.ResourceModelARN != "" || r.Account == "" || r.Region == "" || r.ModelID == "" {
			continue
		}
		var id string
		if pid, ok := AppProfileID(r.ModelID); ok {
			id = pid
		} else if r.EventCategory == CategoryMetric {
			id = r.ModelID
		} else if len(r.ModelID) == 12 && IsAppProfileID(r.ModelID) {
			id = r.ModelID
		} else {
			continue
		}
		if p, ok := ap.profiles[r.Account+"|"+r.Region+"|"+id]; ok {
			r.ResourceModelARN = p.Model
		}
	}
}

// modelFor looks up a remembered underlying model ARN for an account and
// profile id (or profile ARN), across any region.
func (ap *appProfiles) modelFor(account, model string) (string, bool) {
	if ap == nil || account == "" || model == "" {
		return "", false
	}
	id := model
	if pid, ok := AppProfileID(model); ok {
		id = pid
	}
	prefix := account + "|"
	suffix := "|" + id
	for k, p := range ap.profiles {
		if strings.HasPrefix(k, prefix) && strings.HasSuffix(k, suffix) {
			return p.Model, true
		}
	}
	return "", false
}

func (ap *appProfiles) trim() {
	if len(ap.profiles) <= maxAppProfiles {
		return
	}
	keys := make([]string, 0, len(ap.profiles))
	for k := range ap.profiles {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return ap.profiles[keys[i]].At < ap.profiles[keys[j]].At })
	for _, k := range keys[:len(keys)-maxAppProfiles] {
		delete(ap.profiles, k)
	}
	ap.changed = true
}

func (ap *appProfiles) save(ctx context.Context) error {
	if ap == nil || !ap.changed {
		return nil
	}
	return ap.store.PutMeta(ctx, metaAppProfiles, ap.profiles)
}

// AppProfiles returns the remembered application inference profile mappings as
// "account|region|profile_id" -> underlying model ARN.
func AppProfiles(ctx context.Context, store Store) (map[string]string, error) {
	raw := map[string]appProfile{}
	if _, err := store.GetMeta(ctx, metaAppProfiles, &raw); err != nil {
		return nil, fmt.Errorf("read %s: %w", metaAppProfiles, err)
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		out[k] = v.Model
	}
	return out, nil
}
