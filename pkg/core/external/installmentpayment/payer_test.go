package installmentpayment_test

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	extinstallmentpayment "github.com/parstis/bnpl-backend/pkg/core/external/installmentpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestValidateFinancialCoreRepaymentPayer_CustomerOK(t *testing.T) {
	ref := model.CustomerPayerRef(model.CustomerID(uuid.New()))

	if err := extinstallmentpayment.ValidateFinancialCoreRepaymentPayer(ref); err != nil {
		t.Fatalf("customer payer: %v", err)
	}
}

func TestValidateFinancialCoreRepaymentPayer_RejectsBusinessPartner(t *testing.T) {
	ref := model.BusinessPartnerPayerRef(model.BusinessPartnerID(uuid.New()))

	err := extinstallmentpayment.ValidateFinancialCoreRepaymentPayer(ref)
	if !errors.Is(err, extinstallmentpayment.ErrBusinessPartnerPayerNotSupported) {
		t.Fatalf("expected not supported, got %v", err)
	}
}