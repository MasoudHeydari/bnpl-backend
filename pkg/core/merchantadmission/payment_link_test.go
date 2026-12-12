package merchantadmission

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type fixedPaymentLinkFloors struct {
	repo.MerchantReferenceVersionTxQueryer
	merchant int64
	outlet   int64
}

func (f fixedPaymentLinkFloors) Observe(_ context.Context, obs repo.MerchantReferenceVersion) (int64, error) {
	if obs.OutletID.IsZero() {
		return max(obs.Version, f.merchant), nil
	}

	return max(obs.Version, f.outlet), nil
}

func TestPaymentLinkRequiresCurrentMerchantAndOutletEvidence(t *testing.T) {
	t.Parallel()

	merchant := model.MerchantProfile{
		ID:                 model.MerchantProfileID(uuid.New()),
		ExternalMerchantID: model.ExternalMerchantID(uuid.New()),
		Status:             model.ActiveMerchantStatus,
		AggregateVersion:   4,
	}
	outlet := model.MerchantOutlet{
		ID:                 model.MerchantOutletID(uuid.New()),
		MerchantProfileID:  merchant.ID,
		ExternalMerchantID: merchant.ExternalMerchantID,
		ExternalOutletID:   model.ExternalOutletID(uuid.New()),
		Status:             model.ActiveOutletStatus,
		Presences:          []model.OutletPresence{model.OutletPresencePhysical},
		AggregateVersion:   9,
	}
	evidence := extmerchant.AdmissionEvidence{
		MerchantID: merchant.ExternalMerchantID,
		OutletID:   outlet.ExternalOutletID,
		Versions:   extmerchant.ReferenceVersions{MerchantAggregateVersion: 4, OutletAggregateVersion: 9},
	}

	ctx := context.Background()
	err := RequirePaymentLinkReference(ctx, fixedPaymentLinkFloors{}, merchant, outlet, evidence)
	require.NoError(t, err)

	for _, floors := range []fixedPaymentLinkFloors{{merchant: 5}, {outlet: 10}} {
		err = RequirePaymentLinkReference(ctx, floors, merchant, outlet, evidence)
		require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable))
		require.ErrorIs(t, err, repo.ErrStaleMerchantReference)
	}

	newer := outlet
	newer.AggregateVersion++
	err = RequirePaymentLinkReference(ctx, fixedPaymentLinkFloors{}, merchant, newer, evidence)
	require.ErrorIs(t, err, ErrDenied)

	newer.CommercialStatus = model.ClosedOutletCommercialStatus
	err = RequirePaymentLinkReference(ctx, fixedPaymentLinkFloors{}, merchant, newer, evidence)
	require.ErrorIs(t, err, ErrDenied)

	wrongOutlet := evidence
	wrongOutlet.OutletID = model.ExternalOutletID(uuid.New())
	err = RequirePaymentLinkReference(ctx, fixedPaymentLinkFloors{}, merchant, outlet, wrongOutlet)
	require.ErrorIs(t, err, ErrDenied)
}
