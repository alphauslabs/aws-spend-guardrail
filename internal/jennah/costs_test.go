package jennah_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/alphauslabs/aws-spend-guardrail/internal/jennah"
	"github.com/alphauslabs/aws-spend-guardrail/internal/jennah/jennahtest"
	"github.com/alphauslabs/aws-spend-guardrail/schema"
	datastorev1 "github.com/alphauslabs/jennah-sdk-go/jennah/datastore/v1"
)

func costsInbox(t *testing.T) (*jennahtest.Server, *jennah.Client, string) {
	t.Helper()
	ctx := context.Background()
	f, c := jennahtest.Start(t)
	id := schema.InboxDatasetID("msp_a", "123456789012")
	if _, _, err := c.SDK().Datasets.Create(ctx, &datastorev1.CreateDatasetRequest{DatasetId: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SDK().Dataset(id).Schema.Declare(ctx, &datastorev1.DeclareTablesRequest{Tables: schema.InboxTables()}); err != nil {
		t.Fatal(err)
	}
	return f, c, id
}

// Re-extracting a day replaces its rows by key, with the new extracted_at,
// and leaves no duplicates (add-daily-cost-extract D3).
func TestWriteCostsUpsertsByKey(t *testing.T) {
	ctx := context.Background()
	f, c, id := costsInbox(t)
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	t1 := time.Date(2026, 12, 1, 0, 20, 0, 0, time.UTC)
	rows := []jennah.CostRow{
		{Day: day, Account: "111122223333", Breakdown: schema.BreakdownService, Value: "Amazon EC2", UnblendedUSD: 10, AmortizedUSD: 9},
		{Day: day, Account: "111122223333", Breakdown: schema.BreakdownRegion, Value: "us-east-1", UnblendedUSD: 10, AmortizedUSD: 9},
		{Day: day.AddDate(0, 0, -1), Account: "111122223333", Breakdown: schema.BreakdownService, Value: "Amazon EC2", UnblendedUSD: 8, AmortizedUSD: 8},
	}
	if err := c.WriteCosts(ctx, id, rows, t1); err != nil {
		t.Fatal(err)
	}
	t2 := t1.Add(24 * time.Hour)
	rows[0].UnblendedUSD = 12
	if err := c.WriteCosts(ctx, id, rows[:1], t2); err != nil {
		t.Fatal(err)
	}
	got := f.Rows(id, schema.DailyCostsTable)
	if len(got) != 3 {
		t.Fatalf("%d rows, want 3", len(got))
	}
	for _, r := range got {
		cols := r.GetColumns()
		if cols[schema.ColValue].GetStringValue() == "Amazon EC2" && cols[schema.ColDay].GetTimestampValue().AsTime().Equal(day) {
			if cols[schema.ColUnblendedUSD].GetFloat64Value() != 12 || !cols[schema.ColExtractedAt].GetTimestampValue().AsTime().Equal(t2) {
				t.Fatalf("re-extracted row: %v", cols)
			}
		}
	}
}

// More rows than one commit takes are written in batches.
func TestWriteCostsBatches(t *testing.T) {
	ctx := context.Background()
	f, c, id := costsInbox(t)
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	var rows []jennah.CostRow
	for i := 0; i < 1201; i++ {
		rows = append(rows, jennah.CostRow{Day: day, Account: fmt.Sprintf("%012d", i), Breakdown: schema.BreakdownService, Value: "Amazon S3", UnblendedUSD: 1, AmortizedUSD: 1})
	}
	before := f.Commits
	if err := c.WriteCosts(ctx, id, rows, day); err != nil {
		t.Fatal(err)
	}
	if n := f.Commits - before; n != 3 || len(f.Rows(id, schema.DailyCostsTable)) != 1201 {
		t.Fatalf("%d commits, %d rows", n, len(f.Rows(id, schema.DailyCostsTable)))
	}
}
