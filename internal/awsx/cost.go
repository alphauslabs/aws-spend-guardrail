package awsx

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/alphauslabs/aws-spend-guardrail/internal/guard"
	"github.com/alphauslabs/aws-spend-guardrail/internal/jennah"
	"github.com/alphauslabs/aws-spend-guardrail/schema"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/costexplorer"
	cetypes "github.com/aws/aws-sdk-go-v2/service/costexplorer/types"
	"github.com/aws/smithy-go"
)

// CostAPI is the part of the Cost Explorer client the guard uses. Each call is
// billed (0.01 USD at the time of writing), so callers keep them few.
type CostAPI interface {
	GetCostAndUsage(context.Context, *costexplorer.GetCostAndUsageInput, ...func(*costexplorer.Options)) (*costexplorer.GetCostAndUsageOutput, error)
}

// CostExplorer implements guard.SpendSource. AWS Budgets zeroes a budget's
// calculated spend whenever the budget is created or updated, until AWS
// recalculates; Cost Explorer keeps reporting it, so the guard reads spend
// here when the budget's figure can't be trusted (fix-budget-spend-reset).
type CostExplorer struct {
	API CostAPI
}

const ceDate = "2006-01-02"

// Actual returns the unblended cost of the given linked accounts from the
// start of from's day to the end of to's day. No record type is filtered out,
// which matches a budget's default cost types (credits and refunds included).
func (c *CostExplorer) Actual(ctx context.Context, accounts []string, from, to time.Time) (float64, error) {
	if len(accounts) == 0 {
		return 0, nil
	}
	in := &costexplorer.GetCostAndUsageInput{
		TimePeriod: &cetypes.DateInterval{
			Start: aws.String(from.UTC().Format(ceDate)),
			End:   aws.String(to.UTC().AddDate(0, 0, 1).Format(ceDate)), // End is exclusive
		},
		Granularity: cetypes.GranularityMonthly,
		Metrics:     []string{"UnblendedCost"},
		Filter: &cetypes.Expression{Dimensions: &cetypes.DimensionValues{
			Key:    cetypes.DimensionLinkedAccount,
			Values: accounts,
		}},
	}
	var total float64
	for {
		out, err := c.API.GetCostAndUsage(ctx, in)
		if err != nil {
			return 0, fmt.Errorf("cost explorer: %w", err)
		}
		for _, r := range out.ResultsByTime {
			m, ok := r.Total["UnblendedCost"]
			if !ok || m.Amount == nil {
				continue
			}
			v, err := strconv.ParseFloat(aws.ToString(m.Amount), 64)
			if err != nil {
				return 0, fmt.Errorf("cost explorer amount %q: %w", aws.ToString(m.Amount), err)
			}
			total += v
		}
		if out.NextPageToken == nil {
			return total, nil
		}
		in.NextPageToken = out.NextPageToken
	}
}

var _ guard.SpendSource = (*CostExplorer)(nil)

var breakdownDimension = map[string]cetypes.Dimension{
	schema.BreakdownService:    cetypes.DimensionService,
	schema.BreakdownRegion:     cetypes.DimensionRegion,
	schema.BreakdownRecordType: cetypes.DimensionRecordType,
}

// DailyCosts implements guard.CostSource (add-daily-cost-extract D2): one
// daily-granularity query grouped by linked account and the breakdown's
// dimension, with unblended and amortized cost and no record type filtered
// out. Each page takes one from budget. When the budget runs out with pages
// left, the last day read may be partial, so it and any later day are dropped.
func (c *CostExplorer) DailyCosts(ctx context.Context, from, to time.Time, breakdown string, budget *int) ([]jennah.CostRow, time.Time, error) {
	dim, ok := breakdownDimension[breakdown]
	if !ok {
		return nil, from, fmt.Errorf("unknown breakdown %q", breakdown)
	}
	in := &costexplorer.GetCostAndUsageInput{
		TimePeriod: &cetypes.DateInterval{
			Start: aws.String(from.UTC().Format(ceDate)),
			End:   aws.String(to.UTC().Format(ceDate)), // exclusive
		},
		Granularity: cetypes.GranularityDaily,
		Metrics:     []string{"UnblendedCost", "AmortizedCost"},
		GroupBy: []cetypes.GroupDefinition{
			{Type: cetypes.GroupDefinitionTypeDimension, Key: aws.String(string(cetypes.DimensionLinkedAccount))},
			{Type: cetypes.GroupDefinitionTypeDimension, Key: aws.String(string(dim))},
		},
	}
	var rows []jennah.CostRow
	var lastDay time.Time
	for {
		if *budget <= 0 {
			// Pages left: the last day seen may be partial.
			end := lastDay
			if end.IsZero() {
				end = from
			}
			keep := rows[:0]
			for _, r := range rows {
				if r.Day.Before(end) {
					keep = append(keep, r)
				}
			}
			return keep, end, nil
		}
		*budget--
		out, err := c.API.GetCostAndUsage(ctx, in)
		if err != nil {
			if noHistory(err) {
				return nil, from, fmt.Errorf("%w: %v", guard.ErrNoCostHistory, err)
			}
			return nil, from, fmt.Errorf("cost explorer: %w", err)
		}
		for _, r := range out.ResultsByTime {
			day, err := time.Parse(ceDate, aws.ToString(r.TimePeriod.Start))
			if err != nil {
				return nil, from, fmt.Errorf("cost explorer day %q: %w", aws.ToString(r.TimePeriod.Start), err)
			}
			if day.After(lastDay) {
				lastDay = day
			}
			for _, g := range r.Groups {
				if len(g.Keys) != 2 {
					continue
				}
				unblended, err := amount(g.Metrics, "UnblendedCost")
				if err != nil {
					return nil, from, err
				}
				amortized, err := amount(g.Metrics, "AmortizedCost")
				if err != nil {
					return nil, from, err
				}
				if unblended == 0 && amortized == 0 {
					continue
				}
				rows = append(rows, jennah.CostRow{Day: day, Account: g.Keys[0], Breakdown: breakdown, Value: g.Keys[1], UnblendedUSD: unblended, AmortizedUSD: amortized})
			}
		}
		if out.NextPageToken == nil || aws.ToString(out.NextPageToken) == "" {
			return rows, to, nil
		}
		in.NextPageToken = out.NextPageToken
	}
}

func amount(m map[string]cetypes.MetricValue, name string) (float64, error) {
	v, ok := m[name]
	if !ok || v.Amount == nil {
		return 0, nil
	}
	f, err := strconv.ParseFloat(aws.ToString(v.Amount), 64)
	if err != nil {
		return 0, fmt.Errorf("cost explorer %s %q: %w", name, aws.ToString(v.Amount), err)
	}
	return f, nil
}

// noHistory reports a refusal for a period older than Cost Explorer keeps.
// AWS reports it as DataUnavailableException, or as a validation error about
// the start date (task 4.1 records which).
func noHistory(err error) bool {
	var du *cetypes.DataUnavailableException
	if errors.As(err, &du) {
		return true
	}
	var ae smithy.APIError
	if errors.As(err, &ae) && ae.ErrorCode() == "ValidationException" {
		m := strings.ToLower(ae.ErrorMessage())
		return strings.Contains(m, "historical") || strings.Contains(m, "too old") || strings.Contains(m, "start date") || strings.Contains(m, "months")
	}
	return false
}

var _ guard.CostSource = (*CostExplorer)(nil)
