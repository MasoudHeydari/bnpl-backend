package model

import (
	"fmt"
	"time"
)

func (a Agreement) validateOnboardingScope() error {
	const op = "model.Agreement.validateOnboardingScope"

	if a.AgreementType == AcceptancePointCommercialAnnexAgreementType {
		if a.AcceptancePointID == nil || a.AcceptancePointID.IsZero() ||
			a.MasterAgreementID == nil || a.MasterAgreementID.IsZero() || *a.MasterAgreementID == a.ID {
			return fmt.Errorf("%s: %w: annex requires an acceptance point and a distinct master agreement", op, ErrInvalidAgreement)
		}
	} else if a.AcceptancePointID != nil || a.MasterAgreementID != nil {
		return fmt.Errorf("%s: %w: only an annex may bind a point and master", op, ErrInvalidAgreement)
	}

	return nil
}

// ValidateAnnexAuthorityAt checks the draft's exact point and governing Master
// binding before any future issuance. It does not replace evidence/permission
// checks and callers must load and fence both scopes in the write transaction.
func (a Agreement) ValidateAnnexAuthorityAt(point MerchantAcceptancePoint, master Agreement, at time.Time) error {
	const op = "model.Agreement.ValidateAnnexAuthorityAt"

	if a.AgreementType != AcceptancePointCommercialAnnexAgreementType {
		return fmt.Errorf("%s: %w: authority check requires an annex", op, ErrInvalidAgreement)
	}

	err := a.validateOnboardingScope()
	if err != nil {
		return err
	}

	if a.MerchantProfileID == nil || a.MerchantProfileID.IsZero() || point.ID != *a.AcceptancePointID ||
		point.MerchantProfileID != *a.MerchantProfileID || master.ID != *a.MasterAgreementID ||
		master.MerchantProfileID == nil || *master.MerchantProfileID != *a.MerchantProfileID ||
		master.AgreementType != MerchantMasterAgreementType || master.PartyType != MerchantAgreementPartyType ||
		master.GoverningSince == nil || at.IsZero() || !master.IsEffectiveAt(at) {
		return fmt.Errorf("%s: %w: exact point and governing merchant master are required", op, ErrInvalidAgreement)
	}

	return nil
}
