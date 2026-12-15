//go:build development

package fake

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/external/creditassessment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

var _ creditassessment.Client = (*Client)(nil)

// Client uses immutable scenarios keyed by CRS customer and jurisdiction.
type Client struct {
	clock     clock.Clock
	customers map[model.ExternalCustomerID]customerFixture
}

// New loads and validates the startup fixture before serving requests.
func New(path string, clk clock.Clock) (*Client, error) {
	const op = "fake.New"

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	customers, err := loadCustomers(path)
	if err != nil {
		return nil, fmt.Errorf("%s: load credit assessment fixtures: %w", op, err)
	}

	return &Client{
		clock:     clk,
		customers: customers,
	}, nil
}

// FetchSignals returns the explicit customer scenario or a semantic error.
// Internal profile IDs do not participate in an external customer lookup.
func (c *Client) FetchSignals(
	ctx context.Context,
	input creditassessment.FetchSignalsInput,
) (creditassessment.FetchSignalsResult, error) {
	const op = "fake.Client.FetchSignals"

	if err := ctx.Err(); err != nil {
		return creditassessment.FetchSignalsResult{}, err
	}

	if input.ExternalCustomerID.IsZero() || !input.Jurisdiction.IsSupported() {
		return creditassessment.FetchSignalsResult{}, cerr.InvalidArgument(
			fmt.Errorf("%s: external customer and supported jurisdiction are required", op),
		)
	}

	customer, ok := c.customers[input.ExternalCustomerID]
	if !ok || input.Jurisdiction != customer.Jurisdiction {
		return creditassessment.FetchSignalsResult{}, cerr.ResourceNotFound(fmt.Errorf("%s: customer not found", op))
	}

	switch customer.Outcome {
	case unavailableOutcome:
		return creditassessment.FetchSignalsResult{}, cerr.ExternalServiceUnavailable(
			fmt.Errorf("%s: credit assessment provider unavailable", op),
		)

	case timeoutOutcome:
		return creditassessment.FetchSignalsResult{}, cerr.ExternalServiceUnavailable(context.DeadlineExceeded)
	}

	now := c.clock.Now()
	fetchedAt := c.clock.Add(now, -customer.FetchedAgo)
	result := creditassessment.FetchSignalsResult{
		Provider:  "fake",
		FetchedAt: fetchedAt.UTC(),
		ExpiresAt: c.clock.Add(fetchedAt, customer.TTL).UTC(),
		Signals:   make([]creditassessment.Signal, 0, len(customer.Signals)),
	}

	if customer.ProviderReferenceID != "" {
		reference := customer.ProviderReferenceID
		result.ProviderReferenceID = &reference
	}

	for _, template := range customer.Signals {
		signal := creditassessment.Signal{
			Code:   template.Code,
			Value:  template.Value,
			Source: template.Source,
		}

		if template.ObservedAgo != nil {
			observedAt := c.clock.Add(fetchedAt, -*template.ObservedAgo).UTC()
			signal.ObservedAt = &observedAt
		}

		if template.ExpiresAfter != nil {
			expiresAt := c.clock.Add(fetchedAt, *template.ExpiresAfter).UTC()
			signal.ExpiresAt = &expiresAt
		}

		result.Signals = append(result.Signals, signal)
	}

	return result, nil
}
