package installmentpayment

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ErrBusinessPartnerPayerNotSupported indicates Financial Core cannot yet accept
// business-partner-funded installment payments. Adapters and use cases must fail
// closed; BNPL must not infer success locally.
var ErrBusinessPartnerPayerNotSupported = errors.New("business partner payer is not supported by Financial Core yet")

// ValidateFinancialCoreRepaymentPayer ensures the payer can be sent on current FC
// contracts. Phase 4 will relax this for organizational wallets.
func ValidateFinancialCoreRepaymentPayer(payer model.PayerRef) error {
	const op = "installmentpayment.ValidateFinancialCoreRepaymentPayer"

	if err := payer.Validate(); err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	if payer.Type == model.BusinessPartnerPayerType {
		return fmt.Errorf("%s: %w", op, ErrBusinessPartnerPayerNotSupported)
	}

	return nil
}

// BusinessPartnerPayerClient is the Phase-4 extension once FC exposes
// organizational payer wallets. Until then, adapters should implement only
// Client and return ErrBusinessPartnerPayerNotSupported from this method.
type BusinessPartnerPayerClient interface {
	Client

	// CreateInstallmentPaymentForBusinessPartner funds repayment from a partner
	// organization wallet. Not callable in production until FC coordination lands.
	CreateInstallmentPaymentForBusinessPartner(
		ctx context.Context,
		input CreateInstallmentPaymentInput,
		externalOrgID model.ExternalOrganizationID,
	) (CreateInstallmentPaymentResult, error)
}