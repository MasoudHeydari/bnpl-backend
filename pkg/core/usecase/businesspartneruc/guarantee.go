package businesspartneruc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ErrGuaranteeRequired reports that a business partner has no active
// guarantee, or that no guarantee validator has been wired. Callers must fail
// closed.
var ErrGuaranteeRequired = purchasegate.ErrGuaranteeRequired

// GuaranteeValidator is the extension point that proves a business partner has
// an active guarantee backing organizational credit.
//
// The advisory methods own their connections; transactional authorization
// uses EnsureActiveGuaranteeTx and must not obtain a second connection.
type GuaranteeValidator interface {
	// EnsureActiveGuarantee returns nil only when the business partner has an
	// active guarantee. Any other outcome, including lookup failure, is an error.
	EnsureActiveGuarantee(ctx context.Context, businessPartnerID model.BusinessPartnerID) error
	EnsureActiveGuaranteeTx(context.Context, repo.Tx, model.BusinessPartnerID, model.Currency) error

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

// EnsureActiveGuaranteeTx fails closed if no guarantee integration is wired.
func (RequireGuarantee) EnsureActiveGuaranteeTx(context.Context, repo.Tx, model.BusinessPartnerID, model.Currency) error {
	return ErrGuaranteeRequired
}
