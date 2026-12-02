package guard

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/alphauslabs/aws-spend-guardrail/internal/jennah"
	"github.com/alphauslabs/aws-spend-guardrail/schema"
)

// The daily cost extract (add-daily-cost-extract): each account's daily cost by
// service, region, and record type, from Cost Explorer to the inbox's
// account_daily_costs table. Opt-in by the stack's ExportDailyCosts parameter (D1),
// never on the freeze path (D6).

// CostSource reads daily cost from Cost Explorer for one breakdown. Each page
// it reads takes one from budget; it stops when budget reaches zero. It returns
// the rows of every day it read in full, and end, the day after the last of
// them (from when none was). Every call is billed.
type CostSource interface {
	DailyCosts(ctx context.Context, from, to time.Time, breakdown string, budget *int) (rows []jennah.CostRow, end time.Time, err error)
}

// CostSink writes extracted rows to the inbox, all with one extracted time.
type CostSink interface {
	WriteCosts(ctx context.Context, rows []jennah.CostRow, extractedAt time.Time) error
}

// ErrNoCostHistory marks a Cost Explorer refusal for days older than the data
// it keeps, which ends a backfill.
var ErrNoCostHistory = errors.New("cost explorer has no data that old")

// Request caps per run, counting every page (D5).
const (
	ExtractDailyRequests = 30
	ExtractOtherRequests = 10
	// ExtractRecentDays is how many complete days each daily run extracts
	// again, since Cost Explorer's figures settle over several days.
	ExtractRecentDays = 14
	// ExtractBackfillMonths is how far back the first backfill reaches.
	ExtractBackfillMonths = 12
	// ExtractBehindAfter is how far behind yesterday the extract may fall
	// before the guard alerts once.
	ExtractBehindAfter = 3 * 24 * time.Hour
)

const (
	// The progress of the extract into account_daily_costs; the earlier
	// "cost_extract" item, for daily_costs, is no longer read
	// (rekey-daily-costs D3), so the extract starts again.
	metaCostExtract       = "cost_extract.account_daily_costs"
	reportedExtractBehind = "cost_extract_behind"
)

// extractProgress is the extract's state, kept as a Meta item apart from State
// (it is written on runs that don't save State).
type extractProgress struct {
	// Through is the latest day fully written. Zero before the first.
	Through time.Time `json:"through,omitempty"`
	// RefreshFrom and RefreshTo bound the days still to extract (again), both
	// inclusive. A zero RefreshFrom means none.
	RefreshFrom time.Time `json:"refresh_from,omitempty"`
	RefreshTo   time.Time `json:"refresh_to,omitempty"`
	// BackfillStart is the oldest day the backfill reaches for. BackfillFrom is
	// the earliest day of the run of fully written days that reaches up to
	// the first refresh window.
	BackfillStart time.Time `json:"backfill_start,omitempty"`
	BackfillFrom  time.Time `json:"backfill_from,omitempty"`
	BackfillDone  bool      `json:"backfill_done,omitempty"`
	// ChunkStart and ChunkDone track the backfill's current month: days from
	// ChunkStart up to (not including) ChunkDone are written.
	ChunkStart time.Time `json:"chunk_start,omitempty"`
	ChunkDone  time.Time `json:"chunk_done,omitempty"`
	// EnabledAt is the first run with the extract on.
	EnabledAt time.Time `json:"enabled_at,omitempty"`
}

var extractBreakdowns = []string{schema.BreakdownService, schema.BreakdownRegion, schema.BreakdownRecordType}

func utcDay(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func monthStart(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// ExtractCosts runs the extract's work for this run: on the daily run, the
// last ExtractRecentDays days (and the previous month in the first 5 days of a
// month); on any run, unfinished refresh days and the backfill, within the
// run's request cap. It is a no-op when the extract is off. Its error is for
// the log only: callers never fail their run on it (D6).
func (g *Guard) ExtractCosts(ctx context.Context, daily bool) error {
	if !g.S.ExportDailyCosts || g.Costs == nil || g.CostSink == nil {
		return nil
	}
	var p extractProgress
	if _, err := g.State.Meta(ctx, metaCostExtract, &p); err != nil {
		return fmt.Errorf("read extract progress: %w", err)
	}
	now := g.now()
	today := utcDay(now)
	yesterday := today.AddDate(0, 0, -1)
	recent := today.AddDate(0, 0, -ExtractRecentDays)
	first := p.EnabledAt.IsZero()
	if first {
		p.EnabledAt = now
		p.BackfillStart = monthStart(recent.AddDate(0, -ExtractBackfillMonths, 0))
		p.BackfillFrom = recent
	}
	if daily || first {
		start := recent
		if now.UTC().Day() <= 5 {
			if prev := monthStart(today).AddDate(0, -1, 0); prev.Before(start) {
				start = prev
			}
		}
		if !p.Through.IsZero() && p.Through.AddDate(0, 0, 1).Before(start) {
			start = p.Through.AddDate(0, 0, 1) // the guard was off: cover the gap
		}
		if start.Before(p.BackfillFrom) {
			start = p.BackfillFrom
		}
		if p.RefreshFrom.IsZero() || start.Before(p.RefreshFrom) {
			p.RefreshFrom = start
		}
		p.RefreshTo = yesterday
	}
	if p.RefreshFrom.IsZero() && p.BackfillDone {
		return nil // nothing to do outside the daily run
	}
	budget := ExtractOtherRequests
	if daily {
		budget = ExtractDailyRequests
	}
	var errs []error
	if !p.RefreshFrom.IsZero() && !p.RefreshFrom.After(p.RefreshTo) {
		end, err := g.extractWindow(ctx, p.RefreshFrom, p.RefreshTo.AddDate(0, 0, 1), &budget)
		if err != nil {
			errs = append(errs, err)
		}
		if end.After(p.RefreshFrom) {
			if last := end.AddDate(0, 0, -1); last.After(p.Through) {
				p.Through = last
			}
			p.RefreshFrom = end
		}
	}
	if p.RefreshFrom.After(p.RefreshTo) {
		p.RefreshFrom, p.RefreshTo = time.Time{}, time.Time{}
	}
	for !p.BackfillDone && budget > 0 && len(errs) == 0 {
		if !p.BackfillFrom.After(p.BackfillStart) {
			p.BackfillDone = true
			break
		}
		if p.ChunkStart.IsZero() {
			p.ChunkStart = monthStart(p.BackfillFrom.AddDate(0, 0, -1))
			if p.ChunkStart.Before(p.BackfillStart) {
				p.ChunkStart = p.BackfillStart
			}
			p.ChunkDone = p.ChunkStart
		}
		end, err := g.extractWindow(ctx, p.ChunkDone, p.BackfillFrom, &budget)
		if errors.Is(err, ErrNoCostHistory) {
			// Cost Explorer keeps no data this old: the backfill is as far as it goes.
			log.Printf("cost extract: backfill stops before %s: %v", p.BackfillFrom.Format(time.DateOnly), err)
			p.BackfillDone, p.ChunkStart, p.ChunkDone = true, time.Time{}, time.Time{}
			break
		}
		if err != nil {
			errs = append(errs, err)
		}
		if end.After(p.ChunkDone) {
			p.ChunkDone = end
		}
		if !p.ChunkDone.Before(p.BackfillFrom) {
			p.BackfillFrom, p.ChunkStart, p.ChunkDone = p.ChunkStart, time.Time{}, time.Time{}
			continue
		}
		break // cut by the cap: the chunk continues on the next run
	}
	g.extractBehind(ctx, &p, yesterday)
	if err := g.State.SetMeta(ctx, metaCostExtract, p); err != nil {
		errs = append(errs, fmt.Errorf("save extract progress: %w", err))
	}
	return errors.Join(errs...)
}

// extractWindow extracts the days from from up to (not including) to, by each
// breakdown, writes the days every breakdown read in full, and returns the day
// after the last of them. Each breakdown gets a share of the run's budget, so
// one breakdown can't use it all.
func (g *Guard) extractWindow(ctx context.Context, from, to time.Time, budget *int) (time.Time, error) {
	end := to
	var rows []jennah.CostRow
	for i, b := range extractBreakdowns {
		share := *budget / (len(extractBreakdowns) - i)
		if share < 1 {
			return from, nil // no budget left for every breakdown
		}
		left := share
		got, bEnd, err := g.Costs.DailyCosts(ctx, from, to, b, &left)
		*budget -= share - left
		if err != nil {
			return from, fmt.Errorf("cost explorer %s %s to %s: %w", b, from.Format(time.DateOnly), to.Format(time.DateOnly), err)
		}
		if bEnd.Before(end) {
			end = bEnd
		}
		rows = append(rows, got...)
	}
	if !end.After(from) {
		return from, nil
	}
	keep := rows[:0]
	for _, r := range rows {
		if r.Day.Before(end) {
			keep = append(keep, r)
		}
	}
	if err := g.CostSink.WriteCosts(ctx, keep, g.now()); err != nil {
		return from, err
	}
	return end, nil
}

// extractBehind alerts once when the extract has fallen more than
// ExtractBehindAfter behind yesterday, and resets once it catches up.
func (g *Guard) extractBehind(ctx context.Context, p *extractProgress, yesterday time.Time) {
	reported, err := g.State.Reported(ctx, reportedExtractBehind)
	if err != nil {
		return
	}
	_, alerted := reported["extract"]
	ref := p.Through
	if ref.IsZero() {
		ref = utcDay(p.EnabledAt)
	}
	behind := yesterday.Sub(ref) > ExtractBehindAfter && g.now().Sub(p.EnabledAt) > ExtractBehindAfter
	switch {
	case behind && !alerted:
		through := "no day yet"
		if !p.Through.IsZero() {
			through = p.Through.Format(time.DateOnly)
		}
		g.alert(ctx, "guardrail: daily cost extract behind", fmt.Sprintf(
			"The daily cost extract to Jennah has written days through %s only, more than 3 days behind. Budgets and freezes are not affected. The guard keeps retrying on its runs; check its log for Cost Explorer or Jennah errors.", through))
		_ = g.State.MarkReported(ctx, reportedExtractBehind, "extract", g.now())
	case !behind && alerted:
		_ = g.State.ClearReported(ctx, reportedExtractBehind, "extract")
	}
}

// extractStatus is the heartbeat's cost_extract field (D7).
func (g *Guard) extractStatus(ctx context.Context) map[string]any {
	if !g.S.ExportDailyCosts {
		return map[string]any{"enabled": false}
	}
	var p extractProgress
	if ok, err := g.State.Meta(ctx, metaCostExtract, &p); err != nil || !ok {
		return map[string]any{"enabled": true}
	}
	out := map[string]any{"enabled": true, "backfill_done": p.BackfillDone}
	if !p.Through.IsZero() {
		out["through"] = p.Through.Format(time.DateOnly)
	}
	if !p.BackfillFrom.IsZero() {
		out["backfill_from"] = p.BackfillFrom.Format(time.DateOnly)
	}
	return out
}

// extractAfter runs the extract at the end of a run and only logs its error,
// so the run's own result is unchanged (D6).
func (g *Guard) extractAfter(ctx context.Context, daily bool) {
	if err := g.ExtractCosts(ctx, daily); err != nil {
		log.Printf("cost extract incomplete, retried on the next run: %v", err)
	}
}
