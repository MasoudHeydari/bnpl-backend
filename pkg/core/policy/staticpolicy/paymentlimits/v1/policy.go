package v1

import "github.com/parstis/bnpl-backend/pkg/core/model"

const (
	// PolicyVersion identifies the fixed contractual limits revision.
	PolicyVersion = "v1"

	// MaxPaymentAmountMinorIRR is 200 million tomans, expressed in rials.
	MaxPaymentAmountMinorIRR            uint64 = 2_000_000_000
	MaxCollectionItems                  int    = 100
	MaxComponentsPerItem                int    = 8
	MaxTotalComponents                  int    = 200
	MaxAllocationsPerComponent          int    = 8
	MaxTotalAllocations                 int    = 400
	MaxCollectionRequestBytes           int    = 256 * 1024
	MaxEstimatedCollectionResponseBytes int    = 512 * 1024
)

// ValidateAmount applies to the actual cash operation, not the financed amount
// or credit limit. Existing accepted historical evidence is not a new payment.
func ValidateAmount(currency model.Currency, amount uint64) error {
	if amount == 0 {
		return invalidAmountError()
	}

	maximum := model.MaxAmountMinor
	if currency == model.IRRCurrency {
		maximum = MaxPaymentAmountMinorIRR
	}

	if amount > maximum {
		return limitError("amount_minor", maximum)
	}

	return nil
}

// ValidateItemCount bounds a newly selected Collection.
func ValidateItemCount(count int) error {
	if count < 1 {
		return invalidCountError()
	}

	return checkMaximum("installment_ids", count, MaxCollectionItems)
}

// ValidateComponentCounts limits both one item and the aggregate.
func ValidateComponentCounts(item, total int) error {
	if err := checkMaximum("components_per_item", item, MaxComponentsPerItem); err != nil {
		return err
	}

	return checkMaximum("total_components", total, MaxTotalComponents)
}

// ValidateAllocationCounts limits both one component and the aggregate.
func ValidateAllocationCounts(component, total int) error {
	if err := checkMaximum("allocations_per_component", component, MaxAllocationsPerComponent); err != nil {
		return err
	}

	return checkMaximum("total_allocations", total, MaxTotalAllocations)
}

// ValidateRequestBytes checks a real serialized request size supplied by the
// transport adapter; the policy never imports generated messages.
func ValidateRequestBytes(size int) error {
	return checkMaximum("request_bytes", size, MaxCollectionRequestBytes)
}

// ValidateEstimatedResponseBytes is for an authoritative response estimate.
// Do not use a consumer-invented estimator or mistake it for actual size.
func ValidateEstimatedResponseBytes(size int) error {
	return checkMaximum("estimated_response_bytes", size, MaxEstimatedCollectionResponseBytes)
}

func checkMaximum(field string, actual, maximum int) error {
	if actual < 0 || actual > maximum {
		return limitError(field, uint64(maximum))
	}

	return nil
}
