package contractuc

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// This is a local-authority fence, not an FC admission decision. An expired
// previous bank session cannot authorize ordinary payment, but it also must
// not block an explicit FC admission request while the original commercial
// contract and its other financial fences remain valid.
func TestNewCheckoutSEPAdmissionDistinguishesContractAndOldSessionDeadline(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	intent, remoteAttempt, obligation := "intent", "attempt", "obligation"
	for _, minutes := range []int{5, 10, 15, 30, 31, 45, 60} {
		t.Run((time.Duration(minutes) * time.Minute).String(), func(t *testing.T) {
			expiry := start.Add(time.Duration(minutes) * time.Minute)
			oldExpiry := start.Add(5 * time.Minute)
			buyer := model.CustomerProfile{Status: model.ActiveCustomerStatus}
			contract := model.Contract{
				Status: model.PaymentPendingContractStatus, PayableNowAmountMinor: 100,
				ExpiresAt: expiry, FinancialPaymentExpiresAt: &oldExpiry,
			}
			predecessor := model.PaymentAttempt{
				ID: model.PaymentAttemptID{1}, Purpose: model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
				State: model.SubmittedPaymentAttemptState, FinancialPaymentIntentID: &intent,
				FinancialPaymentAttemptID: &remoteAttempt, FinancialCollectionObligationID: &obligation,
			}
			state := checkoutSepRetryContext{buyer: buyer, contract: contract, predecessor: predecessor, attempts: []model.PaymentAttempt{predecessor}}
			for _, now := range []time.Time{
				start.Add(4 * time.Minute), oldExpiry.Add(-time.Second), oldExpiry,
				start.Add(30*time.Minute - time.Second), start.Add(30 * time.Minute),
				start.Add(30*time.Minute + time.Second), expiry,
			} {
				err := requireNewCheckoutSepAuthority(state, now)
				if now.Before(expiry) {
					require.NoError(t, err, "local gate must not replace FC eligibility at %s", now)
				} else {
					require.Error(t, err, "the original Contract must not be extended")
				}

				require.Equal(t, now.Before(expiry) && now.Before(oldExpiry), contract.AllowsCheckoutPaymentInitiationAt(now), "ordinary payment deadline is unchanged")
			}
		})
	}
}
