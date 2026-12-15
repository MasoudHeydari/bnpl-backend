package noop

import (
	"context"
	"errors"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/installmentpayment"
)

var _ installmentpayment.Client = (*Client)(nil)

// Client does not create simulated sessions for a disabled integration.
type Client struct{}

// New constructs a disabled installment payment client.
func New() *Client {
	return &Client{}
}

// CreateInstallmentPayment returns no session when the integration is disabled.
func (c *Client) CreateInstallmentPayment(
	_ context.Context,
	_ installmentpayment.CreateInstallmentPaymentInput,
) (installmentpayment.CreateInstallmentPaymentResult, error) {
	return installmentpayment.CreateInstallmentPaymentResult{}, cerr.ExternalServiceUnavailable(
		errors.New("installment payment integration is disabled"),
	)
}
