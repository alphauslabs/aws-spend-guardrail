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
)

// Setup adds the daily_costs table to an inbox from before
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
	if strings.Join(names, ",") != "daily_costs,events" {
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
