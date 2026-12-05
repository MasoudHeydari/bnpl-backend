package installmentrepaymentuc

import (
	"errors"

	extinstallmentpayment "github.com/parstis/bnpl-backend/pkg/core/external/installmentpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func resolveAndValidateRepaymentPayer(
	input CreatePaymentAttemptInput,
	debtorCustomerID model.CustomerID,
) (model.PayerRef, error) {
	payer, err := model.ResolvePayer(input.Payer, debtorCustomerID)
	if err != nil {
		return model.PayerRef{}, payerRefInvalidError()
	}

	if err := extinstallmentpayment.ValidateFinancialCoreRepaymentPayer(payer); err != nil {
		if errors.Is(err, extinstallmentpayment.ErrBusinessPartnerPayerNotSupported) {
			return model.PayerRef{}, businessPartnerPayerNotSupportedError()
		}

		return model.PayerRef{}, payerRefInvalidError()
	}

	if payer.Type == model.CustomerPayerType && *payer.CustomerID != debtorCustomerID {
		return model.PayerRef{}, payerRefInvalidError()
	}

	return payer, nil
}