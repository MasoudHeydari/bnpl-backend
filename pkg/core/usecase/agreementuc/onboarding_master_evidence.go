package agreementuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// RequireGoverningOnboardingMaster checks the effective Master and exact
// immutable contracting-party consent under the caller's Merchant fence.
// This grants no Annex, commercial eligibility, or permission to sell.
func (uc *UseCase) RequireGoverningOnboardingMaster(ctx context.Context, tx repo.Tx, profileID model.MerchantProfileID) error {
	const op = "agreementuc.UseCase.RequireGoverningOnboardingMaster"

	if tx == nil || profileID.IsZero() {
		return cerr.InvalidArgument(model.ErrPointTermsConsentRequired)
	}

	q := uc.agreements.Tx(tx)
	head, err := q.FindGoverningHead(ctx, model.Agreement{AgreementType: model.MerchantMasterAgreementType, MerchantProfileID: &profileID})
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return cerr.Conflict(model.ErrPointTermsConsentRequired)
	}
	if err != nil {
		return fmt.Errorf("%s: find governing master: %w", op, err)
	}

	master, err := q.LockByID(ctx, head.ID)
	if err != nil {
		return fmt.Errorf("%s: lock governing master: %w", op, err)
	}
	frozen := freezeActivationDocument(head)
	if !matchesPointLegalDocument(master, frozen, profileID, model.MerchantMasterAgreementType) ||
		master.AcceptancePointID != nil || master.MasterAgreementID != nil || !master.IsEffectiveAt(uc.clock.Now().UTC()) {
		return cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	_, err = exactPointConsent(ctx, q.GetMerchantOnboardingConsent, master, frozen, model.MerchantAcceptancePointID{}, model.AgreementID{})
	if errors.Is(err, ErrPointCheckoutLegalEvidenceRequired) {
		return cerr.Conflict(model.ErrPointTermsConsentRequired)
	}
	return err
}
