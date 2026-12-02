package cli

import (
	"context"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/alphauslabs/aws-spend-guardrail/internal/jennah"
	"github.com/alphauslabs/aws-spend-guardrail/schema"
	datastorev1 "github.com/alphauslabs/jennah-sdk-go/jennah/datastore/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Setup adds the account_daily_costs table to an inbox from before
// add-daily-cost-extract, leaving its events table and rows as they were, and
// a second run changes nothing.
func TestSetupAddsDailyCostsToAnExistingInbox(t *testing.T) {
	ctx := context.Background()
	c, f, out, _ := newCLI(t)
	inbox := schema.InboxDatasetID(c.MSP, c.Payer)
	if _, _, err := c.J.SDK().Datasets.Create(ctx, &datastorev1.CreateDatasetRequest{DatasetId: inbox}); err != nil {
		t.Fatal(err)
	}
	events := schema.InboxTables()[0]
	if events.GetName() != schema.EventsTable {
		t.Fatalf("first inbox table is %s", events.GetName())
	}
	if _, err := c.J.SDK().Dataset(inbox).Schema.Declare(ctx, &datastorev1.DeclareTablesRequest{Tables: []*datastorev1.TableDeclaration{events}}); err != nil {
		t.Fatal(err)
	}
	if err := c.J.CommitEvent(ctx, inbox, jennah.Event{ID: "e1", OccurredAt: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), Kind: schema.KindHeartbeat, GuardVersion: "v0"}); err != nil {
		t.Fatal(err)
	}

	if err := c.Setup(ctx); err != nil {
		t.Fatal(err)
	}
	sch, err := c.J.SDK().Dataset(inbox).Schema.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tbl := range sch.GetTables() {
		names = append(names, tbl.GetName())
	}
	sort.Strings(names) // the fake lists tables in map order
	if strings.Join(names, ",") != "account_daily_costs,events" {
		t.Fatalf("inbox tables %v", names)
	}
	if rows := f.Rows(inbox, schema.EventsTable); len(rows) != 1 {
		t.Fatalf("events rows changed: %d", len(rows))
	}
	if strings.Contains(out.String(), "removed") {
		t.Fatalf("setup warned of removals:\n%s", out)
	}

	declares := f.Declares
	out.Reset()
	if err := c.Setup(ctx); err != nil {
		t.Fatal(err)
	}
	if f.Declares != declares || !strings.Contains(out.String(), "nothing changed") {
		t.Fatalf("second run changed something:\n%s", out)
	}
}

// An inbox that has the earlier, day-first daily_costs table keeps it and its
// rows as they are; setup adds account_daily_costs, and a second run changes
// nothing (rekey-daily-costs D4).
func TestSetupLeavesTheEarlierDailyCostsTable(t *testing.T) {
	ctx := context.Background()
	c, f, out, _ := newCLI(t)
	inbox := schema.InboxDatasetID(c.MSP, c.Payer)
	if _, _, err := c.J.SDK().Datasets.Create(ctx, &datastorev1.CreateDatasetRequest{DatasetId: inbox}); err != nil {
		t.Fatal(err)
	}
	old := proto.Clone(schema.InboxTables()[1]).(*datastorev1.TableDeclaration)
	old.Name = "daily_costs"
	old.PrimaryKey = []string{schema.ColDay, schema.ColAccountID, schema.ColBreakdown, schema.ColValue}
	if _, err := c.J.SDK().Dataset(inbox).Schema.Declare(ctx, &datastorev1.DeclareTablesRequest{Tables: []*datastorev1.TableDeclaration{schema.InboxTables()[0], old}}); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	if _, err := c.J.SDK().Dataset(inbox).Data.Commit(ctx, &datastorev1.CommitDataRequest{Operations: []*datastorev1.RowOperation{{
		Table: "daily_costs", Type: datastorev1.OperationType_OPERATION_TYPE_UPSERT,
		Row: &datastorev1.Row{Columns: map[string]*datastorev1.Value{
			schema.ColDay:       {Kind: &datastorev1.Value_TimestampValue{TimestampValue: timestamppb.New(day)}},
			schema.ColAccountID: {Kind: &datastorev1.Value_StringValue{StringValue: "111122223333"}},
			schema.ColBreakdown: {Kind: &datastorev1.Value_StringValue{StringValue: "service"}},
			schema.ColValue:     {Kind: &datastorev1.Value_StringValue{StringValue: "Amazon S3"}},
		}},
	}}}); err != nil {
		t.Fatal(err)
	}

	if err := c.Setup(ctx); err != nil {
		t.Fatal(err)
	}
	sch, err := c.J.SDK().Dataset(inbox).Schema.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]string{}
	for _, tbl := range sch.GetTables() {
		keys[tbl.GetName()] = strings.Join(tbl.GetPrimaryKey(), ",")
	}
	if keys["daily_costs"] != "day,account_id,breakdown,value" || keys["account_daily_costs"] != "account_id,day,breakdown,value" || len(keys) != 3 {
		t.Fatalf("tables %v", keys)
	}
	if rows := f.Rows(inbox, "daily_costs"); len(rows) != 1 {
		t.Fatalf("daily_costs rows changed: %d", len(rows))
	}
	declares := f.Declares
	out.Reset()
	if err := c.Setup(ctx); err != nil {
		t.Fatal(err)
	}
	if f.Declares != declares || !strings.Contains(out.String(), "nothing changed") {
		t.Fatalf("second run changed something:\n%s", out)
	}
}
