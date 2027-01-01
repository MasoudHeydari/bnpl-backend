package merchantsettlementuc

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const preDispatchRetryPrefix = "pre_dispatch_retry_"

// preDispatchRetryDelay returns the nominal exponential upper bound with downward
// jitter in [80%,100%]. The bound applies even at the one-hour cap.
func preDispatchRetryDelay(id model.MerchantSettlementInstallmentID, attempt int64) time.Duration {
	var base time.Duration
	switch {
	case attempt <= 1:
		base = 30 * time.Second

	case attempt >= 8:
		base = time.Hour

	default:
		base = (30 * time.Second) << uint(attempt-1)
	}
	var key [24]byte
	copy(key[:16], id[:])
	binary.BigEndian.PutUint64(key[16:], uint64(max(1, attempt)))
	digest := sha256.Sum256(key[:])
	// Work in seconds to stay exact after database timestamp normalization.
	window := uint64(base / time.Second / 5)
	return base - time.Duration(binary.BigEndian.Uint64(digest[:8])%(window+1))*time.Second
}

func nextPreDispatchAttempt(current int64) int64 {
	if current >= math.MaxInt64 {
		return math.MaxInt64
	}

	return current + 1
}

type preDispatchRelease struct {
	reviewReason string
	retryReason  string
	countFailure bool
}

// classifyPreDispatchRelease separates technical failures from local races
// and worker shutdown. A command in progress is deferred without consuming a
// dependency failure count; its durable financial command budget is unchanged.
func classifyPreDispatchRelease(ctx context.Context, err error) preDispatchRelease {
	if reason := payoutManualReviewReason(err); reason != "" {
		return preDispatchRelease{reviewReason: reason}
	}

	if cerr.IsCode(err, cerr.CodeUnauthorized) || cerr.IsCode(err, cerr.CodeForbidden) {
		return preDispatchRelease{reviewReason: "manual_review_permanent_auth"}
	}

	if cerr.IsCode(err, cerr.CodeValidationFailed) {
		return preDispatchRelease{reviewReason: "manual_review_permanent_invalid_input"}
	}

	if ctx.Err() != nil {
		return preDispatchRelease{}
	}

	if errors.Is(err, commandreceipt.ErrExecutionInProgress) {
		return preDispatchRelease{retryReason: preDispatchRetryPrefix + "execution_in_progress"}
	}

	var failure *extcheckoutpayment.ClassifiedFailure
	if errors.As(err, &failure) {
		if failure.Class == extcheckoutpayment.FailureClassRetryableConcurrency {
			return preDispatchRelease{retryReason: preDispatchRetryPrefix + string(failure.Class)}
		}

		if failure.Class.AllowsAutomaticRetry() {
			return preDispatchRelease{retryReason: preDispatchRetryPrefix + string(failure.Class), countFailure: true}
		}
	}

	// Context cancellation from the outbound call while the worker is still
	// active is an ambiguous dependency result, not a local service shutdown.
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return preDispatchRelease{retryReason: preDispatchRetryPrefix + "dependency_timeout", countFailure: true}

	case cerr.IsCode(err, cerr.CodeConflict):
		return preDispatchRelease{}

	case cerr.IsCode(err, cerr.CodeServiceUnavailable), cerr.IsCode(err, cerr.CodeExternalServiceUnavailable), cerr.IsCode(err, cerr.CodeTooManyRequests):
		return preDispatchRelease{retryReason: preDispatchRetryPrefix + "dependency_unavailable", countFailure: true}

	default:
		// Unexpected/unclassified technical failures must not monopolize the queue.
		// They defer rather than asserting a permanent financial result.
		return preDispatchRelease{retryReason: preDispatchRetryPrefix + "technical_failure", countFailure: true}
	}
}
