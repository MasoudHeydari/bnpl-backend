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

func (c outletReferenceClient) GetMerchant(_ context.Context, id model.ExternalMerchantID) (merchant.MerchantRef, error) {
	return merchant.MerchantRef{MerchantID: id, CommercialStatus: merchant.OperationalStatusActive, AggregateVersion: 2}, nil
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

	t.Run("incoherent versions are a protocol failure", func(t *testing.T) {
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
		require.ErrorIs(t, err, merchant.ErrProtocolFailure)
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
		model.OnlinePurchaseChannel,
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
		model.OnlinePurchaseChannel,
	)
	require.ErrorIs(t, err, merchant.ErrTerminalSetupNotAllowed)
}

func TestPaymentLinkOutletDoesNotInheritOnlineOrPOSRequirements(t *testing.T) {
	t.Parallel()

	merchantID := model.ExternalMerchantID(uuid.New())
	outletID := model.ExternalOutletID(uuid.New())

	cases := []struct {
		name      string
		presences []model.OutletPresence
		status    merchant.OperationalStatus
		prepOnly  bool
		wantLink  bool
		wantPOS   bool
		wantWeb   bool
	}{
		{
			name: "physical only", presences: []model.OutletPresence{model.OutletPresencePhysical},
			status: merchant.OperationalStatusActive, wantLink: true, wantPOS: true,
		},
		{
			name: "virtual only", presences: []model.OutletPresence{model.OutletPresenceVirtual},
			status: merchant.OperationalStatusActive, wantLink: true, wantWeb: true,
		},
		{
			name: "both", presences: []model.OutletPresence{model.OutletPresencePhysical, model.OutletPresenceVirtual},
			status: merchant.OperationalStatusActive, wantLink: true, wantPOS: true, wantWeb: true,
		},
		{name: "missing sales surface", status: merchant.OperationalStatusActive},
		{
			name: "unknown sales surface", presences: []model.OutletPresence{model.OutletPresence("unknown")},
			status: merchant.OperationalStatusActive,
		},
		{
			name: "preparation only", presences: []model.OutletPresence{model.OutletPresenceVirtual},
			status: merchant.OperationalStatusActive, prepOnly: true,
		},
		{
			name: "suspended", presences: []model.OutletPresence{model.OutletPresencePhysical},
			status: merchant.OperationalStatusSuspended,
		},
		{
			name: "closed", presences: []model.OutletPresence{model.OutletPresenceVirtual},
			status: merchant.OperationalStatusClosed,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			outlet := admissibleOutlet(merchantID, outletID)
			outlet.Presences = tc.presences
			outlet.Status = tc.status
			outlet.OrderPreparationOnly = tc.prepOnly
			client := outletReferenceClient{outlet: outlet}

			channels := []struct {
				channel model.PurchaseChannel
				allowed bool
			}{
				{model.PaymentLinkPurchaseChannel, tc.wantLink},
				{model.POSPurchaseChannel, tc.wantPOS},
				{model.OnlinePurchaseChannel, tc.wantWeb},
			}

			for _, entry := range channels {
				evidence, err := merchant.AdmitNewCheckout(
					context.Background(),
					client,
					merchantID,
					outletID,
					entry.channel,
				)
				if !entry.allowed {
					require.ErrorIs(t, err, merchant.ErrNewCheckoutNotAllowed)
					require.False(t, evidence.Covers(merchantID, outletID))
					continue
				}

				require.NoError(t, err)
				require.True(t, evidence.Covers(merchantID, outletID))
			}
		})
	}
}

func TestCommercialAdmissionRejectsMalformedOutletWithoutBusinessDenial(t *testing.T) {
	t.Parallel()

	mid := model.ExternalMerchantID(uuid.New())
	oid := model.ExternalOutletID(uuid.New())

	for _, tc := range []struct {
		name   string
		mutate func(*merchant.OutletRef)
	}{
		{
			name:   "identity mismatch",
			mutate: func(r *merchant.OutletRef) { r.OutletID = model.ExternalOutletID(uuid.New()) },
		},
		{
			name:   "invalid status",
			mutate: func(r *merchant.OutletRef) { r.Status = "" },
		},
		{
			name:   "invalid version",
			mutate: func(r *merchant.OutletRef) { r.AggregateVersion = 0 },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			outlet := admissibleOutlet(mid, oid)
			tc.mutate(&outlet)
			client := outletReferenceClient{outlet: outlet}

			e, err := merchant.AdmitNewCheckout(
				ctx,
				client,
				mid,
				oid,
				model.OnlinePurchaseChannel,
			)
			require.ErrorIs(t, err, merchant.ErrProtocolFailure)
			require.Zero(t, e)

			e, err = merchant.AdmitTerminalSetup(
				ctx,
				client,
				mid,
				oid,
				model.OnlinePurchaseChannel,
			)
			require.ErrorIs(t, err, merchant.ErrProtocolFailure)
			require.Zero(t, e)
		})
	}
}
