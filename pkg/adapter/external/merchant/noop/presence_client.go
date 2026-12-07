package noop

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

var _ merchant.PresenceClient = (*PresenceClient)(nil)

// PresenceClient never fabricates a presence reference.
type PresenceClient struct{}

// NewPresenceClient constructs a fail-closed noop presence client.
func NewPresenceClient() *PresenceClient { return &PresenceClient{} }

func (*PresenceClient) GetPresence(
	context.Context,
	model.ExternalMerchantID,
	model.ExternalMerchantPresenceID,
) (merchant.PresenceRef, error) {
	return merchant.PresenceRef{}, merchant.ErrBlocked
}
