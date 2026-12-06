package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alphauslabs/aws-spend-guardrail/config"
	"github.com/alphauslabs/aws-spend-guardrail/internal/guard"
)

func TestInstallLinkPrintsOnlyTheURL(t *testing.T) {
	// No credentials or endpoint are set; the command must not need them.
	t.Setenv("JENNAH_API_KEY", "")
	t.Setenv("AWS_PROFILE", "does-not-exist")
	var out, errb bytes.Buffer
	err := run(context.Background(), []string{"install-link",
		"--msp", "msp_a", "--payer", "123456789012", "--bucket", "bkt-1", "--prefix", "guard/v0.1.0",
		"--version", "v0.1.0", "--approvers", "a@example.com, b@example.com"}, &out, &errb)
	if err != nil {
		t.Fatalf("%v (stderr %q)", err, errb.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "https://us-east-1.console.aws.amazon.com/cloudformation/") {
		t.Fatalf("stdout should be exactly the URL, got %q", out.String())
	}
	if !strings.Contains(lines[0], "param_LooseningApprovers=a%40example.com%2Cb%40example.com") {
		t.Fatalf("approvers not trimmed and joined: %s", lines[0])
	}
}

func TestInstallLinkRefusesAKey(t *testing.T) {
	var out, errb bytes.Buffer
	err := run(context.Background(), []string{"install-link",
		"--msp", "msp_a", "--payer", "123456789012", "--bucket", "bkt-1", "--prefix", "guard/v0.1.0",
		"--reader-secret-arn", "jennah_sk_0123456789abcdef"}, &out, &errb)
	if err == nil || out.Len() != 0 {
		t.Fatalf("want a refusal and no output, got err=%v out=%q", err, out.String())
	}
}

func TestPreflightBudgetActionRoom(t *testing.T) {
	var out strings.Builder
	if err := checkBudgetActions(5, 60, &out); err != nil {
		t.Fatalf("5 + 60 should pass: %v", err)
	}
	if !strings.Contains(out.String(), "budget actions: 5 outside the guard, 60 enforcing scopes in this config, limit 100") {
		t.Fatalf("output = %q", out.String())
	}
	out.Reset()
	err := checkBudgetActions(30, 80, &out)
	if err == nil || !strings.Contains(err.Error(), "needs 110 budget actions (30 outside the guard and 80 for enforcing scopes), and AWS allows 100") {
		t.Fatalf("30 + 80 should fail naming the counts: %v", err)
	}
	out.Reset()
	if err := checkBudgetActions(0, 1, &out); err != nil || !strings.Contains(out.String(), "1 enforcing scope in this config") {
		t.Fatalf("one scope: %q %v", out.String(), err)
	}
	if err := checkBudgetActions(0, 100, &out); err != nil {
		t.Fatalf("exactly 100 should pass: %v", err)
	}
}

// The manual price flags fail before any AWS or Jennah call.
func TestPricesManualFlagsFailEarly(t *testing.T) {
	t.Setenv("AWS_PROFILE", "does-not-exist")
	bad := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(bad, []byte(`{"models": {"x.grok": {"input_per_1k": 1, "output_per_1k": 0}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"prices", "build", "-o", "x.json", "--overrides", bad}, "apply to publish, not build"},
		{[]string{"prices", "build", "-o", "x.json", "--drop-override", "x.grok"}, "apply to publish, not build"},
		{[]string{"prices", "publish", "--overrides", bad}, "x.grok: output_per_1k must be above zero"},
		{[]string{"prices", "publish", "--overrides", filepath.Join(t.TempDir(), "missing.json")}, "no such file"},
	} {
		var out, errb bytes.Buffer
		if err := run(context.Background(), tc.args, &out, &errb); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: err %v, want %q", tc.args, err, tc.want)
		}
	}
}

func TestVersionsFlagsFailEarly(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"versions"}, "--msp is required"},
		{[]string{"versions", "--msp", "msp_a", "--latest", "latest"}, `"latest" is not a vX.Y.Z version`},
	} {
		var out, errb bytes.Buffer
		if err := run(context.Background(), tc.args, &out, &errb); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: err %v, want %q", tc.args, err, tc.want)
		}
	}
}

// The stack's MetricRegions is checked with --metric-regions; without it,
// preflight says what goes uncounted (count-prompt-cache D3).
func TestPreflightMetricRegions(t *testing.T) {
	var out bytes.Buffer
	if err := preflightMetrics(context.Background(), nil, " , ", &out); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.Contains(got, "--metric-regions") || !strings.Contains(got, "prompt-cache tokens are counted only from the bill") {
		t.Fatalf("output %q", got)
	}
	var errb bytes.Buffer
	if err := run(context.Background(), []string{"preflight", "--mantle-regions", "us-east-1", "x.json"}, &out, &errb); err == nil || !strings.Contains(err.Error(), "mantle-regions") {
		t.Fatalf("the old flag must be refused: %v", err)
	}
}

// metricsOrgFake is an organization with accounts and OU members.
type metricsOrgFake struct {
	accounts []guard.Account
	ous      map[string][]string
}

func (o metricsOrgFake) ListAccounts(context.Context) ([]guard.Account, error) {
	return o.accounts, nil
}

func (o metricsOrgFake) AccountsInOU(_ context.Context, id string) ([]string, error) {
	m, ok := o.ous[id]
	if !ok {
		return nil, guard.ErrOUNotFound
	}
	return m, nil
}

// An unlinked account in an excluded OU isn't listed as missing; a missing
// excluded OU is a warning (add-ou-exclusion D7).
func TestPreflightMetricsLeavesOutExcludedOUs(t *testing.T) {
	org := metricsOrgFake{
		accounts: []guard.Account{
			{ID: "111122223333", State: "ACTIVE"},
			{ID: "222200000001", State: "ACTIVE"},
		},
		ous: map[string][]string{"ou-ab12-11112222": {"222200000001"}},
	}
	links := func(context.Context, string) (string, map[string]bool, error) {
		return "arn:aws:oam:us-east-1:123456789012:sink/s1", map[string]bool{"111122223333": true}, nil
	}
	eff := &config.Resolved{PayerAccountID: "123456789012", ExcludedOUs: []string{"ou-ab12-11112222"}}
	var out bytes.Buffer
	if err := checkMetricLinks(context.Background(), eff, org, links, []string{"us-east-1"}, &out); err != nil {
		t.Fatalf("an excluded OU's unlinked account must not fail preflight: %v", err)
	}
	if !strings.Contains(out.String(), "1 of 1 active accounts linked") {
		t.Fatalf("output %q", out.String())
	}

	eff.ExcludedOUs = []string{"ou-ab12-99998888"}
	out.Reset()
	err := checkMetricLinks(context.Background(), eff, org, links, []string{"us-east-1"}, &out)
	if err == nil || !strings.Contains(err.Error(), "222200000001") || !strings.Contains(out.String(), "warning: excluded OU ou-ab12-99998888 is not in the organization") {
		t.Fatalf("missing OU: err %v, output %q", err, out.String())
	}
}
