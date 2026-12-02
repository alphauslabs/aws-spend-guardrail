package guard

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alphauslabs/aws-spend-guardrail/internal/jennah"
)

// fakeCosts is Cost Explorer for the extract: one row per day per breakdown,
// daysPerPage days a page, nothing before oldest, and an error per breakdown.
type fakeCosts struct {
	daysPerPage int
	oldest      time.Time
	fail        map[string]error
	requests    int
}

func (f *fakeCosts) DailyCosts(_ context.Context, from, to time.Time, breakdown string, budget *int) ([]jennah.CostRow, time.Time, error) {
	if err := f.fail[breakdown]; err != nil {
		*budget--
		f.requests++
		return nil, from, err
	}
	if !f.oldest.IsZero() && from.Before(f.oldest) {
		*budget--
		f.requests++
		return nil, from, ErrNoCostHistory
	}
	days := int(to.Sub(from).Hours() / 24)
	pages := (days + f.daysPerPage - 1) / f.daysPerPage
	end := to
	if pages > *budget {
		pages = *budget
		end = from.AddDate(0, 0, max(pages*f.daysPerPage-1, 0)) // the last day read may be partial
	}
	*budget -= pages
	f.requests += pages
	var rows []jennah.CostRow
	for d := from; d.Before(end); d = d.AddDate(0, 0, 1) {
		rows = append(rows, jennah.CostRow{Day: d, Account: "111122223333", Breakdown: breakdown, Value: "x", UnblendedUSD: 1, AmortizedUSD: 1})
	}
	return rows, end, nil
}

// costSink records the days written.
type costSink struct {
	days map[time.Time]int
	err  error
}

func (s *costSink) WriteCosts(_ context.Context, rows []jennah.CostRow, _ time.Time) error {
	if s.err != nil {
		return s.err
	}
	for _, r := range rows {
		s.days[r.Day]++
	}
	return nil
}

// extractHarness has a config in force and the extract on, at 2026-11-20
// 00:20 UTC; yesterday is 11-19.
func extractHarness(t *testing.T) (*harness, *fakeCosts, *costSink) {
	h := newHarness(t)
	h.now = time.Date(2026, 11, 20, 0, 20, 0, 0, time.UTC)
	h.publish(doc("50000", "50000"))
	h.pull()
	f := &fakeCosts{daysPerPage: 31}
	s := &costSink{days: map[time.Time]int{}}
	h.g.S.ExportDailyCosts = true
	h.g.Costs, h.g.CostSink = f, s
	return h, f, s
}

func (h *harness) extractProgress() extractProgress {
	var p extractProgress
	_, _ = h.state.Meta(context.Background(), metaCostExtract, &p)
	return p
}

func ymd(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

func TestExtractOffByDefault(t *testing.T) {
	h, f, s := extractHarness(t)
	h.g.S.ExportDailyCosts = false
	h.pull()
	h.daily()
	if f.requests != 0 || len(s.days) != 0 {
		t.Fatalf("extract ran while off: %d requests, %d days", f.requests, len(s.days))
	}
	if st := h.g.extractStatus(context.Background()); st["enabled"] != false {
		t.Fatalf("heartbeat %v", st)
	}
}

// The first run extracts the last 14 days, then backfills month by month on
// the runs that follow until it reaches 12 months back, and then makes no
// requests outside the daily run.
func TestExtractFirstRunAndBackfill(t *testing.T) {
	h, f, s := extractHarness(t)
	h.pull()
	p := h.extractProgress()
	if !p.Through.Equal(ymd(2026, 11, 19)) || s.days[ymd(2026, 11, 6)] != 3 || s.days[ymd(2026, 11, 19)] != 3 {
		t.Fatalf("first window: through %v, days %v", p.Through, s.days)
	}
	if !p.BackfillStart.Equal(ymd(2025, 11, 1)) {
		t.Fatalf("backfill start %v", p.BackfillStart)
	}
	for i := 0; i < 20 && !h.extractProgress().BackfillDone; i++ {
		h.now = h.now.Add(5 * time.Minute)
		before := f.requests
		h.pull()
		if n := f.requests - before; n > ExtractOtherRequests {
			t.Fatalf("pull made %d requests", n)
		}
	}
	p = h.extractProgress()
	if !p.BackfillDone || !p.BackfillFrom.Equal(ymd(2025, 11, 1)) || s.days[ymd(2025, 11, 1)] != 3 || s.days[ymd(2026, 5, 15)] != 3 {
		t.Fatalf("backfill: %+v", p)
	}
	before := f.requests
	h.now = h.now.Add(5 * time.Minute)
	h.pull()
	if f.requests != before {
		t.Fatal("requests on a pull with nothing left")
	}
}

// The daily run re-extracts the last 14 days; in the first 5 days of a month
// it also re-extracts the previous month.
func TestExtractDailyWindows(t *testing.T) {
	h, _, s := extractHarness(t)
	h.g.Costs.(*fakeCosts).oldest = ymd(2026, 11, 1) // keep the backfill short
	h.pull()
	for !h.extractProgress().BackfillDone {
		h.pull()
	}
	h.now = time.Date(2026, 11, 25, 0, 20, 0, 0, time.UTC)
	h.daily()
	if s.days[ymd(2026, 11, 11)] != 6 || s.days[ymd(2026, 11, 24)] != 3 || s.days[ymd(2026, 11, 10)] != 3 {
		t.Fatalf("daily window: %v", s.days)
	}
	h.now = time.Date(2026, 12, 3, 0, 20, 0, 0, time.UTC)
	h.daily()
	if s.days[ymd(2026, 11, 1)] != 6 || s.days[ymd(2026, 12, 2)] != 3 {
		t.Fatalf("previous month in days 1 to 5: 11-01 %d, 12-02 %d", s.days[ymd(2026, 11, 1)], s.days[ymd(2026, 12, 2)])
	}
}

// After a gap (the extract was off or failing), the daily run starts at the
// day after the last one written, so no day is skipped.
func TestExtractCoversAGap(t *testing.T) {
	h, f, s := extractHarness(t)
	f.oldest = ymd(2026, 11, 1)
	h.pull()
	for !h.extractProgress().BackfillDone {
		h.pull()
	}
	h.now = time.Date(2026, 12, 25, 0, 20, 0, 0, time.UTC)
	h.daily()
	p := h.extractProgress()
	if !p.Through.Equal(ymd(2026, 12, 24)) || s.days[ymd(2026, 11, 20)] != 3 || s.days[ymd(2026, 12, 1)] != 3 {
		t.Fatalf("gap: through %v, 11-20 %d, 12-01 %d", p.Through, s.days[ymd(2026, 11, 20)], s.days[ymd(2026, 12, 1)])
	}
}

// A backfill that fails part way resumes at the first day not written, and a
// Cost Explorer refusal for older data ends it.
func TestExtractBackfillResumesAndStops(t *testing.T) {
	h, f, s := extractHarness(t)
	f.oldest = ymd(2026, 8, 1)
	h.pull()
	before := h.extractProgress()
	f.fail = map[string]error{"region": errors.New("throttled")}
	h.pull()
	if after := h.extractProgress(); !after.BackfillFrom.Equal(before.BackfillFrom) || after.BackfillDone {
		t.Fatalf("a failed run moved the backfill: %v -> %v", before.BackfillFrom, after.BackfillFrom)
	}
	f.fail = nil
	for i := 0; i < 10 && !h.extractProgress().BackfillDone; i++ {
		h.pull()
	}
	p := h.extractProgress()
	if !p.BackfillDone || !p.BackfillFrom.Equal(ymd(2026, 8, 1)) || s.days[ymd(2026, 8, 1)] != 3 {
		t.Fatalf("backfill after a failure: %+v", p)
	}
	if s.days[ymd(2026, 7, 31)] != 0 {
		t.Fatal("wrote days Cost Explorer refused")
	}
}

// A run's caps hold even when windows need many pages; a capped window
// continues on the next run without skipping days.
func TestExtractCaps(t *testing.T) {
	h, f, s := extractHarness(t)
	f.daysPerPage = 1
	f.oldest = ymd(2026, 11, 6)
	before := f.requests
	h.daily()
	if n := f.requests - before; n > ExtractDailyRequests {
		t.Fatalf("daily run made %d requests", n)
	}
	for i := 0; i < 10; i++ {
		before = f.requests
		h.pull()
		if n := f.requests - before; n > ExtractOtherRequests {
			t.Fatalf("pull made %d requests", n)
		}
	}
	for d := ymd(2026, 11, 6); d.Before(ymd(2026, 11, 20)); d = d.AddDate(0, 0, 1) {
		if s.days[d] < 3 {
			t.Fatalf("day %v written %d times", d, s.days[d])
		}
	}
}

// A Cost Explorer or Jennah failure leaves the run's other work and its result
// as they were, and the days are extracted on a later run.
func TestExtractFailureNeverFailsTheRun(t *testing.T) {
	h, f, s := extractHarness(t)
	f.oldest = ymd(2026, 11, 1)
	s.err = errors.New("jennah unavailable")
	h.publish(doc("40000", "50000"))
	h.pull() // fails the test if Pull returns an error
	if h.ceiling(bX) != 40000 {
		t.Fatal("reconcile didn't run")
	}
	h.daily()
	if len(s.days) != 0 || !h.extractProgress().Through.IsZero() {
		t.Fatal("progress moved on a failed write")
	}
	s.err = nil
	f.fail = map[string]error{"service": errors.New("cost explorer down")}
	h.daily()
	f.fail = nil
	h.pull()
	if p := h.extractProgress(); !p.Through.Equal(ymd(2026, 11, 19)) {
		t.Fatalf("not caught up: %+v", p)
	}
}

// When the extract has been more than 3 days behind, the guard alerts once.
func TestExtractBehindAlertsOnce(t *testing.T) {
	h, f, _ := extractHarness(t)
	f.fail = map[string]error{"service": errors.New("cost explorer down")}
	for i := 0; i < 6; i++ {
		h.daily()
		h.now = h.now.Add(24 * time.Hour)
	}
	if n := alertCount(h, "daily cost extract behind"); n != 1 {
		t.Fatalf("%d behind alerts", n)
	}
}

func TestExtractHeartbeatField(t *testing.T) {
	h, f, _ := extractHarness(t)
	f.oldest = ymd(2026, 8, 1)
	h.pull()
	st := h.g.extractStatus(context.Background())
	if st["enabled"] != true || st["through"] != "2026-11-19" || st["backfill_done"] != false || st["backfill_from"] != "2026-10-01" {
		t.Fatalf("in progress: %v", st)
	}
	for !h.extractProgress().BackfillDone {
		h.pull()
	}
	st = h.g.extractStatus(context.Background())
	if st["backfill_done"] != true || st["backfill_from"] != "2026-08-01" {
		t.Fatalf("done: %v", st)
	}
	h.daily()
	_, d := lastEvent(h, "heartbeat")
	if ce, ok := d["cost_extract"].(map[string]any); !ok || ce["through"] != "2026-11-19" {
		t.Fatalf("heartbeat cost_extract %v", d["cost_extract"])
	}
}

// A guard with only the earlier extract's progress (for daily_costs) starts
// the extract again into account_daily_costs: the last 14 days first, then
// the backfill (rekey-daily-costs D3).
func TestExtractStartsAgainForTheNewTable(t *testing.T) {
	h, _, s := extractHarness(t)
	old := extractProgress{Through: ymd(2026, 11, 19), BackfillDone: true, BackfillStart: ymd(2025, 11, 1), BackfillFrom: ymd(2025, 11, 1), EnabledAt: ymd(2026, 11, 1)}
	if err := h.state.SetMeta(context.Background(), "cost_extract", old); err != nil {
		t.Fatal(err)
	}
	h.pull()
	p := h.extractProgress()
	if !p.EnabledAt.Equal(h.now) || p.BackfillDone || s.days[ymd(2026, 11, 6)] != 3 || s.days[ymd(2026, 11, 19)] != 3 {
		t.Fatalf("not started again: %+v", p)
	}
}
