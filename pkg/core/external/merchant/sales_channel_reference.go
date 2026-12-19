package merchant

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// SalesChannelReferenceClient is the BNPL consumer boundary for Merchant-owned
// sales channels. These operations are internal capabilities, not official RPC
// names. No real provider is wired until the provider contract is frozen.
type SalesChannelReferenceClient interface {
	GetSalesChannel(
		ctx context.Context,
		merchantID model.ExternalMerchantID,
		channelID model.ExternalSalesChannelID,
	) (model.SalesChannelSnapshot, error)
}
