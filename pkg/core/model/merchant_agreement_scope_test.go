package model_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/stretchr/testify/require"
)

func TestMerchantOnboardingAnnexExactScope(t *testing.T) {
	master := validCooperationAgreement()
	master.AgreementType = model.MerchantMasterAgreementType
	master.Status = model.ActiveAgreementStatus
	now := time.Unix(1770000000, 0).UTC()
	master.GoverningSince = &now
	expires := now.Add(time.Hour)
	master.ValidTo = &expires
	require.NoError(t, master.Validate())

	point := model.MerchantAcceptancePoint{
		ID:                model.MerchantAcceptancePointID(uuid.New()),
		MerchantProfileID: *master.MerchantProfileID,
	}
	annex := validCooperationAgreement()
	annex.AgreementType = model.AcceptancePointCommercialAnnexAgreementType
	annex.MerchantProfileID = master.MerchantProfileID
	annex.AcceptancePointID = &point.ID
	annex.MasterAgreementID = &master.ID
	require.NoError(t, annex.Validate())
	require.NoError(t, annex.ValidateAnnexAuthorityAt(point, master, now))
	require.ErrorIs(t, annex.ValidateAnnexAuthorityAt(point, master, expires), model.ErrInvalidAgreement)

	otherPoint := point
	otherPoint.ID = model.MerchantAcceptancePointID(uuid.New())
	require.ErrorIs(t, annex.ValidateAnnexAuthorityAt(otherPoint, master, now), model.ErrInvalidAgreement)

	otherPoint = point
	otherPoint.MerchantProfileID = model.MerchantProfileID(uuid.New())
	require.ErrorIs(t, annex.ValidateAnnexAuthorityAt(otherPoint, master, now), model.ErrInvalidAgreement)

	otherMaster := master
	otherMaster.ID = model.AgreementID(uuid.New())
	require.ErrorIs(t, annex.ValidateAnnexAuthorityAt(point, otherMaster, now), model.ErrInvalidAgreement)

	legacy := master
	legacy.AgreementType = model.MerchantCooperationAgreementType
	require.ErrorIs(t, annex.ValidateAnnexAuthorityAt(point, legacy, now), model.ErrInvalidAgreement)

	master.GoverningSince = nil
	require.ErrorIs(t, annex.ValidateAnnexAuthorityAt(point, master, now), model.ErrInvalidAgreement)

	invalid := annex
	invalid.AgreementType = model.MerchantMasterAgreementType
	require.ErrorIs(t, invalid.Validate(), model.ErrInvalidAgreement)

	invalid = annex
	invalid.MasterAgreementID = nil
	require.ErrorIs(t, invalid.Validate(), model.ErrInvalidAgreement)
}

func TestLegacyAgreementJSONDoesNotAcquireOnboardingScope(t *testing.T) {
	payload, err := json.Marshal(validCooperationAgreement())
	require.NoError(t, err)
	require.NotContains(t, string(payload), "acceptance_point_id")
	require.NotContains(t, string(payload), "master_agreement_id")
}
