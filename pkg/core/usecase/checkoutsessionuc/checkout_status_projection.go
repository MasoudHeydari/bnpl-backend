package checkoutsessionuc

import (
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// A linked checkout belongs to the contract lifecycle, not its original handoff TTL.
func projectedCheckoutStatus(session model.CheckoutSession, now time.Time) model.CheckoutSessionStatus {
	if session.Status == model.OpenCheckoutSessionStatus && session.ContractID == nil && session.IsExpiredAt(now) {
		return model.ExpiredCheckoutSessionStatus
	}

	return session.Status
}

// Only a resolved terminal failure permits a new payment attempt; a local
// cancellation or expiry alone does not establish an authoritative FC outcome.
func resolvedCheckoutPaymentFailure(attempt model.PaymentAttempt) bool {
	return attempt.FinancialOutcomeResolved && attempt.FinancialPaidAt == nil && attempt.AppliedAt == nil &&
		(attempt.State == model.FailedPaymentAttemptState || attempt.State == model.CanceledPaymentAttemptState)
}
