package noop

import (
	"context"

	extcontractcancellation "github.com/parstis/bnpl-backend/pkg/core/external/contractcancellation"
)

// Client is a local-development placeholder for Financial Core contract
// cancellation. It never pretends a financial cancellation succeeded.
type Client struct{}

var _ extcontractcancellation.Client = (*Client)(nil)

// New constructs a noop contract cancellation client.
func New() *Client {
	return &Client{}
}

// Both operations refuse to fabricate financial evidence.
func (c *Client) ApplyFinancingCancellation(context.Context, extcontractcancellation.FinancingCancellationCommand) (extcontractcancellation.FinancingCancellationReceipt, error) {
	return extcontractcancellation.FinancingCancellationReceipt{}, extcontractcancellation.ErrNotSupported
}

func (c *Client) GetFinancingCancellationStatus(context.Context, extcontractcancellation.FinancingCancellationCommand) (extcontractcancellation.FinancingCancellationReceipt, error) {
	return extcontractcancellation.FinancingCancellationReceipt{}, extcontractcancellation.ErrNotSupported
}
