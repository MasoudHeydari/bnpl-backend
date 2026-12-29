package checkoutsessionuc

import (
	"context"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// checkoutSepDisclosureCandidate is not a grant. It identifies the exact
// BNPL predecessor for a fresh consent request; only FC decides eligibility.
// The command performs its complete locked ownership and economic checks again.
func (uc *UseCase) checkoutSepDisclosureCandidate(ctx context.Context, contract model.Contract, attempt model.PaymentAttempt, now time.Time) (*model.PaymentAttemptID, error) {
	if !contract.AllowsCheckoutPaymentInitiationAt(now) || contract.PayableNowAmountMinor == 0 ||
		contract.FinancialMerchantEntitlementID != nil || contract.SuccessfulFinancialPaymentAttemptID != nil ||
		!model.CheckoutSEPPredecessorHasUnresolvedEvidence(attempt) || attempt.ClosedBySepAdmissionCommandID != nil {
		return nil, nil
	}

	exactSEP, err := uc.contractUC.CheckoutSepPredecessorIsSEP(ctx, contract, attempt)
	if err != nil || !exactSEP {
		return nil, err
	}

	blocked, err := uc.contractUC.CheckoutSepActionBlocked(ctx, nil, attempt.ID)
	if err != nil || blocked {
		return nil, err
	}

	return &attempt.ID, nil
}

// checkoutSepReplacementCreated reports persisted successor handles only.
// It does not report bank outcome or infer failure from missing evidence.
func checkoutSepReplacementCreated(attempt model.PaymentAttempt) bool {
	return attempt.ReplacementSepAdmissionCommandID != nil &&
		attempt.FinancialPaymentIntentID != nil && strings.TrimSpace(*attempt.FinancialPaymentIntentID) != "" &&
		attempt.FinancialPaymentAttemptID != nil && strings.TrimSpace(*attempt.FinancialPaymentAttemptID) != ""
}
