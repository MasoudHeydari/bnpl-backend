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

// RequestCancellation refuses to fabricate Financial Core cancellation success.
//
// TODO(verification-cancellation): Integrate the future Financial Core
// FinancingCancellationService (ApplyFinancingCancellation and
// GetFinancingCancellationStatus) in a real adapter when its wire contract and
// committed receipt semantics are available. Keep this placeholder fail-closed;
// neither transport acknowledgement nor timeout establishes a financial result.
func (c *Client) RequestCancellation(
	_ context.Context,
	_ extcontractcancellation.RequestCancellationInput,
) (extcontractcancellation.RequestCancellationResult, error) {
	return extcontractcancellation.RequestCancellationResult{},
		extcontractcancellation.Permanent(extcontractcancellation.ErrNotSupported)
}
