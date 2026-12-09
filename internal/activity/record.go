// Package activity is the guard's fast path: it reads the organization
// CloudTrail trail as it lands, hands records to packs, keeps per-account
// totals, and cuts off an account with a pack's own deny policy.
package activity

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
)

// Record is the part of a CloudTrail record the packs use.
type Record struct {
	EventTime   time.Time
	EventSource string
	EventName   string
	EventType   string // AwsApiCall, AwsServiceEvent, ...
	// EventCategory is Management or Data. A trail that logs a service's
	// data events can record one call as both (fix-data-event-double-count).
	EventCategory string
	Region        string
	Account       string // the account the call was made in
	CallerARN     string
	CallerType    string
	ErrorCode     string
	// ModelID is requestParameters.modelId, or for a record without request
	// parameters (a streaming completion) the first resource ARN. For a
	// successful CreateInferenceProfile event, it is the new profile's ARN.
	ModelID string
	// ResourceModelARN is the Bedrock foundation-model or system
	// inference-profile ARN named in resources[], or modelSource.copyFrom on a
	// CreateInferenceProfile event. For calls through an application inference
	// profile, CloudTrail names the profile in ModelID and the underlying model
	// in resources[]; the engine also populates this on metric records from
	// remembered profiles.
	ResourceModelARN string
	InputTokens      int64
	OutputTokens     int64
	BearerToken      bool // additionalEventData.callWithBearerToken
	// ServiceTier is the service tier the call asked for, lowercased, from
	// requestParameters.serviceTier.type, additionalEventData.serviceTier, or
	// a completion record's additionalEntries; "" for none, and "default"
	// reads as none (add-tier-pricing D3).
	ServiceTier string
	// Stream is additionalEventData.stream or a completion's
	// additionalEntries.stream: an OpenAI-compatible call that streams.
	Stream bool
	// RequestID is the call's requestID; ParentRequestID is a completion
	// record's serviceEventDetails.parentRequestId, the requestID of the call
	// it completes (add-tier-pricing D7).
	RequestID       string
	ParentRequestID string
	// TierUnknown: the record can't show the tier the call used, as for a
	// ConverseStream completion whose call record the guard didn't see
	// (add-tier-pricing D7). The engine sets it.
	TierUnknown bool
	// Calls is how many calls the record stands for: 1 for a trail record,
	// and a minute's growth in inferences for mantle usage read from metrics
	// (add-mantle-usage D1).
	Calls int64
	// CacheReadTokens and CacheWriteTokens are a minute's growth in an
	// account and model's prompt-cache tokens, for a record read from
	// Bedrock runtime metrics (count-prompt-cache D2). The trail records none.
	CacheReadTokens  int64
	CacheWriteTokens int64
}

// The CloudTrail event categories the guard tells apart.
const (
	CategoryManagement = "Management"
	CategoryData       = "Data"
	// CategoryMetric marks usage read from metrics, not the trail
	// (add-mantle-usage D1).
	CategoryMetric = "Metric"
)

type rawRecord struct {
	EventTime    string `json:"eventTime"`
	EventSource  string `json:"eventSource"`
	EventName    string `json:"eventName"`
	EventType    string `json:"eventType"`
	EventCat     string `json:"eventCategory"`
	AWSRegion    string `json:"awsRegion"`
	RecipientAcc string `json:"recipientAccountId"`
	ErrorCode    string `json:"errorCode"`
	UserIdentity struct {
		Type string `json:"type"`
		ARN  string `json:"arn"`
	} `json:"userIdentity"`
	RequestID         string `json:"requestID"`
	RequestParameters struct {
		ModelID     string `json:"modelId"`
		ServiceTier struct {
			Type string `json:"type"`
		} `json:"serviceTier"`
		ModelSource json.RawMessage `json:"modelSource"`
	} `json:"requestParameters"`
	ResponseElements    json.RawMessage `json:"responseElements"`
	AdditionalEventData struct {
		InputTokens         int64  `json:"inputTokens"`
		OutputTokens        int64  `json:"outputTokens"`
		CallWithBearerToken bool   `json:"callWithBearerToken"`
		ServiceTier         string `json:"serviceTier"`
		Stream              bool   `json:"stream"`
	} `json:"additionalEventData"`
	ServiceEventDetails struct {
		ParentRequestID     string `json:"parentRequestId"`
		AdditionalEventData struct {
			AdditionalEntries struct {
				InputTokens  int64  `json:"inputTokens"`
				OutputTokens int64  `json:"outputTokens"`
				ServiceTier  string `json:"serviceTier"`
				Stream       bool   `json:"stream"`
			} `json:"additionalEntries"`
		} `json:"AdditionalEventData"`
	} `json:"serviceEventDetails"`
	Resources []struct {
		ARN string `json:"ARN"`
	} `json:"resources"`
}

// ParseFile reads one gzipped CloudTrail log file.
func ParseFile(gz []byte) ([]Record, error) {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, fmt.Errorf("gunzip: %w", err)
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		return nil, fmt.Errorf("gunzip: %w", err)
	}
	var f struct {
		Records []json.RawMessage `json:"Records"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("parse trail file: %w", err)
	}
	out := make([]Record, 0, len(f.Records))
	for _, m := range f.Records {
		var r rawRecord
		if err := json.Unmarshal(m, &r); err != nil {
			continue // one odd record doesn't spoil the file
		}
		t, err := time.Parse(time.RFC3339, r.EventTime)
		if err != nil {
			continue
		}
		rec := Record{
			EventTime:     t.UTC(),
			EventSource:   r.EventSource,
			EventName:     r.EventName,
			EventType:     r.EventType,
			EventCategory: r.EventCat,
			Region:        r.AWSRegion,
			Account:       r.RecipientAcc,
			CallerARN:     r.UserIdentity.ARN,
			CallerType:    r.UserIdentity.Type,
			ErrorCode:     r.ErrorCode,
			ModelID:       r.RequestParameters.ModelID,
			InputTokens:   r.AdditionalEventData.InputTokens,
			OutputTokens:  r.AdditionalEventData.OutputTokens,
			BearerToken:   r.AdditionalEventData.CallWithBearerToken,
			Calls:         1,
			ServiceTier: tierName(r.RequestParameters.ServiceTier.Type, r.AdditionalEventData.ServiceTier,
				r.ServiceEventDetails.AdditionalEventData.AdditionalEntries.ServiceTier),
			Stream:          r.AdditionalEventData.Stream || r.ServiceEventDetails.AdditionalEventData.AdditionalEntries.Stream,
			RequestID:       r.RequestID,
			ParentRequestID: r.ServiceEventDetails.ParentRequestID,
		}
		if rec.EventCategory == "" {
			rec.EventCategory = CategoryManagement // management records always carried one; old fixtures don't
		}
		if e := r.ServiceEventDetails.AdditionalEventData.AdditionalEntries; e.InputTokens != 0 || e.OutputTokens != 0 {
			rec.InputTokens, rec.OutputTokens = e.InputTokens, e.OutputTokens
		}
		if res := resourceModelARN(r.Resources); res != "" {
			rec.ResourceModelARN = res
		}
		if rec.EventSource == "bedrock.amazonaws.com" && rec.EventName == "CreateInferenceProfile" && rec.ErrorCode == "" {
			if profileARN, copyFrom := parseCreateInferenceProfile(r.RequestParameters.ModelSource, r.ResponseElements); profileARN != "" && copyFrom != "" {
				rec.ModelID = profileARN
				rec.ResourceModelARN = copyFrom
			}
		}
		if rec.ModelID == "" && len(r.Resources) > 0 {
			if rec.ResourceModelARN != "" {
				rec.ModelID = rec.ResourceModelARN
			} else {
				rec.ModelID = r.Resources[0].ARN
			}
		}
		out = append(out, rec)
	}
	return out, nil
}

// resourceModelARN returns the underlying Bedrock model or system inference
// profile ARN from a record's resources list, preferring a foundation-model
// ARN and ignoring application inference profiles.
func resourceModelARN(resources []struct {
	ARN string `json:"ARN"`
}) string {
	var profile string
	for _, res := range resources {
		if strings.Contains(res.ARN, ":foundation-model/") {
			return res.ARN
		}
		if profile == "" && strings.Contains(res.ARN, ":inference-profile/") {
			profile = res.ARN
		}
	}
	return profile
}

// parseCreateInferenceProfile extracts the created application inference
// profile ARN and its modelSource.copyFrom ARN from a CreateInferenceProfile
// record. It ignores copyFrom values that are themselves application inference
// profiles.
func parseCreateInferenceProfile(modelSource, responseElements json.RawMessage) (profileARN, copyFrom string) {
	if len(modelSource) == 0 || len(responseElements) == 0 {
		return "", ""
	}
	var src struct {
		CopyFrom string `json:"copyFrom"`
	}
	var resp struct {
		InferenceProfileARN string `json:"inferenceProfileArn"`
	}
	if err := json.Unmarshal(modelSource, &src); err != nil {
		return "", ""
	}
	if err := json.Unmarshal(responseElements, &resp); err != nil {
		return "", ""
	}
	if !strings.Contains(resp.InferenceProfileARN, ":application-inference-profile/") || src.CopyFrom == "" || strings.Contains(src.CopyFrom, ":application-inference-profile/") {
		return "", ""
	}
	return resp.InferenceProfileARN, src.CopyFrom
}

// tierName is the first service tier named, lowercased, with "default" read
// as none (add-tier-pricing D3).
func tierName(names ...string) string {
	for _, n := range names {
		if n = strings.ToLower(strings.TrimSpace(n)); n != "" {
			if n == "default" {
				return ""
			}
			return n
		}
	}
	return ""
}
