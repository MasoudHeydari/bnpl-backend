package noop

import (
	"context"
	"errors"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
)

var _ extcustomer.Resolver = (*Client)(nil)
var _ extcustomer.SubjectResolver = (*Client)(nil)

// Client does not simulate or claim to perform Customer Reference operations.
type Client struct{}

// New constructs a disabled Customer Reference client.
func New() *Client {
	return &Client{}
}

// ResolveByMobile fails closed while the integration is disabled.
func (c *Client) ResolveByMobile(
	_ context.Context,
	_ extcustomer.ResolveByMobileInput,
) (extcustomer.ResolveByMobileOutput, error) {
	return extcustomer.ResolveByMobileOutput{}, cerr.ExternalServiceUnavailable(errors.New("Customer Reference integration is disabled"))
}

// ResolveBySubject fails closed while the integration is disabled.
func (c *Client) ResolveBySubject(
	_ context.Context,
	_ extcustomer.ResolveBySubjectInput,
) (extcustomer.ResolveBySubjectOutput, error) {
	return extcustomer.ResolveBySubjectOutput{}, cerr.ExternalServiceUnavailable(errors.New("customer reference integration is disabled"))
}
