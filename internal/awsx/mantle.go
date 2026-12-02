package awsx

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/alphauslabs/aws-spend-guardrail/internal/activity"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	cwtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
	"github.com/aws/aws-sdk-go-v2/service/oam"
)

// CloudWatchAPI is the part of CloudWatch the mantle reader uses.
type CloudWatchAPI interface {
	GetMetricData(context.Context, *cloudwatch.GetMetricDataInput, ...func(*cloudwatch.Options)) (*cloudwatch.GetMetricDataOutput, error)
}

// mantleSearch is the cross-account search of design D2 of add-mantle-usage:
// every linked account's mantle inferences and tokens per model and minute,
// labeled with the account, the model, and the metric.
const (
	mantleSearch = `SEARCH('{AWS/BedrockMantle,Model} MetricName=("Inferences" OR "TotalInputTokens" OR "TotalOutputTokens")', 'Sum', 60)`
	mantleLabel  = `${PROP('AccountId')}|${PROP('Dim.Model')}|${PROP('MetricName')}`
)

// cacheSearch is the cross-account search of design D2 of count-prompt-cache:
// every linked account's Bedrock runtime prompt-cache reads and writes per
// model id and minute.
const (
	cacheSearch = `SEARCH('{AWS/Bedrock,ModelId} MetricName=("CacheReadInputTokenCount" OR "CacheWriteInputTokenCount")', 'Sum', 60)`
	cacheLabel  = `${PROP('AccountId')}|${PROP('Dim.ModelId')}|${PROP('MetricName')}`
)

// MantleMetrics reads one region's mantle usage from the payer account, which
// is the monitoring account of a CloudWatch cross-account observability sink.
type MantleMetrics struct {
	API CloudWatchAPI
	// Sinks, when set, is checked before each read: without a sink the search
	// returns no series instead of failing, which would look like no use
	// (add-mantle-usage D5, found in the live check).
	Sinks OAMAPI
}

// ErrNoSink is returned when the region has no observability sink.
var ErrNoSink = errors.New("no CloudWatch observability sink in the payer account in this region, so member accounts share no usage metrics")

// Usage returns each account, model, and minute's inferences and tokens in
// [from, to).
func (m *MantleMetrics) Usage(ctx context.Context, from, to time.Time) ([]activity.MetricPoint, error) {
	return search(ctx, m.API, m.Sinks, from, to, metricSearch{
		id: "mantle", expr: mantleSearch, label: mantleLabel, what: "mantle metrics",
		set: func(p *activity.MetricPoint, metric string, v int64) {
			switch metric {
			case "Inferences":
				p.Calls = v
			case "TotalInputTokens":
				p.In = v
			case "TotalOutputTokens":
				p.Out = v
			}
		},
	})
}

// CacheMetrics reads one region's Bedrock runtime prompt-cache token counts
// from the payer account, through the same observability sink as
// MantleMetrics (count-prompt-cache D2).
type CacheMetrics struct {
	API   CloudWatchAPI
	Sinks OAMAPI
}

// Usage returns each account, model id, and minute's cache read and write
// tokens in [from, to). A metric with no point in a minute reads as zero.
func (m *CacheMetrics) Usage(ctx context.Context, from, to time.Time) ([]activity.MetricPoint, error) {
	return search(ctx, m.API, m.Sinks, from, to, metricSearch{
		id: "cache", expr: cacheSearch, label: cacheLabel, what: "cache metrics",
		set: func(p *activity.MetricPoint, metric string, v int64) {
			switch metric {
			case "CacheReadInputTokenCount":
				p.CacheRead = v
			case "CacheWriteInputTokenCount":
				p.CacheWrite = v
			}
		},
	})
}

// metricSearch is one cross-account metrics search: its expression, its
// label (account|model|metric), and how a metric's value sets a point.
type metricSearch struct {
	id, expr, label, what string
	set                   func(p *activity.MetricPoint, metric string, v int64)
}

// search runs a metrics search over [from, to), following pages, and returns
// one point per account, model, and minute.
func search(ctx context.Context, api CloudWatchAPI, sinks OAMAPI, from, to time.Time, s metricSearch) ([]activity.MetricPoint, error) {
	if sinks != nil {
		out, err := sinks.ListSinks(ctx, &oam.ListSinksInput{})
		if err != nil {
			return nil, fmt.Errorf("list observability sinks: %w", err)
		}
		if len(out.Items) == 0 {
			return nil, ErrNoSink
		}
	}
	in := &cloudwatch.GetMetricDataInput{
		StartTime: aws.Time(from), EndTime: aws.Time(to), ScanBy: cwtypes.ScanByTimestampAscending,
		MetricDataQueries: []cwtypes.MetricDataQuery{{Id: aws.String(s.id), Expression: aws.String(s.expr), Label: aws.String(s.label), Period: aws.Int32(60)}},
	}
	points := map[string]*activity.MetricPoint{}
	var order []string
	for {
		out, err := api.GetMetricData(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", s.what, err)
		}
		for _, msg := range out.Messages {
			if code := aws.ToString(msg.Code); code != "" && !strings.EqualFold(code, "PartialData") {
				return nil, fmt.Errorf("read %s: %s: %s", s.what, code, aws.ToString(msg.Value))
			}
		}
		for _, r := range out.MetricDataResults {
			if r.StatusCode == cwtypes.StatusCodeForbidden || r.StatusCode == cwtypes.StatusCodeInternalError {
				return nil, fmt.Errorf("read %s: %s", s.what, r.StatusCode)
			}
			parts := strings.Split(aws.ToString(r.Label), "|")
			if len(parts) != 3 || parts[0] == "" || parts[1] == "" {
				continue
			}
			for i, ts := range r.Timestamps {
				if i >= len(r.Values) {
					break
				}
				minute := ts.UTC().Truncate(time.Minute)
				k := minute.Format(time.RFC3339) + "|" + parts[0] + "|" + parts[1]
				p := points[k]
				if p == nil {
					p = &activity.MetricPoint{Account: parts[0], Model: parts[1], Minute: minute}
					points[k] = p
					order = append(order, k)
				}
				s.set(p, parts[2], int64(r.Values[i]+0.5))
			}
		}
		if out.NextToken == nil {
			break
		}
		in.NextToken = out.NextToken
	}
	res := make([]activity.MetricPoint, 0, len(order))
	for _, k := range order {
		res = append(res, *points[k])
	}
	return res, nil
}

// OAMAPI is the part of CloudWatch Observability Access Manager the guard uses.
type OAMAPI interface {
	ListSinks(context.Context, *oam.ListSinksInput, ...func(*oam.Options)) (*oam.ListSinksOutput, error)
	ListAttachedLinks(context.Context, *oam.ListAttachedLinksInput, ...func(*oam.Options)) (*oam.ListAttachedLinksOutput, error)
}

// MantleLinks reports the account's sink in one region and the accounts
// linked to it (add-mantle-usage D6). sink is "" when there is none.
func MantleLinks(ctx context.Context, api OAMAPI) (sink string, linked map[string]bool, err error) {
	sinks, err := api.ListSinks(ctx, &oam.ListSinksInput{})
	if err != nil {
		return "", nil, fmt.Errorf("list observability sinks: %w", err)
	}
	if len(sinks.Items) == 0 {
		return "", nil, nil
	}
	sink = aws.ToString(sinks.Items[0].Arn)
	linked = map[string]bool{}
	in := &oam.ListAttachedLinksInput{SinkIdentifier: aws.String(sink)}
	for {
		out, err := api.ListAttachedLinks(ctx, in)
		if err != nil {
			return sink, nil, fmt.Errorf("list links to %s: %w", sink, err)
		}
		for _, l := range out.Items {
			// arn:aws:oam:<region>:<account>:link/<id>
			if parts := strings.Split(aws.ToString(l.LinkArn), ":"); len(parts) > 4 && parts[4] != "" {
				linked[parts[4]] = true
			}
		}
		if out.NextToken == nil {
			break
		}
		in.NextToken = out.NextToken
	}
	return sink, linked, nil
}
