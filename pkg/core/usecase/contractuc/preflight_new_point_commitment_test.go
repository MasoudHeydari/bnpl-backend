package contractuc

import (
	"context"
	"errors"
	"testing"
	"time"

	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestNewPointCommitmentPreflightSeparatesBuyerAndChannelRevocation(t *testing.T) {
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	buyer := model.CustomerProfile{
		ID: model.CustomerID{1}, ExternalSubjectID: model.ExternalSubjectID{2},
		ExternalCustomerID: model.ExternalCustomerID{3}, Status: model.ActiveCustomerStatus,
	}
	point := model.MerchantAcceptancePoint{
		ID: model.MerchantAcceptancePointID{4}, MerchantProfileID: model.MerchantProfileID{5},
		Status: model.PendingReadinessAcceptancePointStatus,
		SalesChannel: model.SalesChannelSnapshot{
			ID: "synthetic-social", ExternalMerchantID: model.ExternalMerchantID{6},
			Kind: model.SocialMediaSalesChannel, Status: model.ActiveSalesChannel,
			ReferenceVersion: "1", DestinationRevision: "same-destination", ObservedAt: now.Add(-time.Hour),
		},
	}
	source := model.PointCheckoutSource{
		SessionID: model.CheckoutSessionID{7}, CustomerID: buyer.ID, EvaluationGeneration: 1,
		MerchantProfileID: point.MerchantProfileID, AcceptancePointID: point.ID,
		PaymentLinkVersionID: model.MerchantPaymentLinkID{8},
	}
	nationalCode := "1000000014"
	channelUnavailable := errors.New("synthetic transport failure")
	for _, tt := range []struct {
		name                string
		revokeBuyer         bool
		buyerUnavailable    bool
		changedPerson       bool
		channelStatus       model.SalesChannelStatus
		channelError        error
		wantErr             error
		wantProviderFailure bool
	}{
		{name: "both references still current", channelStatus: model.ActiveSalesChannel},
		{name: "buyer link revoked after session", revokeBuyer: true, wantErr: extcustomer.ErrVerifiedEvidenceRequired},
		{name: "buyer now resolves to another person", changedPerson: true, wantErr: extcustomer.ErrVerifiedEvidenceRequired},
		{name: "temporary Customer outage is not revocation", buyerUnavailable: true, wantProviderFailure: true},
		{name: "merchant retires channel after session", channelStatus: "retired", wantErr: merchantadmission.ErrDenied},
		{name: "merchant no longer returns the channel", channelError: extmerchant.ErrReferenceNotFound, wantErr: merchantadmission.ErrDenied},
		{name: "temporary Merchant outage is not retirement", channelError: channelUnavailable, wantProviderFailure: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			resolver := mock.NewCustomerSubjectResolver(t)
			pool := mock.NewPool(t)
			profiles := mock.NewCustomerProfile(t)
			clk := mock.NewClock(t)
			uc := UseCase{customerSubjectResolver: resolver, customerProfile: profiles, pool: pool, clock: clk}
			out := extcustomer.ResolveBySubjectOutput{ExternalCustomerID: buyer.ExternalCustomerID, Status: extcustomer.ActiveStatus, NationalCode: &nationalCode}
			var buyerErr error
			if tt.revokeBuyer {
				out.NationalCode = nil
			}

			if tt.buyerUnavailable {
				out = extcustomer.ResolveBySubjectOutput{}
				buyerErr = cerr.ExternalServiceUnavailable(errors.New("synthetic Customer outage"))
			}

			resolver.EXPECT().ResolveBySubject(ctx, extcustomer.ResolveBySubjectInput{SubjectID: buyer.ExternalSubjectID}).Return(out, buyerErr).Once()
			if !tt.revokeBuyer && !tt.buyerUnavailable {
				conn := mock.NewConn(t)
				profileQ := mock.NewCustomerProfileConnQueryer(t)
				pool.EXPECT().Conn(ctx, testifymock.Anything).RunAndReturn(func(ctx context.Context, handler repo.ConnHandler) error {
					return handler(ctx, conn)
				}).Once()
				profiles.EXPECT().Conn(conn).Return(profileQ).Once()
				profileQ.EXPECT().MatchesNationalCode(ctx, buyer.ID, nationalCode).Return(!tt.changedPerson, nil).Once()
			}

			if tt.channelStatus != "" {
				clk.EXPECT().Now().Return(now).Once()
			}

			current := point.SalesChannel
			current.Status = tt.channelStatus
			current.ReferenceVersion = "2"
			current.ObservedAt = now
			channelCalls := 0
			readChannel := func(_ context.Context, merchantID model.ExternalMerchantID, channelID model.ExternalSalesChannelID) (model.SalesChannelSnapshot, error) {
				channelCalls++
				require.Equal(t, point.SalesChannel.ExternalMerchantID, merchantID)
				require.Equal(t, point.SalesChannel.ID, channelID)
				return current, tt.channelError
			}

			evidence, err := uc.PreflightNewPointCommitment(ctx, readChannel, source, buyer, point)
			switch {
			case tt.wantProviderFailure:
				require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable), "%v", err)

			case tt.wantErr != nil:
				require.ErrorIs(t, err, tt.wantErr)

			default:
				require.NoError(t, err)
				require.Equal(t, current, evidence)
			}

			if tt.revokeBuyer || tt.buyerUnavailable || tt.changedPerson {
				require.Zero(t, channelCalls)
			} else {
				require.Equal(t, 1, channelCalls)
			}
		})
	}
}
