package merchantsettlement

import (
	"context"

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
	traceProvider trace.Provider,
) task.Job {
	return func(ctx context.Context) error {
		out, err := uc.ProcessDue(trace.EnsureIdentifiers(ctx, traceProvider))
		if err != nil {
			logger.With(
				"error",
				err.Error(),
				"claimed_count",
				out.Claimed,
				"sent_count",
				out.Sent,
			).Error(
				corelog.Msg("merchant settlement execution failed"),
			)

			return err
		}

		entry := logger.With(
			"claimed_count",
			out.Claimed,
			"sent_count",
			out.Sent,
			"succeeded_count",
			out.Succeeded,
			"failed_count",
			out.Failed,
			"released_count",
			out.Released,
			"unresolved_count",
			out.Unresolved,
			"mismatched_count",
			out.Mismatched,
		)

		if out.NotSupported {
			entry.Warn(corelog.Msg("merchant settlement not supported by financial core; nothing settled"))

			return nil
		}

		entry.Info(corelog.Msg("merchant settlement execution completed"))

		return nil
	}
}
