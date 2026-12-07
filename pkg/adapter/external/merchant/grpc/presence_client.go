package grpc

import (
	"context"
	"fmt"
	"time"

	grpcclient "google.golang.org/grpc"

	"github.com/parstis/bnpl-backend/pkg/core/circuitbreaker"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const circuitMerchantPresence = "external.merchant.presence"

var _ merchant.PresenceClient = (*PresenceClient)(nil)

// PresenceClient will invoke Merchant Presence once the proposed
// MerchantPresenceService lands in gen/proto. Until then it fails closed.
//
// Contract proposal:
// doc/integration/merchant/contract/proto/parstis/merchant/reference/v1/merchant_presence.proto
type PresenceClient struct {
	timeout time.Duration
	breaker circuitbreaker.CircuitBreaker
}

// NewPresenceClient requires a connection, deadline, and shared circuit breaker.
// The connection is accepted for future wiring; the client currently fails
// closed because GetPresence is not generated into gen/proto yet.
func NewPresenceClient(
	conn grpcclient.ClientConnInterface,
	timeout time.Duration,
	breaker circuitbreaker.CircuitBreaker,
) (*PresenceClient, error) {
	const op = "grpc.NewPresenceClient"

	if conn == nil || timeout <= 0 || breaker == nil {
		return nil, fmt.Errorf("%s: connection, positive timeout and circuit breaker are required", op)
	}

	return &PresenceClient{
		timeout: timeout,
		breaker: breaker,
	}, nil
}

// GetPresence fails closed until Merchant Service ships the proposed RPC.
func (c *PresenceClient) GetPresence(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	presenceID model.ExternalMerchantPresenceID,
) (merchant.PresenceRef, error) {
	const op = "grpc.PresenceClient.GetPresence"

	if merchantID.IsZero() || presenceID.IsZero() {
		return merchant.PresenceRef{}, fmt.Errorf("%s: merchant and presence ids required: %w", op, merchant.ErrBlocked)
	}

	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	err := c.breaker.Execute(callCtx, circuitMerchantPresence, func(context.Context) error {
		return merchant.ErrBlocked
	})
	if err != nil {
		return merchant.PresenceRef{}, mapError(op, err)
	}

	return merchant.PresenceRef{}, fmt.Errorf(
		"%s: MerchantPresenceService.GetPresence is not available yet: %w",
		op,
		merchant.ErrBlocked,
	)
}
