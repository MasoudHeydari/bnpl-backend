package collectionpayment

import (
	"fmt"
	"strings"

	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
)

// CreateInput is the complete immutable initial CollectionPayment command.
// Provider and URLs are selected by the server before the command is
// authorized; replay must retain the exact same plan, key and settings.
type CreateInput struct {
	Plan           collectionpayment.Plan
	IdempotencyKey string
	ProviderCode   string
	URLs           ReturnURLs
}

// Validate checks the command's durable identity and structural validity.
// Historical exact replay is not re-admitted against mutable policy.
func (i CreateInput) Validate() error {
	const op = "collectionpayment.CreateInput.Validate"
	if err := i.Plan.Validate(); err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	if err := ValidateFinancialCoreCollectionPayer(i.Plan.Payer); err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	if i.Plan.Payer != nil && (i.Plan.Payer.CustomerID == nil || *i.Plan.Payer.CustomerID != i.Plan.CustomerID) {
		return fmt.Errorf("%s: customer payer differs from obligor", op)
	}
	if strings.TrimSpace(i.IdempotencyKey) == "" || len(i.IdempotencyKey) > 256 ||
		strings.TrimSpace(i.ProviderCode) == "" || !i.URLs.IsComplete() {
		return fmt.Errorf("%s: idempotency key, provider and return URLs are required", op)
	}
	return nil
}
