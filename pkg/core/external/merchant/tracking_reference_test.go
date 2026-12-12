package merchant_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

type malformedMerchantClient struct {
	outletReferenceClient
	merchantRef merchant.MerchantRef
}

func (c malformedMerchantClient) GetMerchant(
	_ context.Context,
	_ model.ExternalMerchantID,
) (merchant.MerchantRef, error) {
	return c.merchantRef, nil
}

func TestTrackingReferenceDoesNotPersistMalformedResponses(t *testing.T) {
	t.Parallel()

	mid := model.ExternalMerchantID(uuid.New())
	oid := model.ExternalOutletID(uuid.New())
	outlet := admissibleOutlet(mid, oid)
	outlet.OutletID = model.ExternalOutletID(uuid.New())
	client, err := merchant.NewTrackingReference(
		malformedMerchantClient{
			outletReferenceClient: outletReferenceClient{outlet: outlet},
			merchantRef: merchant.MerchantRef{
				MerchantID:       mid,
				CommercialStatus: merchant.OperationalStatusActive,
				AggregateVersion: 0,
			},
		},
		mock.NewPool(t),
		mock.NewMerchantReferenceVersions(t),
	)
	require.NoError(t, err)

	ctx := context.Background()
	gotMerchant, err := client.GetMerchant(ctx, mid)
	require.ErrorIs(t, err, merchant.ErrProtocolFailure)
	require.Zero(t, gotMerchant)

	gotOutlet, err := client.GetOutlet(ctx, mid, oid)
	require.ErrorIs(t, err, merchant.ErrProtocolFailure)
	require.Zero(t, gotOutlet)
}
