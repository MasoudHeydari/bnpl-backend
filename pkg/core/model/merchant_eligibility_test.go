package model_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestEligibilityStatusCanTransitionTo(t *testing.T) {
	t.Parallel()

	const (
		requested = model.RequestedEligibilityStatus
		approved  = model.ApprovedEligibilityStatus
		suspended = model.SuspendedEligibilityStatus
		revoked   = model.RevokedEligibilityStatus
		rejected  = model.RejectedEligibilityStatus
	)

	allowed := map[model.EligibilityStatus][]model.EligibilityStatus{
		requested: {approved, rejected},
		approved:  {suspended, revoked},
		suspended: {approved, revoked},
		revoked:   {requested},
		rejected:  {requested},
	}

	all := []model.EligibilityStatus{requested, approved, suspended, revoked, rejected}

	for from, targets := range allowed {
		permitted := make(map[model.EligibilityStatus]bool, len(targets))
		for _, target := range targets {
			permitted[target] = true
		}

		for _, to := range all {
			if from == to {
				continue
			}

			require.Equalf(t, permitted[to], from.CanTransitionTo(to), "%s -> %s", from, to)
		}
	}

	require.True(t, approved.IsApproved())
	require.False(t, suspended.IsApproved())
	require.False(t, model.EligibilityStatus("active").IsValid())
	require.ErrorIs(t, approved.ValidateTransitionTo(requested), model.ErrInvalidStatusTransition)
}

func TestMerchantFinancingEligibilityValidate(t *testing.T) {
	t.Parallel()

	valid := func() model.MerchantFinancingEligibility {
		return model.MerchantFinancingEligibility{
			ID:                     model.MerchantFinancingEligibilityID(uuid.New()),
			MerchantProfileID:      model.MerchantProfileID(uuid.New()),
			FinancingPlanID:        model.FinancingPlanID(uuid.New()),
			FinancingPlanVersionID: model.FinancingPlanVersionID(uuid.New()),
			Status:                 model.RequestedEligibilityStatus,
		}
	}

	require.NoError(t, valid().Validate())

	decidedAt := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)

	approved := valid()
	approved.Status = model.ApprovedEligibilityStatus
	approved.DecidedAt = &decidedAt
	require.NoError(t, approved.Validate())
	require.True(t, approved.IsApproved())
	require.True(t, approved.AllowsVersion(approved.MerchantProfileID, approved.FinancingPlanID, approved.FinancingPlanVersionID))
	require.False(t, approved.AllowsVersion(approved.MerchantProfileID, approved.FinancingPlanID, model.FinancingPlanVersionID(uuid.New())))

	tests := []struct {
		name    string
		mutate  func(*model.MerchantFinancingEligibility)
		wantErr error
	}{
		{
			name:    "zero merchant",
			mutate:  func(e *model.MerchantFinancingEligibility) { e.MerchantProfileID = model.MerchantProfileID{} },
			wantErr: model.ErrInvalidMerchantFinancingEligibility,
		},
		{
			name:    "zero plan",
			mutate:  func(e *model.MerchantFinancingEligibility) { e.FinancingPlanID = model.FinancingPlanID{} },
			wantErr: model.ErrInvalidMerchantFinancingEligibility,
		},
		{
			name:    "zero plan version",
			mutate:  func(e *model.MerchantFinancingEligibility) { e.FinancingPlanVersionID = model.FinancingPlanVersionID{} },
			wantErr: model.ErrInvalidMerchantFinancingEligibility,
		},
		{
			name:    "unknown status",
			mutate:  func(e *model.MerchantFinancingEligibility) { e.Status = "active" },
			wantErr: model.ErrInvalidEligibilityStatus,
		},
		{
			name:    "requested but decided",
			mutate:  func(e *model.MerchantFinancingEligibility) { e.DecidedAt = &decidedAt },
			wantErr: model.ErrInvalidMerchantFinancingEligibility,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			eligibility := valid()
			tt.mutate(&eligibility)

			require.ErrorIs(t, eligibility.Validate(), tt.wantErr)
		})
	}
}

func TestMerchantPurchaseChannelEligibilityValidate(t *testing.T) {
	t.Parallel()

	valid := func() model.MerchantPurchaseChannelEligibility {
		return model.MerchantPurchaseChannelEligibility{
			ID:                model.MerchantPurchaseChannelEligibilityID(uuid.New()),
			MerchantProfileID: model.MerchantProfileID(uuid.New()),
			Channel:           model.PaymentLinkPurchaseChannel,
			Status:            model.RequestedEligibilityStatus,
		}
	}

	require.NoError(t, valid().Validate())

	decidedAt := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name    string
		mutate  func(*model.MerchantPurchaseChannelEligibility)
		wantErr error
	}{
		{
			name:    "zero merchant",
			mutate:  func(e *model.MerchantPurchaseChannelEligibility) { e.MerchantProfileID = model.MerchantProfileID{} },
			wantErr: model.ErrInvalidMerchantPurchaseChannelEligibility,
		},
		{
			name:    "unknown channel",
			mutate:  func(e *model.MerchantPurchaseChannelEligibility) { e.Channel = "kiosk" },
			wantErr: model.ErrInvalidMerchantPurchaseChannelEligibility,
		},
		{
			name:    "unknown status",
			mutate:  func(e *model.MerchantPurchaseChannelEligibility) { e.Status = "active" },
			wantErr: model.ErrInvalidEligibilityStatus,
		},
		{
			name:    "requested but decided",
			mutate:  func(e *model.MerchantPurchaseChannelEligibility) { e.DecidedAt = &decidedAt },
			wantErr: model.ErrInvalidMerchantPurchaseChannelEligibility,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			eligibility := valid()
			tt.mutate(&eligibility)

			require.ErrorIs(t, eligibility.Validate(), tt.wantErr)
		})
	}
}

func TestPurchaseChannelIsValid(t *testing.T) {
	t.Parallel()

	require.True(t, model.POSPurchaseChannel.IsValid())
	require.True(t, model.OnlinePurchaseChannel.IsValid())
	require.True(t, model.PaymentLinkPurchaseChannel.IsValid())
	require.Equal(t, "payment_link", string(model.PaymentLinkPurchaseChannel))
	require.False(t, model.PurchaseChannel("").IsValid())
	require.False(t, model.PurchaseChannel("kiosk").IsValid())
}

func TestOutletCommercialStatusIsValid(t *testing.T) {
	t.Parallel()

	for _, status := range []model.OutletCommercialStatus{
		model.UnspecifiedOutletCommercialStatus,
		model.ActiveOutletCommercialStatus,
		model.InactiveOutletCommercialStatus,
		model.SuspendedOutletCommercialStatus,
		model.ClosedOutletCommercialStatus,
	} {
		require.Truef(t, status.IsValid(), "%q", status)
	}

	require.False(t, model.OutletCommercialStatus("active").IsValid())
	require.False(t, model.OutletCommercialStatus("UNKNOWN").IsValid())
}
