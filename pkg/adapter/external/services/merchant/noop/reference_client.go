package noop

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

var _ merchant.ReferenceClient = (*ReferenceClient)(nil)

// ReferenceClient never fabricates a merchant or outlet reference.
type ReferenceClient struct{}

// NewReferenceClient constructs a fail-closed noop reference client.
func NewReferenceClient() *ReferenceClient { return &ReferenceClient{} }

func (*ReferenceClient) GetMerchant(context.Context, model.ExternalMerchantID) (merchant.MerchantRef, error) {
	return merchant.MerchantRef{}, merchant.ErrBlocked
}

func (*ReferenceClient) GetOutlet(
	context.Context,
	model.ExternalMerchantID,
	model.ExternalOutletID,
) (merchant.OutletRef, error) {
	return merchant.OutletRef{}, merchant.ErrBlocked
}

func (*ReferenceClient) ListMerchantOutlets(
	context.Context,
	model.ExternalMerchantID,
	uint32,
	string,
) (merchant.ListOutletsResult, error) {
	return merchant.ListOutletsResult{}, merchant.ErrBlocked
}

var _ merchant.SalesChannelReferenceClient = (*ReferenceClient)(nil)

func (*ReferenceClient) GetSalesChannel(
	context.Context,
	model.ExternalMerchantID,
	model.ExternalSalesChannelID,
) (merchant.SalesChannelReference, error) {
	return merchant.SalesChannelReference{}, merchant.ErrBlocked
}

func (*ReferenceClient) ListSalesChannels(
	context.Context,
	model.ExternalMerchantID,
	uint32,
	string,
) (merchant.ListSalesChannelsResult, error) {
	return merchant.ListSalesChannelsResult{}, merchant.ErrBlocked
}
