package model_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/test/support/agreementfixture"
)

func TestLocalMerchantAgreementAttributionChecksOfficialFloor(t *testing.T) {
	t.Parallel()

	subject := model.ExternalSubjectID(uuid.New())
	profile := model.MerchantProfile{
		ExternalMerchantID: model.ExternalMerchantID(uuid.New()),
		ExternalSubjectID:  &subject,
		AggregateVersion:   4,
	}
	snapshot, err := agreementfixture.MerchantPartySnapshot(
		profile.ExternalMerchantID,
		subject,
		profile.AggregateVersion,
		time.Unix(100, 0).UTC(),
	)
	require.NoError(t, err)
	equalFloor, newerFloor := int64(4), int64(5)
	require.NoError(t, model.CheckLocalMerchantAgreementAttribution(snapshot, profile, nil))
	require.NoError(t, model.CheckLocalMerchantAgreementAttribution(snapshot, profile, &equalFloor))
	require.ErrorIs(t,
		model.CheckLocalMerchantAgreementAttribution(snapshot, profile, &newerFloor),
		model.ErrMerchantAgreementLocalReferenceStale,
	)

	profile.AggregateVersion = newerFloor
	require.NoError(t, model.CheckLocalMerchantAgreementAttribution(snapshot, profile, &newerFloor))
	different := model.ExternalSubjectID(uuid.New())
	profile.ExternalSubjectID = &different
	require.ErrorIs(t,
		model.CheckLocalMerchantAgreementAttribution(snapshot, profile, &newerFloor),
		model.ErrMerchantAgreementAttributionMismatch,
	)
}
