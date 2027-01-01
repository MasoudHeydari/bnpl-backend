package noop

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
)

// Client always returns ErrNotSupported so BNPL cannot invent settled money.
type Client struct{}

var _ merchantsettlement.Client = (*Client)(nil)

// New returns a fail-closed settlement client.
func New() *Client {
	return &Client{}
}

// Execute rejects all payouts until FC confirms the capability.
func (Client) Execute(context.Context, merchantsettlement.ExecuteInput) (merchantsettlement.ExecuteResult, error) {
	return merchantsettlement.ExecuteResult{}, merchantsettlement.ErrNotSupported
}

// GetStatus rejects lookups against an unsupported capability.
func (Client) GetStatus(context.Context, merchantsettlement.GetStatusInput) (merchantsettlement.GetStatusResult, error) {
	return merchantsettlement.GetStatusResult{}, merchantsettlement.ErrNotSupported
}

// Adjust rejects recovery instructions until FC confirms the capability.
func (Client) Adjust(context.Context, merchantsettlement.AdjustInput) (merchantsettlement.AdjustResult, error) {
	return merchantsettlement.AdjustResult{}, merchantsettlement.ErrNotSupported
}
