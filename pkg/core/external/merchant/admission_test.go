package merchant_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

type outletReferenceClient struct {
	merchant.ReferenceClient
	outlet merchant.OutletRef
}

func (c outletReferenceClient) GetOutlet(
	context.Context,
	model.ExternalMerchantID,
	model.ExternalOutletID,
) (merchant.OutletRef, error) {
	return c.outlet, nil
}

func admissibleOutlet(merchantID model.ExternalMerchantID, outletID model.ExternalOutletID) merchant.OutletRef {
	return merchant.OutletRef{
		OutletID:         outletID,
		MerchantID:       merchantID,
		DisplayName:      "Outlet",
		Status:           merchant.OperationalStatusActive,
		AggregateVersion: 3,
		Versions:         merchant.ReferenceVersions{MerchantAggregateVersion: 2, OutletAggregateVersion: 3},
		Presences:        []model.OutletPresence{model.OutletPresenceVirtual, model.OutletPresencePhysical},
	}
}

func TestAdmitNewCheckoutUsesCommercialFactsOnly(t *testing.T) {
	t.Parallel()

	merchantID := model.ExternalMerchantID(uuid.New())
	outletID := model.ExternalOutletID(uuid.New())

	t.Run("active outlet without any Merchant allow predicate is admitted", func(t *testing.T) {
		t.Parallel()

		client := outletReferenceClient{outlet: admissibleOutlet(merchantID, outletID)}

		evidence, err := merchant.AdmitNewCheckout(context.Background(), client, merchantID, outletID, model.OnlinePurchaseChannel)
		require.NoError(t, err)
		require.True(t, evidence.Covers(merchantID, outletID))
	})

	t.Run("inactive outlet is denied", func(t *testing.T) {
		t.Parallel()

		outlet := admissibleOutlet(merchantID, outletID)
		outlet.Status = merchant.OperationalStatusSuspended

		_, err := merchant.AdmitNewCheckout(
			context.Background(),
			outletReferenceClient{outlet: outlet},
			merchantID,
			outletID,
			model.OnlinePurchaseChannel,
		)
		require.ErrorIs(t, err, merchant.ErrNewCheckoutNotAllowed)
	})

	t.Run("order preparation only is denied", func(t *testing.T) {
		t.Parallel()

		outlet := admissibleOutlet(merchantID, outletID)
		outlet.OrderPreparationOnly = true

		_, err := merchant.AdmitNewCheckout(
			context.Background(),
			outletReferenceClient{outlet: outlet},
			merchantID,
			outletID,
			model.OnlinePurchaseChannel,
		)
		require.ErrorIs(t, err, merchant.ErrNewCheckoutNotAllowed)
	})

	t.Run("unsupported channel is denied", func(t *testing.T) {
		t.Parallel()

		outlet := admissibleOutlet(merchantID, outletID)
		outlet.Presences = []model.OutletPresence{model.OutletPresencePhysical}

		_, err := merchant.AdmitNewCheckout(
			context.Background(),
			outletReferenceClient{outlet: outlet},
			merchantID,
			outletID,
			model.OnlinePurchaseChannel,
		)
		require.ErrorIs(t, err, merchant.ErrNewCheckoutNotAllowed)
	})

	t.Run("incoherent versions are denied", func(t *testing.T) {
		t.Parallel()

		outlet := admissibleOutlet(merchantID, outletID)
		outlet.Versions.OutletAggregateVersion = 99

		_, err := merchant.AdmitNewCheckout(
			context.Background(),
			outletReferenceClient{outlet: outlet},
			merchantID,
			outletID,
			model.OnlinePurchaseChannel,
		)
		require.ErrorIs(t, err, merchant.ErrNewCheckoutNotAllowed)
	})
}

func TestAdmitTerminalSetupUsesCommercialFactsOnly(t *testing.T) {
	t.Parallel()

	merchantID := model.ExternalMerchantID(uuid.New())
	outletID := model.ExternalOutletID(uuid.New())

	evidence, err := merchant.AdmitTerminalSetup(
		context.Background(),
		outletReferenceClient{outlet: admissibleOutlet(merchantID, outletID)},
		merchantID,
		outletID,
	)
	require.NoError(t, err)
	require.True(t, evidence.Covers(merchantID, outletID))

	outlet := admissibleOutlet(merchantID, outletID)
	outlet.OrderPreparationOnly = true

	_, err = merchant.AdmitTerminalSetup(
		context.Background(),
		outletReferenceClient{outlet: outlet},
		merchantID,
		outletID,
	)
	require.ErrorIs(t, err, merchant.ErrTerminalSetupNotAllowed)
}
