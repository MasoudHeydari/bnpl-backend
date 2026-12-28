package merchantadmission

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestObservePointActivationRejectsUnboundEvidence(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	scope := model.MerchantPointPaymentLinkScope{
		MerchantProfileID: model.MerchantProfileID{1}, ExternalMerchantID: model.ExternalMerchantID{2},
		AcceptancePointID: model.MerchantAcceptancePointID{3},
	}
	channel := model.SalesChannelSnapshot{
		ID: "social", ExternalMerchantID: scope.ExternalMerchantID, Kind: model.SocialMediaSalesChannel,
		Status: model.ActiveSalesChannel, ReferenceVersion: "1", DestinationRevision: "signed-destination",
		ObservedAt: now.Add(-time.Minute),
	}
	point := model.MerchantAcceptancePoint{
		ID: scope.AcceptancePointID, MerchantProfileID: scope.MerchantProfileID, LifecycleRevision: 3,
		Status: model.PendingReadinessAcceptancePointStatus, SalesChannel: channel,
	}
	channel.ObservedAt = now.Add(-time.Second)
	destination := model.SettlementDestinationReference{
		ID: model.ExternalSettlementDestinationID{4}, Version: 2, ObservedAt: now.Add(-time.Second),
	}
	individual, registered := merchant.IndividualMerchantType, merchant.CompletedBaseRegistration
	for _, name := range []string{"valid", "other merchant", "inactive merchant", "changed channel", "stale settlement", "settlement not ready"} {
		t.Run(name, func(t *testing.T) {
			requested := scope
			observedChannel := channel
			observedDestination := destination
			var settlementErr error
			commercial := merchant.MerchantRef{
				MerchantID: scope.ExternalMerchantID, ContractingSubjectID: model.ExternalSubjectID{5},
				CommercialStatus: merchant.OperationalStatusActive, AggregateVersion: 4, ObservedAt: now,
				MerchantType: &individual, BaseRegistration: &registered,
			}
			switch name {
			case "other merchant":
				requested.ExternalMerchantID = model.ExternalMerchantID{99}
			case "inactive merchant":
				commercial.CommercialStatus = merchant.OperationalStatusSuspended
			case "changed channel":
				observedChannel.DestinationRevision = "new-destination"
			case "stale settlement":
				observedDestination.ObservedAt = point.SalesChannel.ObservedAt.Add(-time.Second)
			case "settlement not ready":
				settlementErr = cerr.Conflict(nil)
			}

			channelCalls, settlementCalls := 0, 0
			out, err := ObservePointActivation(
				t.Context(), requested, point,
				func(_ context.Context, owner model.ExternalMerchantID) (merchant.MerchantRef, error) {
					require.Equal(t, scope.ExternalMerchantID, owner)
					return commercial, nil
				},
				func(_ context.Context, merchant model.ExternalMerchantID, id model.ExternalSalesChannelID) (model.SalesChannelSnapshot, error) {
					channelCalls++
					require.Equal(t, scope.ExternalMerchantID, merchant)
					require.Equal(t, point.SalesChannel.ID, id)
					return observedChannel, nil
				},
				func(_ context.Context, merchant model.ExternalMerchantID) (model.SettlementDestinationReference, error) {
					settlementCalls++
					require.Equal(t, scope.ExternalMerchantID, merchant)
					return observedDestination, settlementErr
				},
				func() time.Time { return now },
			)

			switch name {
			case "valid":
				require.NoError(t, err)
				require.Equal(t, observedChannel, out.Channel())
				require.Equal(t, observedDestination, out.Destination())
				require.NoError(t, out.ValidateFor(scope, point, now))

				changed := point
				changed.LifecycleRevision++
				require.Error(t, out.ValidateFor(scope, changed, now))
			case "other merchant", "inactive merchant":
				require.Error(t, err)
				require.Zero(t, channelCalls)
				require.Zero(t, settlementCalls)
			case "changed channel":
				require.Error(t, err)
				require.Equal(t, 1, channelCalls)
				require.Zero(t, settlementCalls)
			default:
				require.Error(t, err)
				require.Equal(t, 1, settlementCalls)
				require.Empty(t, out)
			}
		})
	}
}

func TestObservePointLinkPublicationCannotReplaceDestination(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	scope := model.MerchantPointPaymentLinkScope{
		MerchantProfileID: model.MerchantProfileID{1}, ExternalMerchantID: model.ExternalMerchantID{2},
		AcceptancePointID: model.MerchantAcceptancePointID{3},
	}
	channel := model.SalesChannelSnapshot{
		ID: "social", ExternalMerchantID: scope.ExternalMerchantID, Kind: model.SocialMediaSalesChannel,
		Status: model.ActiveSalesChannel, ReferenceVersion: "1", DestinationRevision: "same-channel",
		ObservedAt: now.Add(-time.Minute),
	}
	point := model.MerchantAcceptancePoint{
		ID: scope.AcceptancePointID, MerchantProfileID: scope.MerchantProfileID, LifecycleRevision: 3,
		Status: model.ActiveAcceptancePointStatus, SalesChannel: channel,
	}
	destination := model.SettlementDestinationReference{
		ID: model.ExternalSettlementDestinationID{4}, Version: 2, ObservedAt: now.Add(-time.Second),
	}
	activation := model.PointActivationEvidence{
		Channel: channel, MerchantReferenceVersion: 4, MerchantObservedAt: channel.ObservedAt,
		SettlementDestination: destination,
	}
	individual, registered := merchant.IndividualMerchantType, merchant.CompletedBaseRegistration
	hasPhysicalOutlet, merchantVersion := false, int64(4)
	read := func() (PointActivationObservation, error) {
		return ObservePointLinkPublication(t.Context(), scope, point, activation,
			func(_ context.Context, owner model.ExternalMerchantID) (merchant.MerchantRef, error) {
				return merchant.MerchantRef{
					MerchantID: owner, ContractingSubjectID: model.ExternalSubjectID{5},
					CommercialStatus: merchant.OperationalStatusActive, AggregateVersion: merchantVersion, ObservedAt: now,
					MerchantType: &individual, BaseRegistration: &registered, HasPhysicalOutlet: &hasPhysicalOutlet,
				}, nil
			},
			func(_ context.Context, _ model.ExternalMerchantID, _ model.ExternalSalesChannelID) (model.SalesChannelSnapshot, error) {
				return channel, nil
			},
			func(_ context.Context, _ model.ExternalMerchantID) (model.SettlementDestinationReference, error) {
				return destination, nil
			},
			func() time.Time { return now },
		)
	}
	out, err := read()
	require.NoError(t, err)
	require.NoError(t, out.ValidatePublicationFor(scope, point, activation, now))
	require.Error(t, out.ValidateFor(scope, point, now), "a publication proof cannot be used to activate a point")

	// Opening a physical outlet advances the Merchant reference, but does not
	// invalidate an already active online point with unchanged legal ownership,
	// channel destination and settlement destination.
	hasPhysicalOutlet = true
	merchantVersion++
	out, err = read()
	require.NoError(t, err)
	require.NoError(t, out.ValidatePublicationFor(scope, point, activation, now))

	destination.Version++
	out, err = read()
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	require.Empty(t, out)
}
