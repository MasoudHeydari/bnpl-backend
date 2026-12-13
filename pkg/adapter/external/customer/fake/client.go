//go:build development

package fake

import (
	"context"
	"fmt"
	"regexp"

	"github.com/parstis/bnpl-backend/pkg/adapter/external/fakefixture"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

var (
	_ customer.Resolver = (*Client)(nil)

	mobilePattern       = regexp.MustCompile(`^\+[1-9][0-9]{1,14}$`)
	nationalCodePattern = regexp.MustCompile(`^[0-9]{10}$`)
)

type fixture struct {
	MobileNumber       string          `yaml:"mobile_number"`
	ExternalCustomerID string          `yaml:"external_customer_id"`
	NationalCode       string          `yaml:"national_code"`
	Status             customer.Status `yaml:"status"`
	Outcome            string          `yaml:"outcome"`
}

// Client resolves explicitly configured mobile ownership without accessing BNPL.
type Client struct {
	customers map[string]reference
}

type reference struct {
	data        customer.ResolveByMobileOutput
	unavailable bool
}

// New loads the immutable reference snapshot used for local checkout and credit.
func New(path string) (*Client, error) {
	const op = "fake.New"

	var data struct {
		Customers []fixture `yaml:"customers"`
	}

	err := fakefixture.Load(path, &data)
	if err != nil {
		return nil, fmt.Errorf("%s: load customer fixtures: %w", op, err)
	}

	if len(data.Customers) == 0 {
		return nil, fmt.Errorf("%s: customers must contain at least one entry", op)
	}

	customers := make(map[string]reference, len(data.Customers))
	ids := make(map[model.ExternalCustomerID]struct{}, len(data.Customers))
	for i, entry := range data.Customers {
		if !mobilePattern.MatchString(entry.MobileNumber) || !nationalCodePattern.MatchString(entry.NationalCode) {
			return nil, fmt.Errorf("%s: customers[%d] requires canonical mobile and ten-digit national code", op, i)
		}

		id, err := model.ParseExternalCustomerID(entry.ExternalCustomerID)
		if err != nil || id.IsZero() {
			return nil, fmt.Errorf("%s: customers[%d] has invalid external customer id", op, i)
		}

		status, err := customer.ParseStatus(string(entry.Status))
		if err != nil {
			return nil, fmt.Errorf("%s: customers[%d] has invalid status", op, i)
		}

		if _, exists := customers[entry.MobileNumber]; exists {
			return nil, fmt.Errorf("%s: customers[%d] duplicates a mobile lookup key", op, i)
		}

		if _, exists := ids[id]; exists {
			return nil, fmt.Errorf("%s: customers[%d] duplicates an external customer id", op, i)
		}

		if entry.Outcome != "" && entry.Outcome != "unavailable" {
			return nil, fmt.Errorf("%s: customers[%d] has unsupported outcome", op, i)
		}

		ids[id] = struct{}{}
		customers[entry.MobileNumber] = reference{
			data: customer.ResolveByMobileOutput{
				ExternalCustomerID: id,
				Status:             status,
				NationalCode:       entry.NationalCode,
			},
			unavailable: entry.Outcome == "unavailable",
		}
	}

	return &Client{customers: customers}, nil
}

// ResolveByMobile returns only explicitly configured reference data.
func (c *Client) ResolveByMobile(
	ctx context.Context,
	input customer.ResolveByMobileInput,
) (customer.ResolveByMobileOutput, error) {
	const op = "fake.Client.ResolveByMobile"

	if err := ctx.Err(); err != nil {
		return customer.ResolveByMobileOutput{}, cerr.ExternalServiceUnavailable(err)
	}

	if !mobilePattern.MatchString(input.MobileE164) {
		return customer.ResolveByMobileOutput{}, cerr.InvalidArgument(
			fmt.Errorf("%s: canonical mobile is required", op),
		)
	}

	result, ok := c.customers[input.MobileE164]
	if !ok {
		return customer.ResolveByMobileOutput{}, cerr.ResourceNotFound(fmt.Errorf("%s: customer not found", op))
	}

	if result.unavailable {
		return customer.ResolveByMobileOutput{}, cerr.ExternalServiceUnavailable(
			fmt.Errorf("%s: simulated customer dependency unavailable", op),
		)
	}

	return result.data, nil
}
