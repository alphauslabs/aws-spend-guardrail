package awsx

import (
	"context"
	"errors"
	"testing"

	"github.com/alphauslabs/aws-spend-guardrail/internal/guard"
	"github.com/aws/aws-sdk-go-v2/service/organizations"
	orgtypes "github.com/aws/aws-sdk-go-v2/service/organizations/types"
)

// ouErrAPI fails every account listing with err.
type ouErrAPI struct {
	OrgAPI
	err error
}

func (a ouErrAPI) ListAccountsForParent(context.Context, *organizations.ListAccountsForParentInput, ...func(*organizations.Options)) (*organizations.ListAccountsForParentOutput, error) {
	return nil, a.err
}

func TestAccountsInOUNotFound(t *testing.T) {
	ctx := context.Background()
	for _, err := range []error{&orgtypes.ParentNotFoundException{}, &orgtypes.OrganizationalUnitNotFoundException{}} {
		if _, got := (&Org{API: ouErrAPI{err: err}}).AccountsInOU(ctx, "ou-ab12-11112222"); !errors.Is(got, guard.ErrOUNotFound) {
			t.Errorf("%T: got %v, want ErrOUNotFound", err, got)
		}
	}
	if _, got := (&Org{API: ouErrAPI{err: &orgtypes.TooManyRequestsException{}}}).AccountsInOU(ctx, "ou-ab12-11112222"); got == nil || errors.Is(got, guard.ErrOUNotFound) {
		t.Errorf("throttling: got %v, want a plain error", got)
	}
}
