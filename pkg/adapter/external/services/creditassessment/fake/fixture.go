//go:build development

package fake

import (
	"fmt"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/external/services/fakereply"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

type outcome string

const (
	successOutcome     outcome = "success"
	emptyOutcome       outcome = "empty"
	expiredOutcome     outcome = "expired"
	unavailableOutcome outcome = "unavailable"
	timeoutOutcome     outcome = "timeout"
)

type customerFixture struct {
	ExternalCustomerID  model.ExternalCustomerID `yaml:"external_customer_id"`
	Jurisdiction        model.Jurisdiction       `yaml:"jurisdiction"`
	Outcome             outcome                  `yaml:"outcome"`
	ProviderReferenceID string                   `yaml:"provider_reference_id"`
	FetchedAgo          time.Duration            `yaml:"fetched_ago"`
	TTL                 time.Duration            `yaml:"ttl"`
	Signals             []signalFixture          `yaml:"signals"`
}

type signalFixture struct {
	Code         string         `yaml:"code"`
	Value        string         `yaml:"value"`
	Source       string         `yaml:"source"`
	ObservedAgo  *time.Duration `yaml:"observed_ago"`
	ExpiresAfter *time.Duration `yaml:"expires_after"`
}

func loadCustomers(path string) (map[model.ExternalCustomerID]customerFixture, error) {
	const op = "fake.loadCustomers"

	var document struct {
		Customers []customerFixture `yaml:"customers"`
	}

	err := fakereply.LoadDocument(path, &document)
	if err != nil {
		return nil, fmt.Errorf("%s: read fixture document: %w", op, err)
	}

	if len(document.Customers) == 0 {
		return nil, fmt.Errorf("%s: customers must contain at least one entry", op)
	}

	customers := make(map[model.ExternalCustomerID]customerFixture, len(document.Customers))
	for i, customer := range document.Customers {
		err := customer.validate()
		if err != nil {
			return nil, fmt.Errorf("%s: customers[%d]: %w", op, i, err)
		}

		if _, exists := customers[customer.ExternalCustomerID]; exists {
			return nil, fmt.Errorf("%s: customers[%d] duplicates an external customer id", op, i)
		}

		customers[customer.ExternalCustomerID] = customer
	}

	return customers, nil
}

func (f customerFixture) validate() error {
	const op = "fake.customerFixture.validate"

	if f.ExternalCustomerID.IsZero() || !f.Jurisdiction.IsSupported() {
		return fmt.Errorf("%s: external customer and supported jurisdiction are required", op)
	}

	if f.FetchedAgo < 0 {
		return fmt.Errorf("%s: fetched_ago must be nonnegative", op)
	}

	switch f.Outcome {
	case successOutcome, emptyOutcome:
		if f.TTL <= f.FetchedAgo || (f.Outcome == emptyOutcome) != (len(f.Signals) == 0) {
			return fmt.Errorf("%s: a fresh snapshot requires ttl greater than fetched_ago and a matching signal count", op)
		}

	case expiredOutcome:
		if f.TTL <= 0 || f.TTL > f.FetchedAgo || len(f.Signals) == 0 {
			return fmt.Errorf("%s: an expired snapshot requires signals and a positive ttl no greater than fetched_ago", op)
		}

	case unavailableOutcome, timeoutOutcome:
		if f.FetchedAgo != 0 || f.TTL != 0 || len(f.Signals) != 0 || f.ProviderReferenceID != "" {
			return fmt.Errorf("%s: error outcomes cannot define snapshot data", op)
		}

	default:
		return fmt.Errorf("%s: invalid outcome", op)
	}

	key := struct{ code, source string }{}
	seen := make(map[struct{ code, source string }]struct{}, len(f.Signals))
	for i, signal := range f.Signals {
		if strings.TrimSpace(signal.Code) == "" || strings.TrimSpace(signal.Value) == "" ||
			strings.TrimSpace(signal.Source) == "" {
			return fmt.Errorf("%s: signals[%d] requires code, value and source", op, i)
		}

		if (signal.ObservedAgo != nil && *signal.ObservedAgo < 0) ||
			(signal.ExpiresAfter != nil && *signal.ExpiresAfter < 0) {
			return fmt.Errorf("%s: signals[%d] offsets must be nonnegative", op, i)
		}

		key.code = signal.Code
		key.source = signal.Source
		if _, exists := seen[key]; exists {
			return fmt.Errorf("%s: signals[%d] duplicates a code and source", op, i)
		}

		seen[key] = struct{}{}
	}

	return nil
}
