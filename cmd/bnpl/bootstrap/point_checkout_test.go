package bootstrap

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
)

type testPointReadinessClient struct {
	extcheckoutpayment.Client
	seen        *model.ExternalMerchantID
	destination model.SettlementDestinationReference
}

func (c testPointReadinessClient) ReadSettlementDestination(
	_ context.Context,
	merchant model.ExternalMerchantID,
) (model.SettlementDestinationReference, error) {
	*c.seen = merchant
	return c.destination, nil
}

type testPointSalesChannelClient struct {
	extmerchant.SalesChannelReferenceClient
	seenMerchant *model.ExternalMerchantID
	seenChannel  *model.ExternalSalesChannelID
	reference    extmerchant.SalesChannelReference
}

func (c testPointSalesChannelClient) GetSalesChannel(
	_ context.Context,
	merchant model.ExternalMerchantID,
	channel model.ExternalSalesChannelID,
) (extmerchant.SalesChannelReference, error) {
	*c.seenMerchant = merchant
	*c.seenChannel = channel
	return c.reference, nil
}

func TestPointCheckoutUsesConfiguredExternalReaders(t *testing.T) {
	merchant := model.ExternalMerchantID{1}
	channel := model.ExternalSalesChannelID("test-channel")
	now := time.Unix(1, 0)
	destination := model.SettlementDestinationReference{
		ID: model.ExternalSettlementDestinationID{3}, Version: 2, ObservedAt: now,
	}
	reference := extmerchant.SalesChannelReference{
		ID: channel, MerchantID: merchant, Kind: model.SocialMediaSalesChannel,
		Version: 1, ObservedAt: now,
		Social: &extmerchant.SocialDestination{PlatformCode: "instagram", PlatformLabel: "اینستاگرام", AccountHandle: "test"},
	}
	var queriedFCMerchant, queriedMerchant model.ExternalMerchantID
	var queriedChannel model.ExternalSalesChannelID

	app := App{}
	_, err := app.PreparePointCheckoutCommitment(t.Context(), checkoutsessionuc.PointCommitmentInput{})
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "%v", err)

	app.External.CheckoutPaymentClient = testPointReadinessClient{seen: &queriedFCMerchant, destination: destination}
	app.External.MerchantSalesChannels = testPointSalesChannelClient{
		seenMerchant: &queriedMerchant, seenChannel: &queriedChannel, reference: reference,
	}
	sources, err := app.pointCheckoutCommitmentSources()
	require.NoError(t, err)

	snapshot, err := sources.Preparation.Review.ReadChannel(t.Context(), merchant, channel)
	require.NoError(t, err)
	require.Equal(t, merchant, queriedMerchant)
	require.Equal(t, channel, queriedChannel)
	require.Equal(t, "1", snapshot.ReferenceVersion)
	require.NotEmpty(t, snapshot.DestinationRevision)

	pinned, err := sources.Preparation.ReadSettlementDestination(t.Context(), merchant)
	require.NoError(t, err)
	require.Equal(t, merchant, queriedFCMerchant)
	require.Equal(t, destination, pinned)
}
