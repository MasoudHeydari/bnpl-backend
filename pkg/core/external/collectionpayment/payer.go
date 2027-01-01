package collectionpayment

import (
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ErrBusinessPartnerPayerNotSupported indicates CollectionPayment v1 cannot yet
// charge a business-partner payer. Prepare/Start must not proceed until FC
// publishes the payer-debtor extension.
var ErrBusinessPartnerPayerNotSupported = errors.New("business partner collection payer is not supported by Financial Core yet")

// ValidateFinancialCoreCollectionPayer ensures the plan payer is supported on
// today's FC contract.
func ValidateFinancialCoreCollectionPayer(payer *model.PayerRef) error {
	const op = "collectionpayment.ValidateFinancialCoreCollectionPayer"

	if payer == nil {
		return nil
	}

	if err := payer.Validate(); err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	if payer.Type == model.BusinessPartnerPayerType {
		return fmt.Errorf("%s: %w", op, ErrBusinessPartnerPayerNotSupported)
	}

	return nil
}