// Package cli implements the guardrail command's subcommands against a Jennah
// client, so they are tested without a real Jennah.
package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/alphauslabs/aws-spend-guardrail/config"
	"github.com/alphauslabs/aws-spend-guardrail/internal/jennah"
	"github.com/alphauslabs/aws-spend-guardrail/schema"
	sdk "github.com/alphauslabs/jennah-sdk-go"
	datastorev1 "github.com/alphauslabs/jennah-sdk-go/jennah/datastore/v1"
)

// CLI holds what every subcommand needs.
type CLI struct {
	J      *jennah.Client
	MSP    string
	Payer  string    // the payer account this config and its guard belong to
	Out    io.Writer // documents and results
	Status io.Writer // status lines, kept apart so pulled documents stay clean
	Now    func() time.Time
}

// check validates the MSP id and payer account.
func (c *CLI) check() error {
	if err := schema.ValidateMSPID(c.MSP); err != nil {
		return err
	}
	return schema.ValidatePayer(c.Payer)
}

func (c *CLI) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Setup creates an MSP's datasets and declares their tables. Running it again
// changes nothing.
func (c *CLI) Setup(ctx context.Context) error {
	if err := c.check(); err != nil {
		return err
	}
	changed := false
	for _, d := range []struct {
		id     string
		tables []*datastorev1.TableDeclaration
	}{
		{schema.ConfigDatasetID(c.MSP, c.Payer), schema.ConfigTables()},
		{schema.InboxDatasetID(c.MSP, c.Payer), schema.InboxTables()},
		// Shared by every payer org of the enterprise: created by the first
		// setup, left as it is by later ones.
		{schema.PricesDatasetID, schema.PricesTables()},
	} {
		_, _, err := c.J.SDK().Datasets.Create(ctx, &datastorev1.CreateDatasetRequest{DatasetId: d.id, DisplayName: "aws-spend-guardrail " + d.id})
		switch {
		case err == nil:
			changed = true
			fmt.Fprintf(c.Out, "created dataset %s\n", d.id)
		case sdk.IsAlreadyCommitted(err):
			fmt.Fprintf(c.Out, "dataset %s exists\n", d.id)
		default:
			return fmt.Errorf("create dataset %s: %w", d.id, err)
		}
		ds := c.J.SDK().Dataset(d.id)
		have, err := ds.Schema.Get(ctx)
		if err != nil {
			return fmt.Errorf("read schema of %s: %w", d.id, err)
		}
		if needsDeclare(have, d.tables) {
			for _, line := range removalWarnings(have, d.tables) {
				fmt.Fprintf(c.Out, "%s: %s\n", d.id, line)
			}
			resp, err := ds.Schema.Declare(ctx, &datastorev1.DeclareTablesRequest{Tables: d.tables})
			if err != nil {
				return fmt.Errorf("declare tables in %s: %w", d.id, err)
			}
			changed = true
			fmt.Fprintf(c.Out, "declared tables in %s (layout version %d)\n", d.id, schema.LayoutVersion)
			existed := map[string]bool{}
			for _, t := range have.GetTables() {
				existed[t.GetName()] = true
			}
			for _, ts := range resp.GetTables() {
				rc := ts.GetRetentionChange()
				if rc == nil || !existed[ts.GetName()] {
					continue // a new table has no rows to remove
				}
				msg := fmt.Sprintf("%s: retention %s -> %s", ts.GetName(), retentionLabel(rc.GetFrom()), retentionLabel(rc.GetTo()))
				if rc.GetRemovesRows() {
					msg += fmt.Sprintf("; rows older than %d days are being removed", rc.GetTo().GetDays())
				}
				if ts.GetStatus() == datastorev1.SchemaStatus_SCHEMA_STATUS_PENDING {
					msg += " (still applying; run setup again later to confirm)"
				}
				fmt.Fprintf(c.Out, "  %s\n", msg)
			}
		}
	}
	if !changed {
		fmt.Fprintln(c.Out, "nothing changed")
	}
	fmt.Fprintln(c.Out, "\nGuard credentials (store each in the payer account's Secrets Manager):")
	for _, n := range schema.GuardCredentials(c.MSP, c.Payer) {
		fmt.Fprintf(c.Out, "  %-6s dataset selectors %s, permissions %s\n", n.Name, strings.Join(n.DatasetIDs, ","), strings.Join(n.Permissions, ", "))
	}
	p := schema.PricePublisherCredential()
	fmt.Fprintf(c.Out, "Price publisher credential, only for the one payer org whose stack sets PublishSharedPrices:\n  %-6s dataset selectors %s, permissions %s\n",
		p.Name, strings.Join(p.DatasetIDs, ","), strings.Join(p.Permissions, ", "))
	fmt.Fprintf(c.Out, "Operators need dataset selector %s for this payer org, or %s for every payer org of the MSP.\n",
		schema.PayerSelector(c.MSP, c.Payer), schema.MSPSelector(c.MSP))
	return nil
}

// needsDeclare reports whether any wanted table is missing a column, or has a
// retention other than the declared one. A declaration without a retention
// leaves the table's retention alone, so it is never a reason to re-declare.
func needsDeclare(have *datastorev1.GetSchemaResponse, want []*datastorev1.TableDeclaration) bool {
	if !hasTables(have, want) {
		return true
	}
	for _, t := range want {
		if t.GetRetention() != nil && !sameRetention(retentionOf(have, t.GetName()), t.GetRetention()) {
			return true
		}
	}
	return false
}

// removalWarnings says, before declaring, which existing tables will have rows
// removed: those getting a retention, or a shorter one.
func removalWarnings(have *datastorev1.GetSchemaResponse, want []*datastorev1.TableDeclaration) []string {
	exists := map[string]bool{}
	for _, t := range have.GetTables() {
		exists[t.GetName()] = true
	}
	var out []string
	for _, t := range want {
		r, cur := t.GetRetention(), retentionOf(have, t.GetName())
		if !exists[t.GetName()] || r == nil || r.GetDays() == 0 || sameRetention(cur, r) {
			continue
		}
		if cur == nil || r.GetDays() < cur.GetDays() {
			out = append(out, fmt.Sprintf("%s: rows whose %s is older than %d days will be removed", t.GetName(), r.GetColumn(), r.GetDays()))
		}
	}
	return out
}

func retentionOf(have *datastorev1.GetSchemaResponse, table string) *datastorev1.RowRetention {
	for _, t := range have.GetTables() {
		if t.GetName() == table {
			return t.GetRetention()
		}
	}
	return nil
}

func sameRetention(a, b *datastorev1.RowRetention) bool {
	return a.GetColumn() == b.GetColumn() && a.GetDays() == b.GetDays()
}

func retentionLabel(r *datastorev1.RowRetention) string {
	if r == nil || r.GetDays() == 0 {
		return "none"
	}
	return fmt.Sprintf("%s, %d days", r.GetColumn(), r.GetDays())
}

func hasTables(have *datastorev1.GetSchemaResponse, want []*datastorev1.TableDeclaration) bool {
	cols := map[string]map[string]bool{}
	for _, t := range have.GetTables() {
		cols[t.GetName()] = map[string]bool{}
		for _, c := range t.GetColumns() {
			cols[t.GetName()][c.GetName()] = true
		}
	}
	for _, t := range want {
		for _, c := range t.GetColumns() {
			if !cols[t.GetName()][c.GetName()] {
				return false
			}
		}
	}
	return true
}

// Pull writes a config version's document. Version 0 means the newest. The
// applied and pending status goes to Status, never into the document.
func (c *CLI) Pull(ctx context.Context, version int64) error {
	if err := c.check(); err != nil {
		return err
	}
	ds := schema.ConfigDatasetID(c.MSP, c.Payer)
	var v *jennah.Version
	var err error
	if version == 0 {
		v, err = c.J.LatestVersion(ctx, ds)
	} else {
		v, err = c.J.GetVersion(ctx, ds, version)
	}
	if err != nil {
		return err
	}
	if v == nil {
		if version == 0 {
			return errors.New("no config version has been published yet")
		}
		return fmt.Errorf("config version %d does not exist", version)
	}
	if _, err := c.Out.Write(append(pretty(v.Document), '\n')); err != nil {
		return err
	}
	applied, err := c.appliedVersion(ctx)
	if err != nil {
		fmt.Fprintf(c.Status, "version %d (could not read which version is applied: %v)\n", v.Number, err)
		return nil
	}
	latest, _ := c.J.LatestVersion(ctx, ds)
	switch {
	case applied == 0:
		fmt.Fprintf(c.Status, "version %d; the guard has not applied any version yet\n", v.Number)
	case latest != nil && latest.Number > applied:
		fmt.Fprintf(c.Status, "version %d; version %d is applied, version %d is pending\n", v.Number, applied, latest.Number)
	default:
		fmt.Fprintf(c.Status, "version %d; version %d is applied\n", v.Number, applied)
	}
	return nil
}

func (c *CLI) appliedVersion(ctx context.Context) (int64, error) {
	e, err := c.J.LatestEvent(ctx, schema.InboxDatasetID(c.MSP, c.Payer), schema.KindConfigApplied)
	if err != nil || e == nil {
		return 0, err
	}
	return e.ConfigVersion, nil
}

func pretty(raw []byte) []byte {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return raw
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return raw
	}
	return b
}

// Validate checks a document and prints every problem.
func (c *CLI) Validate(raw []byte, payer string) error {
	if _, err := config.Parse(raw, config.Options{PayerAccountID: payer}); err != nil {
		return err
	}
	fmt.Fprintln(c.Out, "valid")
	return nil
}

// Diff shows how a document differs from the applied version, each change
// classified as tightening or loosening.
func (c *CLI) Diff(ctx context.Context, raw []byte) error {
	_, _, err := c.diff(ctx, raw)
	return err
}

func (c *CLI) diff(ctx context.Context, raw []byte) (*config.Document, []config.Change, error) {
	if err := c.check(); err != nil {
		return nil, nil, err
	}
	baseResolved, compared, err := c.baseline(ctx)
	if err != nil {
		return nil, nil, err
	}
	doc, err := config.Parse(raw, config.Options{PayerAccountID: c.Payer})
	if err != nil {
		return nil, nil, err
	}
	changes := config.Diff(baseResolved, doc.Resolve())
	defer c.noteDryRunBlocked(doc.Resolve())
	fmt.Fprintf(c.Out, "compared with: %s\n", compared)
	if len(changes) == 0 {
		fmt.Fprintln(c.Out, "no differences")
		return doc, nil, nil
	}
	for _, ch := range changes {
		fmt.Fprintf(c.Out, "  %s\n", ch)
	}
	if config.HasLoosening(changes) {
		fmt.Fprintln(c.Out, "This version loosens protection: its tightening parts apply at once, the rest after approval and the delay.")
	} else {
		fmt.Fprintln(c.Out, "This version only tightens: it applies on the guard's next pull.")
	}
	return doc, changes, nil
}

// baseline is what the guard compares a new version with once it has read the
// newest published version (fix-diff-baseline D1): the applied version A, or
// the newest version N when it only tightens A, or their stricter merge while
// N's loosening waits. It also returns how to say so (D2).
func (c *CLI) baseline(ctx context.Context) (*config.Resolved, string, error) {
	ds := schema.ConfigDatasetID(c.MSP, c.Payer)
	newest, err := c.J.LatestVersion(ctx, ds)
	if err != nil {
		return nil, "", err
	}
	if newest == nil {
		return nil, "nothing published yet", nil
	}
	parse := func(v *jennah.Version) *config.Resolved {
		doc, err := config.Parse(v.Document, config.Options{PayerAccountID: c.Payer})
		if err != nil {
			return nil
		}
		return doc.Resolve()
	}
	applied, err := c.appliedVersion(ctx)
	if err != nil || applied == 0 {
		return parse(newest), fmt.Sprintf("version %d (no applied version reported yet)", newest.Number), nil
	}
	n := parse(newest)
	if newest.Number <= applied || n == nil {
		// The newest is the applied version, or one the guard rejects.
		av := newest
		if newest.Number != applied {
			if av, err = c.J.GetVersion(ctx, ds, applied); err != nil || av == nil {
				return nil, "", err
			}
		}
		return parse(av), fmt.Sprintf("version %d", applied), nil
	}
	av, err := c.J.GetVersion(ctx, ds, applied)
	if err != nil || av == nil {
		return nil, "", err
	}
	a := parse(av)
	if !config.HasLoosening(config.Diff(a, n)) {
		return n, fmt.Sprintf("version %d (published after the applied version %d; it only tightens, so the guard applies it on its next pull)", newest.Number, applied), nil
	}
	return config.Stricter(a, n), fmt.Sprintf("version %d with the tightening parts of version %d, whose loosening waits for approval", applied, newest.Number), nil
}

// Publish validates a document, shows its classified diff, and writes it as
// the next version. Publishing the same document as the newest version again
// writes nothing.
func (c *CLI) Publish(ctx context.Context, raw []byte, note string) error {
	if _, _, err := c.diff(ctx, raw); err != nil {
		return err
	}
	canon, err := canonical(raw)
	if err != nil {
		return err
	}
	ds := schema.ConfigDatasetID(c.MSP, c.Payer)
	latest, err := c.J.LatestVersion(ctx, ds)
	if err != nil {
		return err
	}
	if latest != nil {
		if same, _ := canonical(latest.Document); string(same) == string(canon) {
			fmt.Fprintf(c.Out, "already published as version %d; nothing written\n", latest.Number)
			return nil
		}
	}
	next := int64(1)
	if latest != nil {
		next = latest.Number + 1
	}
	sum := sha256.Sum256(canon)
	err = c.J.InsertVersion(ctx, ds, jennah.Version{Number: next, Document: canon, PublishedAt: c.now().UTC(), Note: note},
		jennah.VersionIdempotencyKey(next, hex.EncodeToString(sum[:])))
	if errors.Is(err, jennah.ErrVersionExists) {
		return fmt.Errorf("version %d was published by someone else first; pull, review and publish again", next)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(c.Out, "published version %d\n", next)
	return nil
}

// canonical re-encodes JSON compactly with sorted keys, so formatting doesn't
// make the same document look new.
func canonical(raw []byte) ([]byte, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

// noteDryRunBlocked says when a dry-run AI scope sets blocked, which blocks
// nothing until the scope is in enforce mode (add-ai-blocked D2).
func (c *CLI) noteDryRunBlocked(r *config.Resolved) {
	if r == nil || r.AI == nil {
		return
	}
	for _, s := range r.AI.Scopes {
		if len(s.Blocked) > 0 && s.Mode != config.ModeEnforce {
			fmt.Fprintf(c.Out, "note: the AI scope %s blocks %s only in enforce mode; in dry-run it blocks nothing\n", s.Target, strings.Join(s.Blocked, ", "))
		}
	}
}
