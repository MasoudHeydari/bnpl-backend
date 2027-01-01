package contract

import (
	"context"

	corelog "github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/task"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"
)

// PaymentPendingExpiry returns a task job that expires due payment_pending contracts
// and recovers confirmed Point purchases whose upfront payment already failed.
func PaymentPendingExpiry(
	logger corelog.Logger,
	uc *contractuc.UseCase,
	checkoutUC *checkoutsessionuc.UseCase,
) task.Job {
	return func(ctx context.Context) error {
		output, err := uc.ExpireDuePaymentPendingContracts(ctx)
		if err != nil {
			return err
		}

		logger.With(
			"expired_contract_count",
			output.ExpiredContractCount,
			"expired_installment_count",
			output.ExpiredInstallmentCount,
			"canceled_charge_count",
			output.CanceledChargeCount,
		).Info(
			corelog.Msg("expired due payment pending contracts"),
		)

		recovered, recoverErr := checkoutUC.RecoverConfirmedPointTerminalUpfrontFailures(ctx)
		if recoverErr != nil {
			return recoverErr
		}

		if recovered > 0 {
			logger.With("recovered_contract_count", recovered).Info(
				corelog.Msg("recovered confirmed point contracts after definitive unsuccessful upfront payment"),
			)
		}

		return nil
	}
}
