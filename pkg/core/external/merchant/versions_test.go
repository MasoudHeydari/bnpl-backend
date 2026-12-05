package merchant_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/test/support/merchantversions"
	"github.com/stretchr/testify/require"
)

func TestAdmissionEvidenceRejectsEachStaleAggregate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	merchantID := model.ExternalMerchantID(uuid.New())
	outletID := model.ExternalOutletID(uuid.New())
	evidence := merchant.AdmissionEvidence{MerchantID: merchantID, OutletID: outletID, Versions: merchant.BnplAccessVersions{
		MerchantAggregateVersion: 10, OutletAggregateVersion: 20, ParticipationAggregateVersion: 30,
	}}
	for _, observation := range []repo.MerchantReferenceVersion{
		{MerchantID: merchantID, Version: 11},
		{MerchantID: merchantID, OutletID: outletID, Version: 21},
		{MerchantID: merchantID, Participation: true, Version: 31},
	} {
		q := merchantversions.New().Tx(nil)
		require.NoError(t, evidence.RequireCurrent(ctx, q))
		_, err := q.Observe(ctx, observation)
		require.NoError(t, err)
		require.ErrorIs(t, evidence.RequireCurrent(ctx, q), repo.ErrStaleMerchantReference)
	}
}
