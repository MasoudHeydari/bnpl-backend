package guaranteefixture

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// AlwaysValidGuarantee treats every business partner as having an active
// guarantee. It satisfies businesspartneruc.GuaranteeValidator structurally and
// is a test fixture that must never be wired in production.
type AlwaysValidGuarantee struct{}

// EnsureActiveGuarantee always succeeds.
func (AlwaysValidGuarantee) EnsureActiveGuarantee(context.Context, model.BusinessPartnerID) error {
	return nil
}

// AssertCapacity always succeeds with an empty capacity view.
func (AlwaysValidGuarantee) AssertCapacity(
	context.Context,
	model.BusinessPartnerID,
	uint64,
) (model.GuaranteeCapacity, error) {
	return model.GuaranteeCapacity{}, nil
}

// EnsureActiveGuaranteeTx provides synthetic guarantee approval in tests only.
func (AlwaysValidGuarantee) EnsureActiveGuaranteeTx(context.Context, repo.Tx, model.BusinessPartnerID, model.Currency) error {
	return nil
}
