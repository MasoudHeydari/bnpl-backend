package noop

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/external/identityorg"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

var _ identityorg.OrganizationClient = (*Client)(nil)

// Client resolves organizations from a fixed in-memory set. With no
// organizations configured it always reports identityorg.ErrNotFound, which
// keeps the integration fail-closed.
type Client struct {
	organizations map[model.ExternalOrganizationID]identityorg.OrganizationRef
}

// New constructs a fail-closed noop client that reports every organization as
// not found.
func New() *Client {
	return &Client{}
}

// NewWithOrganizations constructs a noop client that resolves only the supplied
// organizations. It exists for tests and local fixtures; production wiring must
// use New or the gRPC client.
func NewWithOrganizations(organizations ...identityorg.OrganizationRef) *Client {
	known := make(map[model.ExternalOrganizationID]identityorg.OrganizationRef, len(organizations))
	for _, organization := range organizations {
		known[organization.ExternalID] = organization
	}

	return &Client{organizations: known}
}

// GetOrganization returns the configured organization or identityorg.ErrNotFound.
func (c *Client) GetOrganization(
	_ context.Context,
	externalOrganizationID model.ExternalOrganizationID,
) (identityorg.OrganizationRef, error) {
	organization, ok := c.organizations[externalOrganizationID]
	if !ok {
		return identityorg.OrganizationRef{}, identityorg.ErrNotFound
	}

	return organization, nil
}
