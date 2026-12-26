package merchantsettlementuc

import (
	"context"
	"errors"
	"testing"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/stretchr/testify/require"
)

func TestPayoutManualReviewReason(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"local cancellation", context.Canceled, ""},
		{"deadline", context.DeadlineExceeded, ""},
		{"temporary unavailable or breaker open", extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassTransient, nil), ""},
		{"uncertain malformed write", extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassAmbiguous, nil), ""},
		{"aborted concurrency", extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassRetryableConcurrency, nil), ""},
		{"stale ownership", cerr.Conflict(errors.New("stale claim")), ""},
		{"temporary DB unavailable", cerr.ServiceUnavailable(errors.New("database temporarily unavailable")), ""},
		{"permission unauthenticated", extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentAuth, nil), "manual_review_permanent_auth"},
		{"permanent invalid", extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentInvalidInput, nil), "manual_review_permanent_invalid_input"},
		{"position ineligible or invalid destination", extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentFailedPrecondition, nil), "manual_review_permanent_failed_precondition"},
		{"not found", extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassNotFound, nil), "manual_review_not_found"},
		{"missing prerequisite", cerr.ResourceNotFound(nil), "manual_review_not_found"},
		{"idempotency", cerr.IdempotencyConflict(nil), repo.MerchantSettlementResultMismatch},
		{"conflicting receipt", cerr.Conflict(commandreceipt.ErrFinancialEvidenceConflict), repo.MerchantSettlementResultMismatch},
		{"exhausted", errors.Join(context.DeadlineExceeded, cerr.ServiceUnavailable(commandreceipt.ErrFinancialDispatchBudgetExhausted)), "manual_review_retry_budget_exhausted"},
		{"permanent on last send", errors.Join(extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentAuth, nil), cerr.ServiceUnavailable(commandreceipt.ErrFinancialDispatchBudgetExhausted)), "manual_review_permanent_auth"},
	} {
		t.Run(tc.name, func(t *testing.T) { require.Equal(t, tc.want, payoutManualReviewReason(tc.err)) })
	}
}
