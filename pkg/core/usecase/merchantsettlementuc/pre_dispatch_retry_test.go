package merchantsettlementuc

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/stretchr/testify/require"
)

func TestPreDispatchRetryDelay(t *testing.T) {
	id := model.MerchantSettlementInstallmentID(uuid.MustParse("10000000-0000-0000-0000-000000000001"))
	bounds := []time.Duration{30, 60, 120, 240, 480, 960, 1920, 3600, 3600}
	for i, nominal := range bounds {
		nominal *= time.Second
		got := preDispatchRetryDelay(id, int64(i+1))
		require.GreaterOrEqual(t, got, nominal*4/5)
		require.LessOrEqual(t, got, nominal)
		require.Equal(t, got, preDispatchRetryDelay(id, int64(i+1)))
	}
	distinct := map[time.Duration]bool{}
	for i := range 32 {
		other := id
		other[15] = byte(i)
		delay := preDispatchRetryDelay(other, math.MaxInt64)
		require.GreaterOrEqual(t, delay, time.Hour*4/5)
		require.LessOrEqual(t, delay, time.Hour)
		distinct[delay] = true
	}
	require.Greater(t, len(distinct), 1, "jitter must remain effective at capped delay")
	require.EqualValues(t, math.MaxInt64, nextPreDispatchAttempt(math.MaxInt64))
	require.EqualValues(t, math.MaxInt64, nextPreDispatchAttempt(math.MaxInt64-1))
	require.EqualValues(t, 1, nextPreDispatchAttempt(0))
	require.Equal(t, preDispatchRetryDelay(id, 1), preDispatchRetryDelay(id, math.MinInt64))
}

func TestPreDispatchReleaseClassification(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name string
		err  error
		ctx  context.Context
		want preDispatchRelease
	}{
		{"worker shutdown", context.Canceled, ctx, preDispatchRelease{}},
		{"FC deadline", context.DeadlineExceeded, context.Background(), preDispatchRelease{retryReason: "pre_dispatch_retry_dependency_timeout", countFailure: true}},
		{"transient", extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassTransient, nil), context.Background(), preDispatchRelease{retryReason: "pre_dispatch_retry_transient", countFailure: true}},
		{"ambiguous", extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassAmbiguous, nil), context.Background(), preDispatchRelease{retryReason: "pre_dispatch_retry_ambiguous", countFailure: true}},
		{"concurrency", extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassRetryableConcurrency, nil), context.Background(), preDispatchRelease{retryReason: "pre_dispatch_retry_retryable_concurrency"}},
		{"activation in progress", cerr.ServiceUnavailable(commandreceipt.ErrExecutionInProgress), context.Background(), preDispatchRelease{retryReason: "pre_dispatch_retry_execution_in_progress"}},
		{"domain conflict", cerr.Conflict(errors.New("ownership lost")), context.Background(), preDispatchRelease{}},
		{"db unavailable", cerr.ServiceUnavailable(errors.New("temporary")), context.Background(), preDispatchRelease{retryReason: "pre_dispatch_retry_dependency_unavailable", countFailure: true}},
		{"permanent auth", cerr.Forbidden(nil), context.Background(), preDispatchRelease{reviewReason: "manual_review_permanent_auth"}},
		{"FC invalid", extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentInvalidInput, nil), context.Background(), preDispatchRelease{reviewReason: "manual_review_permanent_invalid_input"}},
		{"budget", commandreceipt.ErrFinancialDispatchBudgetExhausted, context.Background(), preDispatchRelease{reviewReason: "manual_review_retry_budget_exhausted"}},
	} {
		t.Run(tc.name, func(t *testing.T) { require.Equal(t, tc.want, classifyPreDispatchRelease(tc.ctx, tc.err)) })
	}
}
