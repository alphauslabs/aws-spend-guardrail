package awsx

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alphauslabs/aws-spend-guardrail/internal/guard"
	"github.com/alphauslabs/aws-spend-guardrail/schema"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/costexplorer"
	cetypes "github.com/aws/aws-sdk-go-v2/service/costexplorer/types"
)

func dayResult(day string, groups ...cetypes.Group) cetypes.ResultByTime {
	return cetypes.ResultByTime{TimePeriod: &cetypes.DateInterval{Start: aws.String(day)}, Groups: groups}
}

func group(account, value, unblended, amortized string) cetypes.Group {
	return cetypes.Group{Keys: []string{account, value}, Metrics: map[string]cetypes.MetricValue{
		"UnblendedCost": {Amount: aws.String(unblended)}, "AmortizedCost": {Amount: aws.String(amortized)},
	}}
}

var (
	d1 = time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	d4 = d1.AddDate(0, 0, 3)
)

// One query grouped by account and the breakdown, daily, both metrics, the
// whole window when it isn't paged; zero rows are dropped.
func TestDailyCostsUnpaged(t *testing.T) {
	f := &fakeCost{pages: []*costexplorer.GetCostAndUsageOutput{{ResultsByTime: []cetypes.ResultByTime{
		dayResult("2026-11-28", group("111122223333", "Amazon EC2", "10.5", "9.25"), group("111122223333", "Tax", "0", "0")),
		dayResult("2026-11-29", group("444455556666", "Amazon S3", "1", "1")),
		dayResult("2026-11-30"),
	}}}}
	budget := 5
	rows, end, err := (&CostExplorer{API: f}).DailyCosts(context.Background(), d1, d4, schema.BreakdownService, &budget)
	if err != nil {
		t.Fatal(err)
	}
	if !end.Equal(d4) || budget != 4 || len(rows) != 2 {
		t.Fatalf("end %v, budget %d, rows %+v", end, budget, rows)
	}
	if r := rows[0]; !r.Day.Equal(d1) || r.Account != "111122223333" || r.Breakdown != "service" || r.Value != "Amazon EC2" || r.UnblendedUSD != 10.5 || r.AmortizedUSD != 9.25 {
		t.Fatalf("row %+v", r)
	}
	in := f.in[0]
	if in.Granularity != cetypes.GranularityDaily || len(in.Metrics) != 2 || len(in.GroupBy) != 2 ||
		aws.ToString(in.GroupBy[0].Key) != "LINKED_ACCOUNT" || aws.ToString(in.GroupBy[1].Key) != "SERVICE" ||
		aws.ToString(in.TimePeriod.Start) != "2026-11-28" || aws.ToString(in.TimePeriod.End) != "2026-12-01" || in.Filter != nil {
		t.Fatalf("query %+v", in)
	}
}

// Every page is read while the budget lasts, following the page token.
func TestDailyCostsPaged(t *testing.T) {
	f := &fakeCost{pages: []*costexplorer.GetCostAndUsageOutput{
		{ResultsByTime: []cetypes.ResultByTime{dayResult("2026-11-28", group("111122223333", "us-east-1", "1", "1"))}, NextPageToken: aws.String("p2")},
		{ResultsByTime: []cetypes.ResultByTime{dayResult("2026-11-29", group("111122223333", "us-east-1", "2", "2"))}},
	}}
	budget := 5
	rows, end, err := (&CostExplorer{API: f}).DailyCosts(context.Background(), d1, d4, schema.BreakdownRegion, &budget)
	if err != nil || !end.Equal(d4) || len(rows) != 2 || budget != 3 || aws.ToString(f.in[1].NextPageToken) != "p2" || aws.ToString(f.in[0].GroupBy[1].Key) != "REGION" {
		t.Fatalf("rows %d, end %v, budget %d, err %v", len(rows), end, budget, err)
	}
}

// When the budget runs out with pages left, the last day read may be partial:
// it and later days are dropped, and end is that day.
func TestDailyCostsCutAtTheLastCompleteDay(t *testing.T) {
	f := &fakeCost{pages: []*costexplorer.GetCostAndUsageOutput{
		{ResultsByTime: []cetypes.ResultByTime{
			dayResult("2026-11-28", group("111122223333", "Usage", "1", "1")),
			dayResult("2026-11-29", group("111122223333", "Usage", "2", "2")),
		}, NextPageToken: aws.String("p2")},
	}}
	budget := 1
	rows, end, err := (&CostExplorer{API: f}).DailyCosts(context.Background(), d1, d4, schema.BreakdownRecordType, &budget)
	if err != nil || len(rows) != 1 || !rows[0].Day.Equal(d1) || !end.Equal(d1.AddDate(0, 0, 1)) || budget != 0 {
		t.Fatalf("rows %+v, end %v, budget %d, err %v", rows, end, budget, err)
	}
	budget = 0
	rows, end, err = (&CostExplorer{API: f}).DailyCosts(context.Background(), d1, d4, schema.BreakdownRecordType, &budget)
	if err != nil || len(rows) != 0 || !end.Equal(d1) || len(f.in) != 1 {
		t.Fatalf("no budget: rows %d, end %v, calls %d, err %v", len(rows), end, len(f.in), err)
	}
}

// A refusal for data older than Cost Explorer keeps is ErrNoCostHistory.
func TestDailyCostsTooOld(t *testing.T) {
	f := &fakeCost{err: &cetypes.DataUnavailableException{Message: aws.String("data unavailable")}}
	budget := 3
	_, end, err := (&CostExplorer{API: f}).DailyCosts(context.Background(), d1, d4, schema.BreakdownService, &budget)
	if !errors.Is(err, guard.ErrNoCostHistory) || !end.Equal(d1) {
		t.Fatalf("end %v, err %v", end, err)
	}
}

// The Bedrock bill sums every service with "Bedrock" in its name per
// account, across pages, month to date (count-prompt-cache D4).
func TestBedrockMonth(t *testing.T) {
	f := &fakeCost{pages: []*costexplorer.GetCostAndUsageOutput{
		{ResultsByTime: []cetypes.ResultByTime{dayResult("2026-12-01",
			group("777788889999", "Claude Opus 5.5 (Amazon Bedrock Edition)", "1636.5", "0"),
			group("777788889999", "Amazon Elastic Compute Cloud - Compute", "1013", "0"),
		)}, NextPageToken: aws.String("p2")},
		{ResultsByTime: []cetypes.ResultByTime{dayResult("2026-12-01",
			group("777788889999", "Amazon Bedrock AgentCore", "3.5", "0"),
			group("790013274853", "Claude Sonnet 5.5 (Amazon Bedrock Edition)", "0", "0"),
		)}},
	}}
	got, err := (&CostExplorer{API: f}).BedrockMonth(context.Background(), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 2, 13, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got["777788889999"].USD != 1640 || len(got["777788889999"].Services) != 2 {
		t.Fatalf("bills %+v", got)
	}
	in := f.in[0]
	if in.Granularity != cetypes.GranularityMonthly || aws.ToString(in.GroupBy[1].Key) != "SERVICE" ||
		aws.ToString(in.TimePeriod.Start) != "2026-12-01" || aws.ToString(in.TimePeriod.End) != "2026-12-03" || len(f.in) != 2 {
		t.Fatalf("query %+v, %d calls", in, len(f.in))
	}
	r := &fakeCost{pages: []*costexplorer.GetCostAndUsageOutput{{ResultsByTime: []cetypes.ResultByTime{{Groups: []cetypes.Group{
		{Keys: []string{"ap-northeast-1"}, Metrics: map[string]cetypes.MetricValue{"UnblendedCost": {Amount: aws.String("1600")}}},
		{Keys: []string{"NoRegion"}, Metrics: map[string]cetypes.MetricValue{"UnblendedCost": {Amount: aws.String("3")}}},
	}}}}}}
	regions, err := (&CostExplorer{API: r}).BedrockRegions(context.Background(), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC), "777788889999", got["777788889999"].Services)
	if err != nil || len(regions) != 1 || regions[0] != "ap-northeast-1" || r.in[0].Filter == nil || len(r.in[0].Filter.And) != 2 {
		t.Fatalf("regions %v, %v", regions, err)
	}
}
