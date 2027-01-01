package checkoutsessionuc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"
)

type cancellationTestSerializationError struct{}

func (cancellationTestSerializationError) Error() string    { return "serialization failed" }
func (cancellationTestSerializationError) SQLState() string { return "40001" }

func TestCancellationLocalRetryClassDoesNotTreatFinancialConflictAsSuccess(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                  string
		started               bool
		startErr, finalizeErr error
		reason                string
		delay                 time.Duration
	}{
		{name: "expected ineligible", reason: "ineligible", delay: 30 * time.Second},
		{name: "durable saga started", started: true, reason: "pending_outcome", delay: 30 * time.Second},
		{name: "financial outcome unknown", startErr: cerr.ServiceUnavailable(commandreceipt.ErrFinancialResultPending), reason: "pending_outcome", delay: 30 * time.Second},
		{name: "integrity preflight", startErr: cerr.Conflict(contractuc.ErrCancellationPreflightIntegrity), reason: "integrity_review", delay: time.Hour},
		{name: "durable journal conflict", startErr: cerr.Conflict(commandreceipt.ErrFinancialEvidenceConflict), reason: "integrity_review", delay: time.Hour},
		{name: "command identity", startErr: cerr.IdempotencyConflict(errors.New("identity mismatch")), reason: "integrity_review", delay: time.Hour},
		{name: "serialization mapped conflict", startErr: cerr.Conflict(cancellationTestSerializationError{}), reason: "infrastructure", delay: 30 * time.Second},
		{name: "ordinary local conflict", startErr: cerr.Conflict(errors.New("settlement in progress")), reason: "local_conflict", delay: 30 * time.Second},
		{name: "context canceled", startErr: context.Canceled, reason: "infrastructure", delay: 30 * time.Second},
		{name: "finalize transaction failed", started: true, finalizeErr: errors.New("commit failed"), reason: "infrastructure", delay: 30 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reason, delay := pendingCancellationRetry(1, tc.started, tc.startErr, tc.finalizeErr)
			require.Equal(t, tc.reason, reason)
			require.Equal(t, tc.delay, delay)
		})
	}

	for _, tc := range []struct {
		generation int64
		delay      time.Duration
	}{
		{1, 30 * time.Second}, {2, time.Minute}, {3, 2 * time.Minute},
		{4, 4 * time.Minute}, {5, 5 * time.Minute}, {100000, 5 * time.Minute},
	} {
		require.Equal(t, tc.delay, cancellationRetryBackoff(tc.generation))
	}
}
