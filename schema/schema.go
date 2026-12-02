// Package schema defines the Jennah datasets and tables the guard reads and
// writes. It is the contract between the guard, the CLI and, later, the
// learning agent.
//
// Layout changes may only add tables or columns, so a guard written for an
// older layout keeps working against a newer one. Bump LayoutVersion on every
// change.
package schema

import (
	"fmt"
	"strings"

	datastorev1 "github.com/alphauslabs/jennah-sdk-go/jennah/datastore/v1"
)

// LayoutVersion is the version of the table layouts below.
const LayoutVersion = 3

// Config dataset: one table of immutable config versions.
const (
	ConfigTable       = "config_versions"
	ColVersion        = "version"      // INT64, primary key
	ColDocument       = "document"     // JSON
	ColPublishedAt    = "published_at" // TIMESTAMP
	ColNote           = "note"         // STRING, nullable
	ColLayoutVersion  = "layout_version"
	EventsTable       = "events"
	ColEventID        = "event_id"    // STRING, primary key
	ColOccurredAt     = "occurred_at" // TIMESTAMP
	ColKind           = "kind"        // STRING
	ColScope          = "scope"       // STRING, nullable
	ColConfigVersion  = "config_version"
	ColGuardVersion   = "guard_version"
	ColDetail         = "detail" // JSON
	maxMSPIDLen       = 90       // keeps guardrail.<msp>.<payer>.config within Jennah's 128
	datasetPrefix     = "guardrail."
	configDatasetPart = ".config"
	inboxDatasetPart  = ".inbox"
)

// Event kinds written to the inbox.
const (
	KindFreeze           = "freeze"
	KindWouldFreeze      = "would_freeze"
	KindLift             = "lift"
	KindFreezeCarried    = "freeze_carried"           // the guard re-attached a freeze AWS's action reset detached after a budget change
	KindConfigApplied    = "config_applied"           // a version applied in full
	KindConfigPartial    = "config_partially_applied" // only a loosening version's tightening parts
	KindConfigRejected   = "config_rejected"
	KindLooseningRaised  = "loosening_raised"
	KindLooseningOK      = "loosening_approved"
	KindLooseningDenied  = "loosening_rejected"
	KindLooseningExpired = "loosening_expired"
	KindLooseningVoid    = "loosening_cancelled"
	KindDrift            = "drift"
	KindUnprotected      = "unprotected_account" // an active account no scope covers or excludes
	KindStaleScope       = "stale_scope"         // an account scope naming an account not in the org
	KindHeartbeat        = "heartbeat"
	KindGuardInstalled   = "guard_installed" // a guard's first run with no stored state (fix-reinstall-loosening)
	KindAlert            = "alert"           // a local alert as emailed (record-alerts-in-inbox)

	KindRecipientSubscribed  = "alert_recipient_subscribed"  // the guard asked SNS to subscribe a config recipient
	KindRecipientRemoved     = "alert_recipient_removed"     // the guard unsubscribed a recipient no longer in the config
	KindRecipientUnconfirmed = "alert_recipient_unconfirmed" // a recipient hasn't confirmed its subscription; once a day

	// Fast packs (the AI pack first). Each carries the pack name in its detail.
	KindCutoff        = "cutoff"        // a pack attached its deny policy to an account
	KindWouldCutoff   = "would_cutoff"  // dry-run: a pack would have cut off an account
	KindCutoffLift    = "cutoff_lifted" // a cutoff was lifted
	KindTrailStall    = "trail_stalled" // no new trail file, or the trail can't be read
	KindTrailResume   = "trail_resumed"
	KindUsage         = "usage_summary"  // one account and model's usage for an hour
	KindPricesApplied = "prices_applied" // the guard started using a shared price version
	KindUnpricedModel = "unpriced_model" // a model with no price was first counted at the highest known price
	// add-tier-pricing: a call on a tier the tables don't price for its
	// model, first counted at the model's highest tier price (D5); a call
	// with no token counts, first counted at $0 under ai.unmeasured_calls
	// allow (D9); and Ultrafast use the metrics show that the trail didn't
	// (D10).
	KindUnpricedTier    = "unpriced_tier"
	KindUnmeasuredCall  = "unmeasured_call"
	KindUltrafastUnseen = "ultrafast_unseen"
	KindMantleUnlinked  = "mantle_unlinked" // an active account doesn't share its mantle usage with the payer in a watched region
	KindAIBlocked       = "ai_blocked"      // what the AI block policy denies changed (add-ai-blocked)
	// KindPriceOverrideLow: a config ai.prices entry is below the model's
	// release and shared price (add-price-override-check).
	KindPriceOverrideLow = "price_override_low"
	// count-prompt-cache: the daily correction raised an account's AI month
	// total to its Bedrock bill (D4), and an account's cache use is counted
	// only from the bill (D5).
	KindCostCorrected   = "cost_corrected"
	KindCacheUnmeasured = "cache_unmeasured"
)

// ValidateMSPID checks that an MSP id can form dataset ids under Jennah's id
// grammar (lowercase letters, digits, and inner '_' or '-'). Dots are refused
// so the per-MSP selector guardrail.<msp>.* reaches exactly that MSP's payer
// orgs.
func ValidateMSPID(msp string) error {
	if msp == "" || len(msp) > maxMSPIDLen {
		return fmt.Errorf("msp id must be 1 to %d characters", maxMSPIDLen)
	}
	if msp == ReservedPricesMSP {
		return fmt.Errorf("msp id %q is reserved for the shared prices dataset %s", msp, PricesDatasetID)
	}
	for i := 0; i < len(msp); i++ {
		c := msp[i]
		edge := i == 0 || i == len(msp)-1
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case !edge && (c == '_' || c == '-'):
		default:
			return fmt.Errorf("msp id %q: use lowercase letters, digits, and '_' or '-' inside", msp)
		}
	}
	return nil
}

// ValidatePayer checks a payer account id: 12 digits.
func ValidatePayer(payer string) error {
	if len(payer) != 12 || strings.Trim(payer, "0123456789") != "" {
		return fmt.Errorf("payer account %q: must be a 12-digit account id", payer)
	}
	return nil
}

// An MSP can have several payer orgs, each with its own guard and its own pair
// of datasets: guardrail.<msp>.<payer>.config and guardrail.<msp>.<payer>.inbox.

// ConfigDatasetID is the config dataset of one payer org of an MSP.
func ConfigDatasetID(msp, payer string) string {
	return datasetPrefix + msp + "." + payer + configDatasetPart
}

// InboxDatasetID is the inbox dataset of one payer org of an MSP.
func InboxDatasetID(msp, payer string) string {
	return datasetPrefix + msp + "." + payer + inboxDatasetPart
}

// MSPSelector is the dataset selector that reaches every payer org of an MSP.
func MSPSelector(msp string) string { return datasetPrefix + msp + ".*" }

// PayerSelector is the dataset selector that reaches one payer org's datasets.
func PayerSelector(msp, payer string) string { return datasetPrefix + msp + "." + payer + ".*" }

func col(name string, t datastorev1.ColumnType, nullable bool) *datastorev1.ColumnDeclaration {
	return &datastorev1.ColumnDeclaration{Name: name, Type: t, Nullable: nullable}
}

// ConfigTables declares the config dataset's tables.
func ConfigTables() []*datastorev1.TableDeclaration {
	return []*datastorev1.TableDeclaration{{
		Name: ConfigTable,
		Columns: []*datastorev1.ColumnDeclaration{
			col(ColVersion, datastorev1.ColumnType_COLUMN_TYPE_INT64, false),
			col(ColDocument, datastorev1.ColumnType_COLUMN_TYPE_JSON, false),
			col(ColPublishedAt, datastorev1.ColumnType_COLUMN_TYPE_TIMESTAMP, false),
			col(ColNote, datastorev1.ColumnType_COLUMN_TYPE_STRING, true),
			col(ColLayoutVersion, datastorev1.ColumnType_COLUMN_TYPE_INT64, false),
		},
		PrimaryKey: []string{ColVersion},
	}}
}

// InboxRetentionDays is how long inbox events are kept. Jennah removes an event
// some time after it is this old, typically within three more days. 400 days
// keeps a full year plus a month of margin for annual reviews.
const InboxRetentionDays = 400

// Daily cost extract (add-daily-cost-extract): one row per account, day,
// breakdown, and value, upserted on each extract of that day. The key leads
// with the account so writes spread across the table (rekey-daily-costs D1);
// the earlier daily_costs table, keyed day first, is no longer declared.
const (
	DailyCostsTable = "account_daily_costs"
	ColDay          = "day"        // TIMESTAMP, 00:00 UTC of the cost's day
	ColAccountID    = "account_id" // STRING
	ColBreakdown    = "breakdown"  // STRING: service, region, or record_type
	ColValue        = "value"      // STRING: the service, region, or record type
	ColUnblendedUSD = "unblended_usd"
	ColAmortizedUSD = "amortized_usd"
	// ColExtractedAt is when the row's day was last extracted. Every row of a
	// day is written in one run with the same time, so a value Cost Explorer
	// no longer reports for that day keeps an older time: readers keep, per
	// day, only the rows with the day's newest extracted_at.
	ColExtractedAt = "extracted_at"
)

// Breakdowns of the daily cost extract.
const (
	BreakdownService    = "service"
	BreakdownRegion     = "region"
	BreakdownRecordType = "record_type"
)

// InboxTables declares the inbox dataset's tables. The config dataset declares
// no retention: config versions are the record of what was enforced.
func InboxTables() []*datastorev1.TableDeclaration {
	return []*datastorev1.TableDeclaration{{
		Name: EventsTable,
		Columns: []*datastorev1.ColumnDeclaration{
			col(ColEventID, datastorev1.ColumnType_COLUMN_TYPE_STRING, false),
			col(ColOccurredAt, datastorev1.ColumnType_COLUMN_TYPE_TIMESTAMP, false),
			col(ColKind, datastorev1.ColumnType_COLUMN_TYPE_STRING, false),
			col(ColScope, datastorev1.ColumnType_COLUMN_TYPE_STRING, true),
			col(ColConfigVersion, datastorev1.ColumnType_COLUMN_TYPE_INT64, true),
			col(ColGuardVersion, datastorev1.ColumnType_COLUMN_TYPE_STRING, false),
			col(ColDetail, datastorev1.ColumnType_COLUMN_TYPE_JSON, true),
			col(ColLayoutVersion, datastorev1.ColumnType_COLUMN_TYPE_INT64, false),
		},
		PrimaryKey: []string{ColEventID},
		Retention:  &datastorev1.RowRetention{Column: ColOccurredAt, Days: InboxRetentionDays},
	}, {
		Name: DailyCostsTable,
		Columns: []*datastorev1.ColumnDeclaration{
			col(ColDay, datastorev1.ColumnType_COLUMN_TYPE_TIMESTAMP, false),
			col(ColAccountID, datastorev1.ColumnType_COLUMN_TYPE_STRING, false),
			col(ColBreakdown, datastorev1.ColumnType_COLUMN_TYPE_STRING, false),
			col(ColValue, datastorev1.ColumnType_COLUMN_TYPE_STRING, false),
			col(ColUnblendedUSD, datastorev1.ColumnType_COLUMN_TYPE_FLOAT64, false),
			col(ColAmortizedUSD, datastorev1.ColumnType_COLUMN_TYPE_FLOAT64, false),
			col(ColExtractedAt, datastorev1.ColumnType_COLUMN_TYPE_TIMESTAMP, false),
			col(ColLayoutVersion, datastorev1.ColumnType_COLUMN_TYPE_INT64, false),
		},
		PrimaryKey: []string{ColAccountID, ColDay, ColBreakdown, ColValue},
		Retention:  &datastorev1.RowRetention{Column: ColDay, Days: InboxRetentionDays},
	}}
}

// Permissions each guard credential needs, and on which datasets.
type CredentialNeeds struct {
	Name        string
	DatasetIDs  []string
	Permissions []string
}

// GuardCredentials lists the reach of one payer org's guard reader and writer.
func GuardCredentials(msp, payer string) []CredentialNeeds {
	return []CredentialNeeds{
		{
			Name: "reader",
			// The inbox is read only: a reinstalled guard finds the version
			// that was in force there (fix-reinstall-loosening).
			DatasetIDs:  []string{ConfigDatasetID(msp, payer), PricesDatasetID, InboxDatasetID(msp, payer)},
			Permissions: []string{"datastore.data:read", "datastore.schema:read", "approval.requests:create", "approval.requests:read", "approval.requests:cancel"},
		},
		{
			Name:        "writer",
			DatasetIDs:  []string{InboxDatasetID(msp, payer)},
			Permissions: []string{"datastore.data:write"},
		},
	}
}

// PricePublisherCredential is the reach of the price publisher key, held by
// the one payer org whose stack publishes the enterprise's shared prices
// (add-scheduled-price-publish D7). It reads the latest version and writes new
// ones, and nothing else.
func PricePublisherCredential() CredentialNeeds {
	return CredentialNeeds{
		Name:        "price publisher",
		DatasetIDs:  []string{PricesDatasetID},
		Permissions: []string{"datastore.data:read", "datastore.data:write"},
	}
}

// Shared prices: one dataset per Jennah enterprise, read by every guard in it.
const (
	PricesDatasetID   = datasetPrefix + "prices"
	ReservedPricesMSP = "prices" // no MSP may be named this

	PriceVersionsTable = "price_versions"
	PriceChunksTable   = "price_chunks"

	ColManifest = "manifest" // JSON: the version's chunks and their hashes
	ColPack     = "pack"
	ColRegion   = "region"

	// PricesLayoutVersion is the shape of price manifests and chunks.
	PricesLayoutVersion = 1
)

// PricesTables declares the shared prices dataset's tables (design D1 of
// add-shared-prices): a manifest per version, and chunks fetched by key.
func PricesTables() []*datastorev1.TableDeclaration {
	return []*datastorev1.TableDeclaration{
		{
			Name: PriceVersionsTable,
			Columns: []*datastorev1.ColumnDeclaration{
				col(ColVersion, datastorev1.ColumnType_COLUMN_TYPE_INT64, false),
				col(ColPublishedAt, datastorev1.ColumnType_COLUMN_TYPE_TIMESTAMP, false),
				col(ColNote, datastorev1.ColumnType_COLUMN_TYPE_STRING, true),
				col(ColLayoutVersion, datastorev1.ColumnType_COLUMN_TYPE_INT64, false),
				col(ColManifest, datastorev1.ColumnType_COLUMN_TYPE_JSON, false),
			},
			PrimaryKey: []string{ColVersion},
		},
		{
			Name: PriceChunksTable,
			Columns: []*datastorev1.ColumnDeclaration{
				col(ColVersion, datastorev1.ColumnType_COLUMN_TYPE_INT64, false),
				col(ColPack, datastorev1.ColumnType_COLUMN_TYPE_STRING, false),
				col(ColRegion, datastorev1.ColumnType_COLUMN_TYPE_STRING, false),
				col(ColDocument, datastorev1.ColumnType_COLUMN_TYPE_JSON, false),
			},
			PrimaryKey: []string{ColVersion, ColPack, ColRegion},
		},
	}
}
