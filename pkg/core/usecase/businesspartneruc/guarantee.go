package businesspartneruc

import (
	"context"
	"errors"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ErrGuaranteeRequired reports that a business partner has no active
// guarantee, or that no guarantee validator has been wired. Callers must fail
// closed.
var ErrGuaranteeRequired = errors.New("active guarantee required")

// GuaranteeValidator is the extension point that proves a business partner has
// an active guarantee backing organizational credit.
//
// Organizational credit activation must call EnsureActiveGuarantee and must not
// proceed on any error. Callers that raise organizational credit limits must
// call AssertCapacity for the additional minor units. Implementations may
// perform I/O and must not be called inside a database transaction.
type GuaranteeValidator interface {
	// EnsureActiveGuarantee returns nil only when the business partner has an
	// active guarantee. Any other outcome, including lookup failure, is an error.
	EnsureActiveGuarantee(ctx context.Context, businessPartnerID model.BusinessPartnerID) error

	// AssertCapacity returns nil only when the partner's effective guarantee can
	// cover additionalMinor more minor units. A zero amount checks that a
	// guarantee exists and is not already over-committed.
	AssertCapacity(
		ctx context.Context,
		businessPartnerID model.BusinessPartnerID,
		additionalMinor uint64,
	) (model.GuaranteeCapacity, error)
}

var _ GuaranteeValidator = RequireGuarantee{}

// RequireGuarantee is the production default until a real guarantee validator
// is wired: it fails closed for every business partner.
type RequireGuarantee struct{}

// EnsureActiveGuarantee always returns ErrGuaranteeRequired.
func (RequireGuarantee) EnsureActiveGuarantee(context.Context, model.BusinessPartnerID) error {
	return ErrGuaranteeRequired
}

// AssertCapacity always returns ErrGuaranteeRequired.
func (RequireGuarantee) AssertCapacity(
	context.Context,
	model.BusinessPartnerID,
	uint64,
) (model.GuaranteeCapacity, error) {
	return model.GuaranteeCapacity{}, ErrGuaranteeRequired
}
