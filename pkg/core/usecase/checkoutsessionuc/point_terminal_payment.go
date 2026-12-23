package checkoutsessionuc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// NewPointTerminalRecoveryUseCase wires the collaborators required to apply and
// recover confirmed Point upfront-payment terminal failures.
func NewPointTerminalRecoveryUseCase(
	pool repo.Pool,
	checkoutSession repo.CheckoutSession,
	customerProfile repo.CustomerProfile,
	contract repo.Contract,
	paymentAttempt repo.PaymentAttempt,
	installment repo.Installment,
	installmentCharge repo.InstallmentCharge,
	clk clock.Clock,
	expiryBatchSize int,
) (*UseCase, error) {
	const op = "checkoutsessionuc.NewPointTerminalRecoveryUseCase"

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if checkoutSession == nil {
		return nil, fmt.Errorf("%s: checkout session repository is required", op)
	}

	if customerProfile == nil {
		return nil, fmt.Errorf("%s: customer profile repository is required", op)
	}

	if contract == nil {
		return nil, fmt.Errorf("%s: contract repository is required", op)
	}

	if paymentAttempt == nil {
		return nil, fmt.Errorf("%s: payment attempt repository is required", op)
	}

	if installment == nil {
		return nil, fmt.Errorf("%s: installment repository is required", op)
	}

	if installmentCharge == nil {
		return nil, fmt.Errorf("%s: installment charge repository is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	if expiryBatchSize <= 0 {
		expiryBatchSize = 100
	}

	return &UseCase{
		pool:              pool,
		checkoutSession:   checkoutSession,
		customerProfile:   customerProfile,
		contract:          contract,
		paymentAttempt:    paymentAttempt,
		installment:       installment,
		installmentCharge: installmentCharge,
		clock:             clk,
		expiryBatchSize:   expiryBatchSize,
	}, nil
}

// ApplyPointUpfrontPaymentTerminalFailure terminates a confirmed Point purchase
// after Financial Core reports a definitive failed or canceled upfront payment
// without collection. Outlet retryable reopen is not used: a Point confirmation
// is immutable and a replacement PaymentAttempt is not created. The buyer may
// start a new Checkout. Timeout, missing receipts, and unknown statuses never
// reach this path.
//
// Lock order follows the payment-result path: customer, contract, installments,
// then every payment attempt, then the published Point session. Recovery must
// not invert that order.
func (uc *UseCase) ApplyPointUpfrontPaymentTerminalFailure(
	ctx context.Context,
	tx repo.Tx,
	contractID model.ContractID,
	now time.Time,
) error {
	const op = "checkoutsessionuc.UseCase.ApplyPointUpfrontPaymentTerminalFailure"

	if contractID.IsZero() {
		return cerr.InvalidArgument(fmt.Errorf("%s: contract id is required", op))
	}

	contractQ := uc.contract.Tx(tx)
	preview, err := contractQ.GetByID(ctx, contractID)
	if err != nil {
		return err
	}

	if preview.PointCheckoutSessionID == nil {
		return nil
	}

	customerQ := uc.customerProfile.Tx(tx)
	profile, err := customerQ.LockByID(ctx, preview.CustomerID)
	if err != nil {
		return fmt.Errorf("%s: lock customer: %w", op, err)
	}

	contractRow, err := contractQ.LockByID(ctx, contractID)
	if err != nil {
		return err
	}

	if contractRow.PointCheckoutSessionID == nil || contractRow.CustomerID != preview.CustomerID {
		return cerr.Conflict(fmt.Errorf("%s: locked contract identity changed", op))
	}

	if !contractRow.CreditOwnerID.IsZero() && profile.CreditOwnerID != contractRow.CreditOwnerID {
		return cerr.Conflict(fmt.Errorf("%s: credit owner does not match the locked customer", op))
	}

	installmentQ := uc.installment.Tx(tx)
	if _, err = installmentQ.LockByContractID(ctx, contractID); err != nil {
		return fmt.Errorf("%s: lock installments: %w", op, err)
	}

	paymentAttemptQ := uc.paymentAttempt.Tx(tx)
	attempts, err := paymentAttemptQ.LockAllByContractID(ctx, contractID)
	if err != nil {
		return fmt.Errorf("%s: lock payment attempts: %w", op, err)
	}

	pointQ, ok := uc.checkoutSession.Tx(tx).(repo.CheckoutSessionPointTxQueryer)
	if !ok {
		return cerr.InternalError(fmt.Errorf("%s: point checkout storage is not configured", op))
	}

	locked, err := pointQ.LockPublishedPointCheckoutByContractID(ctx, contractID)
	if err != nil {
		return fmt.Errorf("%s: lock published point checkout: %w", op, err)
	}

	claim, err := pointQ.ReadPointFinancialConfirmationByContract(ctx, contractID)
	if err != nil {
		return fmt.Errorf("%s: read financial confirmation: %w", op, err)
	}

	if claim.ContractID != contractID || claim.Source.SessionID != locked.Source.SessionID ||
		claim.DecisionID != locked.DecisionID || claim.Source.CustomerID != locked.Source.CustomerID ||
		claim.Source.MerchantProfileID != locked.Source.MerchantProfileID {
		return cerr.Conflict(fmt.Errorf("%s: financial confirmation does not match the locked checkout", op))
	}

	if !claim.BuyerSubjectID.IsZero() && profile.ExternalSubjectID != claim.BuyerSubjectID {
		return cerr.Conflict(fmt.Errorf("%s: buyer subject does not match the locked customer", op))
	}

	if contractRow.PointCheckoutSessionID == nil || *contractRow.PointCheckoutSessionID != locked.Source.SessionID ||
		contractRow.CustomerID != locked.Source.CustomerID || contractRow.DecisionID != locked.DecisionID ||
		contractRow.MerchantProfileID != locked.Source.MerchantProfileID {
		return cerr.Conflict(fmt.Errorf("%s: contract does not match the locked point checkout", op))
	}

	if contractRow.Status == model.CanceledContractStatus {
		return nil
	}

	if contractRow.Status != model.PaymentPendingContractStatus {
		return cerr.Conflict(fmt.Errorf("%s: contract status %q cannot be terminated after an unsuccessful upfront payment", op, contractRow.Status))
	}

	if pointContractHasCollectionOrEntitlement(contractRow) {
		return cerr.Conflict(fmt.Errorf("%s: contract already carries collection or entitlement evidence", op))
	}

	if err = requireResolvedUnsuccessfulPointUpfront(attempts); err != nil {
		return err
	}

	if _, err = contractQ.MarkCanceledFromPaymentPending(ctx, contractID, now, now); err != nil {
		return err
	}

	if _, err = installmentQ.ExpireOfferedByContractID(ctx, contractID, now); err != nil {
		return err
	}

	installmentChargeQ := uc.installmentCharge.Tx(tx)
	if _, err = installmentChargeQ.CancelOfferedByContractID(ctx, contractID, now); err != nil {
		return err
	}

	return nil
}

// RecoverConfirmedPointTerminalUpfrontFailures cancels previously persisted
// confirmed Point contracts that already have authoritative unsuccessful
// upfront-payment evidence. It does not age out unknown financial work.
func (uc *UseCase) RecoverConfirmedPointTerminalUpfrontFailures(ctx context.Context) (int, error) {
	const op = "checkoutsessionuc.UseCase.RecoverConfirmedPointTerminalUpfrontFailures"

	now := uc.clock.Now().UTC()
	limit := uc.expiryBatchSize
	if limit <= 0 {
		limit = 100
	}

	var contractIDs []model.ContractID
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			contractQ := uc.contract.Tx(tx)
			ids, listErr := contractQ.ListConfirmedPointTerminalUpfrontFailureContractIDs(ctx, limit)
			if listErr != nil {
				return listErr
			}

			contractIDs = ids
			return nil
		})
	})
	if err != nil {
		return 0, fmt.Errorf("%s: list recoverable contracts: %w", op, err)
	}

	recovered := 0
	var batchErr error
	for _, contractID := range contractIDs {
		if err := ctx.Err(); err != nil {
			batchErr = err
			break
		}

		recoverErr := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				return uc.ApplyPointUpfrontPaymentTerminalFailure(ctx, tx, contractID, now)
			})
		})
		if recoverErr != nil {
			stale, staleErr := uc.pointTerminalRecoveryBecameStale(ctx, contractID, recoverErr)
			if staleErr != nil {
				batchErr = errors.Join(
					batchErr,
					fmt.Errorf("%s: recheck contract %s: %w", op, contractID, staleErr),
					uc.deferPointTerminalRecovery(ctx, contractID, now),
				)
				continue
			}

			if stale {
				continue
			}

			batchErr = errors.Join(
				batchErr,
				fmt.Errorf("%s: recover contract %s: %w", op, contractID, recoverErr),
				uc.deferPointTerminalRecovery(ctx, contractID, now),
			)
			continue
		}

		recovered++
	}

	return recovered, batchErr
}

func (uc *UseCase) pointTerminalRecoveryBecameStale(
	ctx context.Context,
	contractID model.ContractID,
	recoverErr error,
) (bool, error) {
	if !cerr.IsCode(recoverErr, cerr.CodeConflict) {
		return false, nil
	}

	var contractRow model.Contract
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		contractQ := uc.contract.Conn(conn)
		row, getErr := contractQ.GetByID(ctx, contractID)
		if getErr != nil {
			return getErr
		}

		contractRow = row
		return nil
	})
	if err != nil {
		return false, err
	}

	return contractRow.Status != model.PaymentPendingContractStatus, nil
}

func (uc *UseCase) deferPointTerminalRecovery(
	ctx context.Context,
	contractID model.ContractID,
	now time.Time,
) error {
	const op = "checkoutsessionuc.UseCase.deferPointTerminalRecovery"

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			contractQ := uc.contract.Tx(tx)
			return contractQ.TouchPaymentPendingUpdatedAt(ctx, contractID, now)
		})
	})
	if err != nil {
		return fmt.Errorf("%s: defer contract %s: %w", op, contractID, err)
	}

	return nil
}

func pointContractHasCollectionOrEntitlement(contractRow model.Contract) bool {
	if contractRow.FinancialMerchantEntitlementID != nil && strings.TrimSpace(*contractRow.FinancialMerchantEntitlementID) != "" {
		return true
	}

	if contractRow.FinancialReceivableID != nil && strings.TrimSpace(*contractRow.FinancialReceivableID) != "" {
		return true
	}

	if contractRow.SuccessfulFinancialPaymentAttemptID != nil &&
		strings.TrimSpace(*contractRow.SuccessfulFinancialPaymentAttemptID) != "" {
		return true
	}

	return false
}

func requireResolvedUnsuccessfulPointUpfront(attempts []model.PaymentAttempt) error {
	const op = "checkoutsessionuc.requireResolvedUnsuccessfulPointUpfront"

	if len(attempts) == 0 {
		return cerr.Conflict(fmt.Errorf("%s: checkout payment attempt is missing", op))
	}

	sawCheckoutAttempt := false
	for _, attempt := range attempts {
		if attempt.Purpose == model.CheckoutFirstInstallmentFinancialCorePaymentPurpose {
			sawCheckoutAttempt = true
		}

		switch attempt.State {
		case model.FailedPaymentAttemptState, model.CanceledPaymentAttemptState:
			if !attempt.FinancialOutcomeResolved || attempt.FinancialPaidAt != nil || attempt.AppliedAt != nil {
				return cerr.Conflict(fmt.Errorf("%s: payment attempt %s is not a resolved unsuccessful outcome", op, attempt.ID))
			}

		default:
			return cerr.Conflict(fmt.Errorf("%s: payment attempt %s state %q is unresolved or successful", op, attempt.ID, attempt.State))
		}
	}

	if !sawCheckoutAttempt {
		return cerr.Conflict(fmt.Errorf("%s: checkout first-installment attempt is missing", op))
	}

	return nil
}
