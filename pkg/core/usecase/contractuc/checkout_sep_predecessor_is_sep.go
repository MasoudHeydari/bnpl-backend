package contractuc

import (
	"context"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// CheckoutSepPredecessorIsSEP reads the immutable command's provider, not a
// nullable attempt projection or the current configuration. A replacement
// reads its original authorized journal command through the same decoder used
// by recovery. This observation never grants a new admission.
func (uc *UseCase) CheckoutSepPredecessorIsSEP(ctx context.Context, contract model.Contract, attempt model.PaymentAttempt) (bool, error) {
	if attempt.ReplacementSepAdmissionCommandID == nil && len(attempt.FinancialSessionCreateRequest) == 0 {
		return false, nil
	}

	request, err := uc.checkoutSepPredecessorCommand(ctx, contract, attempt)
	if err != nil {
		return false, err
	}

	return request.ProviderCodeFrozen && request.ProviderCode == "sep", nil
}
