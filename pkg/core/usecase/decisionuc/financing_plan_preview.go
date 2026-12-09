package decisionuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// CheckoutFinancingPreviewInput supplies the authoritative purchase context
// already resolved by the caller. Preview neither creates a decision nor
// reserves credit.
type CheckoutFinancingPreviewInput struct {
	Kind                 model.CreditKind
	Currency             model.Currency
	Amount               uint64
	OwnerID              model.CreditOwnerID
	MerchantID           model.MerchantProfileID
	Channel              model.PurchaseChannel
	MerchantJurisdiction model.Jurisdiction
}

// PreviewCheckoutFinancingPolicy selects the same managed policy and eligible
// financing plan as a new Decision. Historical offers are not re-evaluated
// through this method.
func (uc *UseCase) PreviewCheckoutFinancingPolicy(
	ctx context.Context,
	tx repo.Tx,
	input CheckoutFinancingPreviewInput,
) (checkout.Policy, error) {
	const op = "decisionuc.UseCase.PreviewCheckoutFinancingPolicy"

	// Preview runs inside a repeatable read-only snapshot, so it does not
	// need the origination membership row lock.
	if err := uc.jurisdictions.RequireOriginationEnabled(input.MerchantJurisdiction); err != nil {
		return nil, cerr.ServiceUnavailable(fmt.Errorf("%s: merchant jurisdiction: %w", op, err))
	}

	selected, _, err := uc.resolveCheckoutFinancingPlan(
		ctx,
		tx,
		input.Kind,
		input.Currency,
		input.Amount,
		input.OwnerID,
		input.MerchantID,
		input.Channel,
	)

	return selected, err
}

// AssessCheckoutCreditUse reads the customer-wide gates once for all
// product options within the existing read-only snapshot.
func (uc *UseCase) AssessCheckoutCreditUse(
	ctx context.Context,
	tx repo.Tx,
	customer model.CustomerProfile,
	currency model.Currency,
	now time.Time,
) error {
	return uc.newCreditUsageGuard.AssessNewCreditForCheckout(
		ctx,
		tx,
		customer,
		currency,
		now,
	)
}

// CheckCheckoutPreviewFees verifies that an otherwise qualifying candidate
// has complete customer fee policy without creating charges or evidence.
func (uc *UseCase) CheckCheckoutPreviewFees(
	ctx context.Context,
	tx repo.Tx,
	query policymanagementuc.CustomerFinancingFeeQuery,
) error {
	_, err := uc.managedRuntime.CurrentCustomerFinancingFees(ctx, tx, query)

	return err
}
