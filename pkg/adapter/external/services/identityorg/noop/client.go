package noop

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/external/identityorg"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

var _ identityorg.OrganizationClient = (*Client)(nil)

// Client reports no organizations when the integration is disabled.
type Client struct{}

// New constructs a fail-closed noop client.
func New() *Client {
	return &Client{}
}

// GetOrganization returns the reference port's not-found error.
func (c *Client) GetOrganization(
	_ context.Context,
	_ model.ExternalOrganizationID,
) (identityorg.OrganizationRef, error) {
	return identityorg.OrganizationRef{}, identityorg.ErrNotFound
}
