package merchantsettlement

import (
	"context"
	"errors"

	corelog "github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/task"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantsettlementuc"
)

// Execution returns a job that pays due merchant settlement installments and
// reconciles sent ones. An unsupported Financial Core capability is logged as
// a warning, not a failure: nothing is marked settled and claims are released.
func Execution(
	logger corelog.Logger,
	uc *merchantsettlementuc.UseCase,
	lifecycle *merchantsettlementuc.SettlementLifecycle,
	traceProvider trace.Provider,
) task.Job {
	return func(ctx context.Context) error {
		ctx = trace.EnsureIdentifiers(ctx, traceProvider)
		out, err := uc.ProcessDue(ctx, lifecycle)
		// Preserve authoritative refund intake and status lookup, but do not
		// dispatch new recovery instructions before the Financial Core contract is ready.
		err = errors.Join(err, uc.ProcessAuthoritativeRefunds(ctx), uc.ReconcileRecoveries(ctx))
		entry := logger.With(
			"claimed_count",
			out.Claimed,
			"sent_count",
			out.Sent,
			"succeeded_count",
			out.Succeeded,
			"failed_count",
			out.Failed,
			"requested_count",
			out.Requested,
			"processing_count",
			out.Processing,
			"unknown_count",
			out.Unknown,
			"cancelled_count",
			out.Cancelled,
			"reversed_count",
			out.Reversed,
			"reconciled_count",
			out.Reconciled,
			"released_count",
			out.Released,
			"unresolved_count",
			out.Unresolved,
			"mismatched_count",
			out.Mismatched,
			"manual_review_count",
			out.ManualReview,
		)

		// A partial batch may have committed successful financial outcomes even
		// when another record or recovery fails. Keep those counters in the log.
		if err != nil {
			entry.With("error", err.Error()).Error(corelog.Msg("merchant settlement execution failed"))

			return err
		}

		if out.NotSupported {
			entry.Warn(corelog.Msg("merchant settlement not supported by financial core; nothing settled"))

			return nil
		}

		entry.Info(corelog.Msg("merchant settlement execution completed"))

		return nil
	}
}
