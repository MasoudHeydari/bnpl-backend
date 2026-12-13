//go:build development

package fake

import (
	"context"
	"fmt"
	"strings"

	"github.com/parstis/bnpl-backend/pkg/adapter/external/fakefixture"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/identityorg"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

var _ identityorg.OrganizationClient = (*Client)(nil)

type fixture struct {
	ExternalOrganizationID string             `yaml:"external_organization_id"`
	LegalName              string             `yaml:"legal_name"`
	DisplayName            string             `yaml:"display_name"`
	RegistrationID         string             `yaml:"registration_id"`
	Status                 identityorg.Status `yaml:"status"`
	AggregateVersion       int64              `yaml:"aggregate_version"`
}

// Client exposes an immutable Identity-owned reference snapshot.
type Client struct {
	organizations map[model.ExternalOrganizationID]identityorg.OrganizationRef
}

// New loads and validates the startup fixture.
func New(path string) (*Client, error) {
	const op = "fake.New"

	var data struct {
		Organizations []fixture `yaml:"organizations"`
	}

	err := fakefixture.Load(path, &data)
	if err != nil {
		return nil, fmt.Errorf("%s: load organization fixtures: %w", op, err)
	}

	if len(data.Organizations) == 0 {
		return nil, fmt.Errorf("%s: organizations must contain at least one entry", op)
	}

	organizations := make(map[model.ExternalOrganizationID]identityorg.OrganizationRef, len(data.Organizations))
	for i, entry := range data.Organizations {
		id, err := model.ParseExternalOrganizationID(entry.ExternalOrganizationID)
		if err != nil || id.IsZero() {
			return nil, fmt.Errorf("%s: organizations[%d] has invalid external organization id", op, i)
		}

		if _, exists := organizations[id]; exists {
			return nil, fmt.Errorf("%s: organizations[%d] duplicates an external organization id", op, i)
		}

		if !entry.Status.IsValid() || entry.AggregateVersion <= 0 ||
			strings.TrimSpace(entry.LegalName) == "" || strings.TrimSpace(entry.DisplayName) == "" ||
			strings.TrimSpace(entry.RegistrationID) == "" {
			return nil, fmt.Errorf("%s: organizations[%d] has missing or invalid reference fields", op, i)
		}

		organizations[id] = identityorg.OrganizationRef{
			ExternalID:       id,
			LegalName:        entry.LegalName,
			DisplayName:      entry.DisplayName,
			RegistrationID:   entry.RegistrationID,
			Status:           entry.Status,
			AggregateVersion: entry.AggregateVersion,
		}
	}

	return &Client{organizations: organizations}, nil
}

// GetOrganization returns the configured reference or the port's not-found error.
func (c *Client) GetOrganization(
	ctx context.Context,
	id model.ExternalOrganizationID,
) (identityorg.OrganizationRef, error) {
	if id.IsZero() {
		return identityorg.OrganizationRef{}, identityorg.ErrBlocked
	}

	if err := ctx.Err(); err != nil {
		return identityorg.OrganizationRef{}, cerr.ExternalServiceUnavailable(err)
	}

	organization, ok := c.organizations[id]
	if !ok {
		return identityorg.OrganizationRef{}, identityorg.ErrNotFound
	}

	return organization, nil
}
