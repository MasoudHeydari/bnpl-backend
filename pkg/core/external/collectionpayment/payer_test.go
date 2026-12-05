package collectionpayment_test

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestValidateFinancialCoreCollectionPayer_NilOK(t *testing.T) {
	if err := extcollection.ValidateFinancialCoreCollectionPayer(nil); err != nil {
		t.Fatalf("nil payer: %v", err)
	}
}

func TestValidateFinancialCoreCollectionPayer_RejectsBusinessPartner(t *testing.T) {
	ref := model.BusinessPartnerPayerRef(model.BusinessPartnerID(uuid.New()))

	err := extcollection.ValidateFinancialCoreCollectionPayer(&ref)
	if !errors.Is(err, extcollection.ErrBusinessPartnerPayerNotSupported) {
		t.Fatalf("expected not supported, got %v", err)
	}
}