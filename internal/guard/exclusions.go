package guard

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/alphauslabs/aws-spend-guardrail/config"
)

// ErrOUNotFound is returned by Org.AccountsInOU for an OU the organization
// doesn't have.
var ErrOUNotFound = errors.New("the OU is not in the organization")

// Exclusions is who a pass leaves out on purpose: the payer account, the
// config's excluded accounts, and the excluded OUs' members, minus account
// scopes (add-ou-exclusion D2, D3). Built once per pass, so every check in
// it agrees.
type Exclusions struct {
	ids map[string]bool
	// Stale are excluded OUs the organization doesn't have; they exclude
	// nothing (add-ou-exclusion D4).
	Stale []string
}

// Excluded reports whether the pass leaves an account out on purpose.
func (e *Exclusions) Excluded(account string) bool { return e.ids[account] }

// OUMembers lists an OU's active accounts at any depth, returning
// ErrOUNotFound for an OU the organization doesn't have.
type OUMembers interface {
	AccountsInOU(ctx context.Context, ouID string) ([]string, error)
}

func (g *Guard) exclusionsFor(ctx context.Context, eff *config.Resolved) (*Exclusions, error) {
	return ReadExclusions(ctx, g.Org, eff)
}

// ReadExclusions reads the excluded OUs' members. An OU that isn't in the
// organization is returned as stale; any other error fails, so a failed
// read never makes accounts look unprotected. guardrail preflight uses it
// too, so both leave out the same accounts.
func ReadExclusions(ctx context.Context, org OUMembers, eff *config.Resolved) (*Exclusions, error) {
	e := &Exclusions{ids: map[string]bool{eff.PayerAccountID: true}}
	for _, a := range eff.ExcludedAccounts {
		e.ids[a] = true
	}
	if len(eff.ExcludedOUs) == 0 {
		return e, nil
	}
	scoped := map[string]bool{}
	for _, s := range eff.Scopes {
		if s.Target.Kind == "account" {
			scoped[s.Target.ID] = true
		}
	}
	for _, ou := range eff.ExcludedOUs {
		members, err := org.AccountsInOU(ctx, ou)
		if errors.Is(err, ErrOUNotFound) {
			e.Stale = append(e.Stale, ou)
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("list accounts in excluded %s: %w", ou, err)
		}
		for _, m := range members {
			if !scoped[m] {
				e.ids[m] = true
			}
		}
	}
	sort.Strings(e.Stale)
	return e, nil
}
