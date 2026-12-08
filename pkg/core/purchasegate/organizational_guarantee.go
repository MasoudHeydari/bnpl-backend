package purchasegate

import (
	"context"
	"errors"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

var (
	// ErrGuaranteeRequired signals missing effective coverage in the requested currency.
	ErrGuaranteeRequired = errors.New("active guarantee required in credit currency")
	// ErrGuaranteeCapacityExceeded signals insufficient sponsor capacity.
	ErrGuaranteeCapacityExceeded = errors.New("guarantee capacity exceeded")
	// ErrGuaranteeMembershipRestricted signals ineligible membership or sponsor status.
	ErrGuaranteeMembershipRestricted = errors.New("organizational membership or partner does not allow new credit")
)

// OrganizationalGuarantee joins the governing partner fence, current state
// and candidate credit account mutation to one caller-owned transaction.
type OrganizationalGuarantee interface {
	// FenceForOwner serializes partner-wide purchases and allocation. Acquire
	// after the owner fence and before locking CreditAccount or policy families.
	FenceForOwner(context.Context, repo.Tx, model.CreditOwnerID) error
	// AssertForOwner checks that the current commitment in the indicated
	// currency can be honored (checkout). It acquires/retains the write fence.
	AssertForOwner(context.Context, repo.Tx, model.CreditOwnerID, model.Currency, time.Time) error
	// AssertForLimit requires an effective guarantee even for a zero delta.
	// An empty previous account id means this is an independent new account.
	AssertForLimit(context.Context, repo.Tx, model.CreditOwnerID, model.Currency, model.CreditAccountID, uint64, time.Time) error
	// ReadForOwner is advisory only, for use in a caller's read-only snapshot.
	ReadForOwner(context.Context, repo.Tx, model.CreditOwnerID, model.Currency, time.Time) error
}

// AllowOrganizationalGuarantee is an isolated test double, never production wiring.
type AllowOrganizationalGuarantee struct{}

// FenceForOwner is a no-op on the isolated fixture.
func (AllowOrganizationalGuarantee) FenceForOwner(context.Context, repo.Tx, model.CreditOwnerID) error {
	return nil
}

// AssertForOwner accepts the isolated fixture checkout.
func (AllowOrganizationalGuarantee) AssertForOwner(context.Context, repo.Tx, model.CreditOwnerID, model.Currency, time.Time) error {
	return nil
}

// AssertForLimit accepts the isolated fixture limit.
func (AllowOrganizationalGuarantee) AssertForLimit(context.Context, repo.Tx, model.CreditOwnerID, model.Currency, model.CreditAccountID, uint64, time.Time) error {
	return nil
}

// ReadForOwner accepts the isolated fixture read.
func (AllowOrganizationalGuarantee) ReadForOwner(context.Context, repo.Tx, model.CreditOwnerID, model.Currency, time.Time) error {
	return nil
}
