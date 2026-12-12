package businesspartneruc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ValidatePartnerForCredit proves that a business partner may back
// organizational credit right now.
//
// It requires an active BNPL business partner, an ACTIVE Identity
// organization, and an active guarantee. Every check fails closed. It runs
// outside any database transaction because Identity and guarantee validation
// may perform network I/O; callers must invoke it before opening the
// transaction that changes membership or credit scope.
func (uc *UseCase) ValidatePartnerForCredit(
	ctx context.Context,
	businessPartnerID model.BusinessPartnerID,
) (model.BusinessPartner, error) {
	const op = "businesspartneruc.UseCase.ValidatePartnerForCredit"

	if businessPartnerID.IsZero() {
		return model.BusinessPartner{}, cerr.InvalidArgument(fmt.Errorf("%s: business partner id is required", op))
	}

	var partner model.BusinessPartner

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		partnerQ := uc.partners.Conn(conn)

		loaded, err := partnerQ.GetByID(ctx, businessPartnerID)
		if err != nil {
			return fmt.Errorf("%s: load business partner: %w", op, err)
		}

		partner = loaded

		return nil
	})
	if err != nil {
		return model.BusinessPartner{}, err
	}

	if partner.Status != model.ActiveBusinessPartnerStatus {
		return model.BusinessPartner{}, cerr.Conflict(
			fmt.Errorf("%s: business partner status %q is not active", op, partner.Status),
		)
	}

	_, err = uc.validateOrganization(ctx, op, partner.ExternalOrganizationID)
	if err != nil {
		return model.BusinessPartner{}, err
	}

	err = uc.EnsureActiveGuarantee(ctx, businessPartnerID)
	if err != nil {
		if errors.Is(err, ErrGuaranteeRequired) {
			return model.BusinessPartner{}, cerr.Conflict(err)
		}

		return model.BusinessPartner{}, cerr.ExternalServiceUnavailable(err)
	}

	return partner, nil
}

// ValidatePartnerForCreditTx rechecks only local facts under the shared
// BusinessPartner fence. The external Identity preflight stays outside the TX.
func (uc *UseCase) ValidatePartnerForCreditTx(ctx context.Context, tx repo.Tx, id model.BusinessPartnerID) error {
	partnersQ := uc.partners.Tx(tx)
	partner, err := partnersQ.LockByID(ctx, id)
	if err != nil {
		return err
	}

	if partner.Status != model.ActiveBusinessPartnerStatus {
		return cerr.Conflict(purchasegate.ErrGuaranteeMembershipRestricted)
	}

	err = uc.guarantee.EnsureActiveGuaranteeTx(ctx, tx, id, model.IRRCurrency)
	if errors.Is(err, purchasegate.ErrGuaranteeRequired) || errors.Is(err, purchasegate.ErrGuaranteeCapacityExceeded) {
		return cerr.Conflict(err)
	}

	return err
}
