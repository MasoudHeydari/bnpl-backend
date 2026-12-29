package noop

import (
	"context"
	"errors"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

var _ extcheckoutpayment.Client = (*Client)(nil)

// Client does not simulate or claim to perform Financial Core checkout operations.
type Client struct{}

// New constructs a disabled Financial Core checkout client.
func New() *Client {
	return &Client{}
}

// PrepareCollectionObligation fails closed while the integration is disabled.
func (c *Client) PrepareCollectionObligation(
	_ context.Context,
	_ extcheckoutpayment.PrepareCollectionObligationInput,
) (extcheckoutpayment.PrepareCollectionObligationResult, error) {
	return extcheckoutpayment.PrepareCollectionObligationResult{}, cerr.ExternalServiceUnavailable(errors.New("Financial Core checkout integration is disabled"))
}

// CreateCheckoutPayment fails closed while the integration is disabled.
func (c *Client) CreateCheckoutPayment(
	_ context.Context,
	_ extcheckoutpayment.CreateCheckoutPaymentInput,
) (extcheckoutpayment.CreateCheckoutPaymentResult, error) {
	return extcheckoutpayment.CreateCheckoutPaymentResult{}, cerr.ExternalServiceUnavailable(errors.New("Financial Core checkout integration is disabled"))
}

// GetPaymentStatus fails closed while the integration is disabled.
func (c *Client) GetPaymentStatus(
	_ context.Context,
	_ extcheckoutpayment.GetPaymentStatusInput,
) (extcheckoutpayment.GetPaymentStatusResult, error) {
	return extcheckoutpayment.GetPaymentStatusResult{}, cerr.ExternalServiceUnavailable(errors.New("Financial Core checkout integration is disabled"))
}

// RecordMerchantEntitlement fails closed while the integration is disabled.
func (c *Client) RecordMerchantEntitlement(
	_ context.Context,
	_ extcheckoutpayment.RecordMerchantEntitlementInput,
) (extcheckoutpayment.RecordMerchantEntitlementResult, error) {
	return extcheckoutpayment.RecordMerchantEntitlementResult{}, cerr.ExternalServiceUnavailable(errors.New("Financial Core checkout integration is disabled"))
}

// ReadSettlementDestination fails closed without a configured FC authority.
func (*Client) ReadSettlementDestination(context.Context, model.ExternalMerchantID) (model.SettlementDestinationReference, error) {
	return model.SettlementDestinationReference{}, cerr.ExternalServiceUnavailable(errors.New("Financial Core settlement readiness is disabled"))
}

// AdmitSepRetry fails closed while the integration is disabled.
func (*Client) AdmitSepRetry(context.Context, extcheckoutpayment.AdmitSepRetryInput) (model.SepRetryAdmission, error) {
	return model.SepRetryAdmission{}, cerr.ExternalServiceUnavailable(errors.New("Financial Core checkout integration is disabled"))
}

// CreateSepReplacementCheckout fails closed while the integration is disabled.
func (*Client) CreateSepReplacementCheckout(context.Context, extcheckoutpayment.CreateSepReplacementCheckoutInput) (extcheckoutpayment.CreateCheckoutPaymentResult, error) {
	return extcheckoutpayment.CreateCheckoutPaymentResult{}, cerr.ExternalServiceUnavailable(errors.New("Financial Core checkout integration is disabled"))
}
