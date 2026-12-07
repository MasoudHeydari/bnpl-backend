package merchantpaymentlink

import (
	"context"

	corelog "github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/task"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantpaymentlinkuc"
)

// ExpireDue returns a task job that expires retiring payment-link versions
// whose grace window has elapsed.
func ExpireDue(
	logger corelog.Logger,
	uc *merchantpaymentlinkuc.UseCase,
) task.Job {
	return func(ctx context.Context) error {
		output, err := uc.ExpireDue(ctx, merchantpaymentlinkuc.ExpireDueInput{})
		if err != nil {
			return err
		}

		logger.With(
			"expired_count",
			output.ExpiredCount,
		).Info(
			corelog.Msg("expired due merchant payment links"),
		)

		return nil
	}
}
