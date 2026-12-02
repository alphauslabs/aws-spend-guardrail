package jennah

import (
	"context"
	"fmt"
	"time"

	"github.com/alphauslabs/aws-spend-guardrail/schema"
	datastorev1 "github.com/alphauslabs/jennah-sdk-go/jennah/datastore/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// CostRow is one row of the daily cost extract (add-daily-cost-extract): an
// account's cost on one day, for one value of one breakdown.
type CostRow struct {
	Day          time.Time // 00:00 UTC of the cost's day
	Account      string
	Breakdown    string // schema.BreakdownService, BreakdownRegion, or BreakdownRecordType
	Value        string
	UnblendedUSD float64
	AmortizedUSD float64
}

// maxCostOpsPerCommit keeps a commit of cost rows well under Jennah's request
// size limit: a row is a few hundred bytes.
const maxCostOpsPerCommit = 500

// WriteCosts upserts cost rows into the inbox's account_daily_costs table, in batches.
// Every row carries extractedAt, the same for all rows a run writes, so readers
// can tell a day's current rows from values Cost Explorer no longer reports
// for it (design D3).
func (c *Client) WriteCosts(ctx context.Context, datasetID string, rows []CostRow, extractedAt time.Time) error {
	ds := c.c.Dataset(datasetID)
	at := timestamppb.New(extractedAt.UTC())
	for start := 0; start < len(rows); start += maxCostOpsPerCommit {
		end := min(start+maxCostOpsPerCommit, len(rows))
		ops := make([]*datastorev1.RowOperation, 0, end-start)
		for _, r := range rows[start:end] {
			ops = append(ops, &datastorev1.RowOperation{
				Table: schema.DailyCostsTable,
				Type:  datastorev1.OperationType_OPERATION_TYPE_UPSERT,
				Row: &datastorev1.Row{Columns: map[string]*datastorev1.Value{
					schema.ColDay:           {Kind: &datastorev1.Value_TimestampValue{TimestampValue: timestamppb.New(r.Day.UTC())}},
					schema.ColAccountID:     strVal(r.Account),
					schema.ColBreakdown:     strVal(r.Breakdown),
					schema.ColValue:         strVal(r.Value),
					schema.ColUnblendedUSD:  {Kind: &datastorev1.Value_Float64Value{Float64Value: r.UnblendedUSD}},
					schema.ColAmortizedUSD:  {Kind: &datastorev1.Value_Float64Value{Float64Value: r.AmortizedUSD}},
					schema.ColExtractedAt:   {Kind: &datastorev1.Value_TimestampValue{TimestampValue: at}},
					schema.ColLayoutVersion: int64Val(schema.LayoutVersion),
				}},
			})
		}
		if _, err := ds.Data.Commit(ctx, &datastorev1.CommitDataRequest{Operations: ops}); err != nil {
			return fmt.Errorf("write %d cost rows: %w", len(ops), err)
		}
	}
	return nil
}

// CostWriter writes one payer org's cost rows with the guard's writer key.
type CostWriter struct {
	Client    *Client
	DatasetID string
}

// WriteCosts implements the guard's CostSink.
func (w *CostWriter) WriteCosts(ctx context.Context, rows []CostRow, extractedAt time.Time) error {
	return w.Client.WriteCosts(ctx, w.DatasetID, rows, extractedAt)
}
