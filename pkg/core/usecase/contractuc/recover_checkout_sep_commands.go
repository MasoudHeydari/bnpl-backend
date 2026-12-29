package contractuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// RecoverCheckoutSepCommands resumes only exact dispatched operations and
// attaches committed receipts using the established exclusive-command path.
// The periodic reconciliation worker cannot authorize new admission or
// replacement, or transfer the customer's earlier consent.
func (uc *UseCase) RecoverCheckoutSepCommands(ctx context.Context, limit int) error {
	const op = "contractuc.UseCase.RecoverCheckoutSepCommands"
	if limit <= 0 || uc.financialExecutions == nil {
		return cerr.InvalidArgument(fmt.Errorf("%s: bounded command recovery required", op))
	}
	var rows []repo.FinancialCommandExecution
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var err error
			rows, err = uc.financialExecutions.ListRecoverableCheckoutSepExecutions(ctx, tx, uc.clock.Now().UTC(), limit, model.MaxFinancialSessionCreateAttempts)
			return err
		})
	})
	if err != nil {
		return err
	}

	var batchErr error
	for _, row := range rows {
		var recoverErr error
		switch row.Operation {
		case commandreceipt.CheckoutSepRetryAdmissionOperation:
			recoverErr = uc.recoverCheckoutSepAdmissionCommand(ctx, row)
		case checkoutSepReplacementOperation:
			recoverErr = uc.recoverCheckoutSepReplacementCommand(ctx, row)
		default:
			recoverErr = cerr.Conflict(fmt.Errorf("%s: unrelated command selected", op))
		}
		if recoverErr != nil {
			batchErr = errors.Join(batchErr, fmt.Errorf("%s: command %s: %w", op, row.CommandID, recoverErr))
		}
	}
	return batchErr
}

func (uc *UseCase) recoverCheckoutSepAdmissionCommand(ctx context.Context, row repo.FinancialCommandExecution) error {
	const op = "contractuc.UseCase.recoverCheckoutSepAdmissionCommand"
	var intent commandreceipt.CheckoutSepRetryIntent
	if err := json.Unmarshal(row.ImmutableInput, &intent); err != nil {
		return cerr.InternalError(fmt.Errorf("%s: decode admission: %w", op, err))
	}
	fingerprint, err := commandreceipt.Fingerprint(intent)
	if err != nil {
		return err
	}
	if row.CommandID != intent.Consent.OperationID || row.Fingerprint != fingerprint || row.Generation < 1 || row.HasFinancialConflict() {
		return cerr.Conflict(fmt.Errorf("%s: exact historical admission identity required", op))
	}

	admission, err := uc.admitCheckoutSepRetry(ctx, intent, denyNewSepRecoveryAuthority)
	if err != nil {
		return err
	}
	// A consumed result is historical evidence. It does not permit a fresh
	// replacement. The command journal retains it for operational recovery.
	if admission.Status != model.SepRetryRecordedUnconsumed {
		return nil
	}
	_, err = uc.bindCheckoutSepPredecessor(ctx, intent, admission)
	return err
}

func denyNewSepRecoveryAuthority(context.Context, repo.Tx, model.Contract, model.PaymentAttempt, model.CustomerProfile) error {
	return cerr.Conflict(fmt.Errorf("exact SEP command recovery cannot authorize a new financial operation"))
}

func (uc *UseCase) recoverCheckoutSepReplacementCommand(ctx context.Context, row repo.FinancialCommandExecution) error {
	const op = "contractuc.UseCase.recoverCheckoutSepReplacementCommand"
	var replacement checkoutSepReplacementIntent
	if err := json.Unmarshal(row.ImmutableInput, &replacement); err != nil {
		return cerr.InternalError(fmt.Errorf("%s: decode replacement: %w", op, err))
	}
	fingerprint, err := commandreceipt.Fingerprint(replacement)
	if err != nil {
		return err
	}
	if row.CommandID != checkoutSepReplacementCommandID(replacement.Request.AdmissionID) || row.Fingerprint != fingerprint || row.Generation < 1 || row.HasFinancialConflict() {
		return cerr.Conflict(fmt.Errorf("%s: exact historical replacement identity required", op))
	}

	var contract model.Contract
	var successor model.PaymentAttempt
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			attemptQ := uc.paymentAttempt.Tx(tx)
			predecessor, err := attemptQ.GetByIDWithItems(ctx, replacement.PredecessorID)
			if err != nil {
				return err
			}
			successor, err = attemptQ.GetByInstallmentIDAndIdempotencyKeyWithItems(ctx, predecessor.InstallmentID, replacement.Request.Checkout.IdempotencyKey)
			if err != nil {
				return err
			}
			if successor.RetryOfAttemptID == nil || *successor.RetryOfAttemptID != predecessor.ID ||
				successor.ReplacementSepAdmissionCommandID == nil || *successor.ReplacementSepAdmissionCommandID != replacement.AdmissionCommandID ||
				successor.ContractID != predecessor.ContractID {
				return cerr.Conflict(fmt.Errorf("%s: reserved successor differs from command", op))
			}
			contractQ := uc.contract.Tx(tx)
			contract, err = contractQ.GetByID(ctx, successor.ContractID)
			return err
		})
	})
	if err != nil {
		return err
	}
	if strings.TrimSpace(optionalStringValue(successor.FinancialPaymentIntentID)) != "" {
		return nil
	}

	// Replay the exact journal command. The existing recovery gate refuses
	// undispatched commands. No customer-action URL is returned by this job.
	if _, err := uc.recoverCheckoutSepReplacement(ctx, contract, successor); err != nil {
		// A committed response may arrive after the commercial deadline or
		// after another attempt accounted. Retain only authoritative handles
		// for further Get recovery, never reopen a payment or customer action.
		return uc.attachRecoveredSepHistoricalHandles(ctx, row.CommandID, contract, successor, replacement, err)
	}
	return nil
}
