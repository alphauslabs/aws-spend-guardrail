// Package guard is the logic of the guard function: pull config from Jennah,
// apply it so that tightening is immediate and loosening waits for approval,
// keep AWS Budgets matching the applied config, and record what happens.
//
// Everything AWS- or Jennah-specific sits behind the interfaces in this file,
// so the logic is tested without either.
package guard

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/alphauslabs/aws-spend-guardrail/config"
	"github.com/alphauslabs/aws-spend-guardrail/internal/jennah"
	"github.com/alphauslabs/aws-spend-guardrail/schema"
)

// ConfigSource reads config versions and manages loosening approvals. It is
// the guard's reader credential.
type ConfigSource interface {
	LatestVersion(ctx context.Context, datasetID string) (*jennah.Version, error)
	GetVersion(ctx context.Context, datasetID string, number int64) (*jennah.Version, error)
	RaiseApproval(ctx context.Context, r jennah.ApprovalRequest) (*jennah.Approval, error)
	GetApproval(ctx context.Context, id string) (*jennah.Approval, error)
	CancelApproval(ctx context.Context, id string) error
}

// InboxReader reads the guard's own inbox with the reader credential. A
// reinstalled guard uses it to find the version that was in force
// (fix-reinstall-loosening).
type InboxReader interface {
	LatestEvent(ctx context.Context, datasetID, kind string) (*jennah.Event, error)
}

// EventSink accepts events for delivery to Jennah. The production sink is the
// SQS outbox; delivery happens later and is retried there.
type EventSink interface {
	Emit(ctx context.Context, e jennah.Event) error
}

// Alerter publishes to the stack's local alert topic. It never depends on
// Jennah.
type Alerter interface {
	Alert(ctx context.Context, subject, message string) error
}

// State is the guard's durable config state.
type State struct {
	// AppliedVersion is the last version applied in full. 0 means none.
	AppliedVersion int64 `json:"applied_version"`
	// AppliedAt is when AppliedVersion was applied. Zero in state written
	// before fix-stale-raise-lift, which reads as before any period start.
	AppliedAt time.Time `json:"applied_at,omitempty"`
	// Effective is the config in force: the applied version, plus the
	// tightening parts of a pending loosening version.
	Effective *config.Resolved `json:"effective,omitempty"`
	// EffectiveVersion is the newest version whose tightening parts are in
	// Effective.
	EffectiveVersion int64 `json:"effective_version"`
	// RejectedVersion is the newest version found invalid, so it is reported
	// once.
	RejectedVersion int64 `json:"rejected_version,omitempty"`
	// Pending is the loosening version awaiting approval, if any.
	Pending *Pending `json:"pending,omitempty"`
	// FailingSince is when config refresh from Jennah started failing; zero
	// while it works. LastFailureAlert is what the next reminder counts from:
	// the last reminder, or FailingSince after the first alert; zero until
	// the failure has lasted RefreshAlertHold and been alerted. Together they
	// keep an outage to one alert, a reminder every few hours, and one
	// recovery alert, and a short gap to none.
	FailingSince     time.Time `json:"failing_since,omitempty"`
	LastFailureAlert time.Time `json:"last_failure_alert,omitempty"`
	// OwnSubscriptions are the alert topic subscriptions the guard asked
	// for, by lowercased address. Only these are ever unsubscribed.
	OwnSubscriptions map[string]OwnSubscription `json:"own_subscriptions,omitempty"`
	// KeyWarnings are the expiry warnings sent per guard key, by key name.
	KeyWarnings map[string]KeyWarning `json:"key_warnings,omitempty"`
	// InstallID identifies this install: the Unix seconds of the first run
	// of a guard that started with no stored state. Version events carry it
	// in their IDs, so a reinstall's events aren't dropped as duplicates of
	// the earlier install's. 0 for state from before fix-reinstall-loosening,
	// which keeps the older IDs.
	InstallID int64 `json:"install_id,omitempty"`
	// InstallChecked is set once the first run has found the version in
	// force before this install and written the guard_installed event.
	InstallChecked bool `json:"install_checked,omitempty"`
}

// Pending is a loosening version and its approval.
type Pending struct {
	Version    int64                 `json:"version"`
	ApprovalID string                `json:"approval_id"`
	FirstSeen  time.Time             `json:"first_seen"`
	Desired    *config.Resolved      `json:"desired"`
	Closed     jennah.ApprovalStatus `json:"closed,omitempty"` // set once rejected, expired or cancelled
	// Note is the version's note, shown to approvers as the reason given.
	Note string `json:"note,omitempty"`
}

// Frozen records that a scope was frozen by the guard's budget action.
type Frozen struct {
	Target      config.Target `json:"target"`
	Since       time.Time     `json:"since"`
	PeriodStart time.Time     `json:"period_start"`
	PolicyID    string        `json:"policy_id"`
	// ThresholdUSD is the threshold in force when the freeze fired. Only a
	// higher threshold can lift the freeze as a raise; a new period resets
	// actual spend, which must not count as a raise.
	ThresholdUSD float64 `json:"threshold_usd"`
	// How is how the freeze was attached, as its freeze event says. Empty for
	// a record written before add-heartbeat-state.
	How string `json:"how,omitempty"`
}

// StateStore persists State and frozen records in the payer account.
type StateStore interface {
	Load(ctx context.Context) (*State, error)
	Save(ctx context.Context, s *State) error
	MarkFrozen(ctx context.Context, f Frozen) error
	// SettleFrozen sets a recorded freeze's threshold to one a raise was
	// checked against and found not enough (fix-stale-raise-lift D1). It does
	// nothing when the target has no freeze record.
	SettleFrozen(ctx context.Context, t config.Target, thresholdUSD float64) error
	ClearFrozen(ctx context.Context, t config.Target) error
	ListFrozen(ctx context.Context) ([]Frozen, error)
	// Reported returns the accounts already reported for a kind
	// (unprotected_account, stale_scope), with when each was first reported.
	Reported(ctx context.Context, kind string) (map[string]time.Time, error)
	MarkReported(ctx context.Context, kind, account string, at time.Time) error
	ClearReported(ctx context.Context, kind, account string) error
	// HeartbeatDigest and SetHeartbeatDigest keep the digest of the state the
	// last heartbeat carried (add-heartbeat-state). It is its own item, not part
	// of State, because runs that never save State (Trail, OnThreshold) write
	// it, and saving State there could overwrite a concurrent Pull's.
	HeartbeatDigest(ctx context.Context) (string, error)
	SetHeartbeatDigest(ctx context.Context, digest string) error
	// Meta and SetMeta keep a small named item of a task's own, such as the
	// scheduled price publish's alert state (add-scheduled-price-publish D5),
	// apart from State for the same reason as the heartbeat digest. Meta
	// reports false when the item doesn't exist.
	Meta(ctx context.Context, name string, v any) (bool, error)
	SetMeta(ctx context.Context, name string, v any) error
}

// BudgetSpec is one budget the guard owns, as it should exist in AWS.
type BudgetSpec struct {
	Name         string
	Target       config.Target
	Accounts     []string // linked accounts the budget's cost filter covers
	LimitUSD     float64
	Period       string // config period
	ThresholdPct int
	PolicyID     string // freeze policy the action attaches; empty for dry-run
	Enforce      bool   // false: dry-run, a plain budget with no action
}

// BudgetStatus is a guard-owned budget as it exists in AWS.
type BudgetStatus struct {
	Spec        BudgetSpec
	ActualUSD   float64
	PeriodStart time.Time
	// ActionExecuted is true when the budget's freeze action has fired. AWS
	// resets an executed action, detaching its policy, when the budget is
	// updated (fix-action-reset-unfreeze).
	ActionExecuted bool
}

// Budgets manages guard-owned budgets, their freeze actions and lifts.
// ErrBudgetActionLimit marks a budget action AWS refused because the payer
// account is at its limit of budget actions (config.MaxEnforcingScopes). The
// scope's budget exists, but it can't freeze until it has an action.
var ErrBudgetActionLimit = errors.New("the payer account is at AWS's limit of budget actions")

type Budgets interface {
	// ListOwned returns every budget the guard owns. Budgets it doesn't own are
	// never returned.
	ListOwned(ctx context.Context) ([]BudgetStatus, error)
	// Put creates or updates a budget, its action and its notification.
	Put(ctx context.Context, b BudgetSpec) error
	// Delete removes an owned budget and its action.
	Delete(ctx context.Context, name string) error
	// Release lifts a freeze for a budget's target and reports how: by
	// reversing the Budgets action, or by detaching the policy directly.
	Release(ctx context.Context, b BudgetSpec) (how string, err error)
	// Freeze attaches a budget's freeze policy to its target directly, for
	// when the Budgets action can't fire because Budgets reports no spend
	// yet. A policy already attached is not an error.
	Freeze(ctx context.Context, b BudgetSpec) error
	// ActionStatus is the budget's freeze action status as AWS reports it
	// (STANDBY, EXECUTION_SUCCESS, RESET_IN_PROGRESS, ...), or "" when the
	// budget has no action.
	ActionStatus(ctx context.Context, name string) (string, error)
}

// SpendSource reads actual cost independently of AWS Budgets, which reports
// zero for a budget from when it's created or updated until AWS recalculates.
// Calls are billed, so the guard reads it only for lift decisions and for
// budgets it just changed.
type SpendSource interface {
	// Actual is the cost of the linked accounts from the start of from's day
	// to the end of to's day, in USD.
	Actual(ctx context.Context, accounts []string, from, to time.Time) (float64, error)
}

// Account is one member account of the organization.
type Account struct {
	ID    string
	Name  string
	State string // ACTIVE, SUSPENDED, PENDING_CLOSURE, ...
}

// Org reads the organization: accounts, OU membership and freeze policy
// attachments.
type Org interface {
	AccountsInOU(ctx context.Context, ouID string) ([]string, error)
	PolicyTargets(ctx context.Context, policyID string) ([]config.Target, error)
	ListAccounts(ctx context.Context) ([]Account, error)
	// ParentOf names where an account sits: "root" or an OU id.
	ParentOf(ctx context.Context, account string) (string, error)
}

// Settings are the guard's stack parameters.
type Settings struct {
	PayerAccountID string
	MSPID          string
	GuardVersion   string
	// CodeSHA256 is the deployed package's hash as AWS Lambda reports it
	// (base64 SHA-256), or "unknown". Set once at cold start.
	CodeSHA256 string
	// TemplateRevision is the stack template's TEMPLATE_REVISION, 0 for a
	// template from before add-guard-upgrades.
	TemplateRevision int
	// StackGuardVersion is the stack's GuardVersion parameter, a label the
	// operator sets; GuardVersion is the version built into the code.
	StackGuardVersion  string
	PolicyA            string
	PolicyB            string
	LooseningApprovers []string
	LooseningRequired  int
	LooseningWindow    time.Duration
	LooseningDelay     time.Duration
	// AlertEmail is the stack's own alert recipient. Config can never
	// unsubscribe it.
	AlertEmail string
	// ExportDailyCosts turns on the daily cost extract to Jennah, from the
	// stack's ExportDailyCosts parameter (add-daily-cost-extract D1).
	ExportDailyCosts bool
}

// Guard ties the pieces together.
type Guard struct {
	S      Settings
	Config ConfigSource
	Events EventSink
	// Inbox reads the payer org's inbox. Nil: a new install can't check
	// which version was in force, and says so.
	Inbox   InboxReader
	Alerts  Alerter
	State   StateStore
	Budgets Budgets
	Org     Org
	// Subs manages the alert topic's email subscriptions. Nil skips
	// recipient sync.
	Subs AlertSubscriptions
	// Keys are the guard's Jennah keys, checked daily for expiry. Empty skips
	// the check.
	Keys []GuardKey
	// Fast is the trail-reading fast path. Nil disables it.
	Fast *FastPath
	// AIStart builds the fast path; StartAI calls it until it succeeds
	// (fix-ai-guard-start D2). Nil: the AI guard is off.
	AIStart func(ctx context.Context) (*FastPath, error)
	// aiStartAlerted is set once this instance alerted a failed start while
	// the guard's state couldn't be read.
	aiStartAlerted bool
	// Blocks is the AI block policy (add-ai-blocked); nil when the AI guard is
	// off or the stack's template has none.
	Blocks BlockPolicy
	// Prices reads the enterprise's shared prices. Nil: release prices only.
	Prices PriceSource
	// Spend reads actual cost from Cost Explorer for lift decisions and the
	// watch on changed budgets. Nil keeps every freeze and skips the watch.
	Spend SpendSource
	// Costs and CostSink read daily cost from Cost Explorer and write it to
	// the inbox for the daily cost extract. Nil turns the extract off.
	Costs    CostSource
	CostSink CostSink
	// PublishPrices publishes the enterprise's shared prices on the
	// publish_prices task (add-scheduled-price-publish). Nil: this stack
	// doesn't publish prices.
	PublishPrices PricePublisher
	// Names returns the organization's account names by id, for naming
	// accounts in loosening approvals (add-account-names-in-alerts D5). Nil,
	// or an empty result, leaves ids bare.
	Names func(ctx context.Context) map[string]string
	Now   func() time.Time
	// Sleep waits between reads while AWS resets a budget action. Nil uses
	// time.Sleep; tests replace it.
	Sleep func(time.Duration)

	// deploymentHeld is set while this instance has seen a deployment
	// mismatch it hasn't alerted yet (hold-deployment-alerts D2).
	deploymentHeld bool
}

func (g *Guard) now() time.Time {
	if g.Now != nil {
		return g.Now().UTC()
	}
	return time.Now().UTC()
}

// emit records an event. An emit failure is alerted, never fatal: the freeze
// path doesn't depend on it.
func (g *Guard) emit(ctx context.Context, kind, id, scope string, version int64, detail any) {
	g.emitAt(ctx, g.now(), kind, id, scope, version, detail)
}

// emitAt is emit for an event that happened at a known earlier time, such as
// a freeze written again after its first write was lost.
func (g *Guard) emitAt(ctx context.Context, at time.Time, kind, id, scope string, version int64, detail any) {
	var raw json.RawMessage
	if detail != nil {
		raw, _ = json.Marshal(detail)
	}
	e := jennah.Event{
		ID:            id,
		OccurredAt:    at,
		Kind:          kind,
		Scope:         scope,
		ConfigVersion: version,
		GuardVersion:  g.S.GuardVersion,
		Detail:        raw,
	}
	if err := g.Events.Emit(ctx, e); err != nil {
		g.alert(ctx, "guardrail: event not queued", withError(fmt.Sprintf(
			"The guard could not queue the event %s for Jennah, so it may be missing from the inbox. What it records already happened in AWS.", id), err))
	}
}

func (g *Guard) alert(ctx context.Context, subject, msg string) {
	_ = g.Alerts.Alert(ctx, subject, msg)
}

// RecordAlert records a local alert, as sent, as an inbox event
// (record-alerts-in-inbox D2). It queues the event directly rather than
// through emit, whose own failure alerts, so a failure here is only logged
// and can't loop (D3).
func (g *Guard) RecordAlert(ctx context.Context, subject, msg string, sendErr error) {
	at := g.now()
	sum := sha256.Sum256([]byte(subject + "\n" + msg))
	detail := map[string]any{"subject": subject, "message": msg, "delivered": sendErr == nil}
	if sendErr != nil {
		detail["error"] = sendErr.Error()
	}
	raw, _ := json.Marshal(detail)
	e := jennah.Event{
		ID:           fmt.Sprintf("%s:%d:%x", schema.KindAlert, at.UnixNano(), sum[:4]),
		OccurredAt:   at,
		Kind:         schema.KindAlert,
		GuardVersion: g.S.GuardVersion,
		Detail:       raw,
	}
	if err := g.Events.Emit(ctx, e); err != nil {
		log.Printf("alert %q not recorded in the inbox: %v", subject, err)
	}
}

func (g *Guard) policyFor(style string) string {
	if style == config.StyleA {
		return g.S.PolicyA
	}
	return g.S.PolicyB
}

// SetCodeHash records the deployed package's hash read at cold start. When it
// can't be read, the guard reports "unknown" and alerts locally, so a
// reviewer knows to read the hash from Lambda directly.
func (g *Guard) SetCodeHash(ctx context.Context, hash string, err error) {
	if err != nil || hash == "" {
		g.S.CodeSHA256 = "unknown"
		g.alert(ctx, "guardrail: code hash unknown", withError(
			"The guard could not read its own code hash, so its events report it as unknown. Read the hash from the Lambda function's configuration to check which code is deployed.", err))
		return
	}
	g.S.CodeSHA256 = hash
}

// selfReport is what the guard says about itself in heartbeat and
// config_applied events, so a reviewer can compare the running function with
// a release from the record in Jennah.
func (g *Guard) selfReport(detail map[string]any) map[string]any {
	if detail == nil {
		detail = map[string]any{}
	}
	detail["guard_version"] = g.S.GuardVersion
	code := g.S.CodeSHA256
	if code == "" {
		code = "unknown"
	}
	detail["code_sha256"] = code
	// A stack that doesn't match its code (add-guard-upgrades D2, D4).
	detail["template_revision"] = g.S.TemplateRevision
	if g.S.TemplateRevision < MinTemplateRevision {
		detail["template_revision_needed"] = MinTemplateRevision
	}
	if g.labelMismatch() {
		detail["stack_guard_version"] = g.S.StackGuardVersion
	}
	return detail
}
