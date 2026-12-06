package purchasegate

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// OrganizationalGuarantee asserts guarantee capacity for a credit owner that
// currently draws organizational credit. Implementations must no-op when the
// owner is not in organizational scope.
//
// Callers that raise organizational limits pass the additional minor units to
// reserve. Checkout and activation paths pass zero to require an effective,
// non-over-committed guarantee.
type OrganizationalGuarantee interface {
	AssertForOwner(
		ctx context.Context,
		creditOwnerID model.CreditOwnerID,
		additionalMinor uint64,
	) error
}

// AllowOrganizationalGuarantee is a test double that never denies guarantee
// capacity. It must not be wired in production.
type AllowOrganizationalGuarantee struct{}

// AssertForOwner always succeeds.
func (AllowOrganizationalGuarantee) AssertForOwner(
	context.Context,
	model.CreditOwnerID,
	uint64,
) error {
	return nil
}
