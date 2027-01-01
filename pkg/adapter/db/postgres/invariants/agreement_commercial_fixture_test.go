//go:build development && integration

package invariants

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

var testAgreementContractingSubject = model.ExternalSubjectID(uuid.MustParse("b205fea4-fee9-4df5-b383-b47bd55d6a80"))

type merchantAgreementTestReference struct {
	merchant.ReferenceClient
}

func (merchantAgreementTestReference) GetMerchant(_ context.Context, id model.ExternalMerchantID) (merchant.MerchantRef, error) {
	return merchant.MerchantRef{
		MerchantID: id, ContractingSubjectID: testAgreementContractingSubject,
		TradeName: "Synthetic merchant", ObservedAt: time.Now().UTC(),
		CommercialStatus: merchant.OperationalStatusActive, AggregateVersion: 1,
	}, nil
}
