package contractuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extcontractcancellation "github.com/parstis/bnpl-backend/pkg/core/external/contractcancellation"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const financingCancellationOperation = "financing_cancellation_apply"

// ErrCancellationPreflightIntegrity identifies unusable original recognition
// evidence. No financial command may be issued using these facts.
var ErrCancellationPreflightIntegrity = errors.New("cancellation recognition evidence requires review")

// The stable cancellation identity must never be changed to work around an
// unknown outcome. The product-side committed command is keyed by the contract.
func financingCancellationCommandID(contract model.Contract) uuid.UUID {
	if contract.CancellationFinancialCoreIdempotencyKey == nil {
		return uuid.Nil
	}
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("financing_cancellation:"+*contract.CancellationFinancialCoreIdempotencyKey))
}

// cancellationCommandTx derives expected effects exclusively from the original
// authoritative recognition command and current frozen contract balance, never
// from a client-selected refund amount or an inferred FC receivable.
func cancellationCommandTx(ctx context.Context, tx repo.Tx, store repo.FinancialCommandExecutions, contract model.Contract) (extcontractcancellation.FinancingCancellationCommand, error) {
	const op = "contractuc.cancellationCommandTx"

	var zero extcontractcancellation.FinancingCancellationCommand
	if contract.CancellationFinancialCoreIdempotencyKey == nil || strings.TrimSpace(*contract.CancellationFinancialCoreIdempotencyKey) == "" ||
		contract.FinancialMerchantEntitlementID == nil || contract.FinancialMerchantEntitlementID.IsZero() {
		return zero, cerr.Conflict(fmt.Errorf("%s: %w: cancellation lacks original recognized entitlement or stable identity", op, ErrCancellationPreflightIntegrity))
	}
	row, err := commandreceipt.SuccessfulFinancialExecutionTx(ctx, tx, store, merchantEntitlementCommandID(contract.ID), merchantEntitlementOperation)
	if err != nil {
		return zero, err
	}
	var original extcheckoutpayment.RecordMerchantEntitlementInput
	var evidence commandreceipt.MerchantEntitlementEvidence
	if err := json.Unmarshal(row.ImmutableInput, &original); err != nil {
		return zero, fmt.Errorf("%s: %w: decode immutable input: %w", op, ErrCancellationPreflightIntegrity, err)
	}
	if err := json.Unmarshal(row.Result, &evidence); err != nil {
		return zero, fmt.Errorf("%s: %w: decode recognition result: %w", op, ErrCancellationPreflightIntegrity, err)
	}
	fingerprint, err := commandreceipt.Fingerprint(original)
	if err != nil {
		return zero, err
	}
	if fingerprint != row.Fingerprint || original.SourceType != financialSourceType || original.SourceID != contract.ID.String() ||
		original.SourceVersion == nil || *original.SourceVersion != *financialSourceVersion() ||
		evidence.MerchantEntitlementID != *contract.FinancialMerchantEntitlementID ||
		validateMerchantFundingRecognitionTime(evidence.RecognizedAt, contract.CreatedAt) != nil ||
		original.Currency != string(contract.Currency) || original.ReceivableAmountMinor <= 0 ||
		original.CollectedCashAmountMinor < 0 || uint64(original.ReceivableAmountMinor) != contract.RemainingPrincipalAmountMinor ||
		uint64(original.ReceivableAmountMinor) > contract.RequestedAmountMinor ||
		uint64(original.CollectedCashAmountMinor) != contract.RequestedAmountMinor-uint64(original.ReceivableAmountMinor) {
		return zero, cerr.Conflict(fmt.Errorf("%s: %w: original entitlement economics cannot establish a full financing cancellation", op, ErrCancellationPreflightIntegrity))
	}
	cmd := extcontractcancellation.FinancingCancellationCommand{
		SourceType: "bnpl_contract_cancellation", SourceID: financingCancellationCommandID(contract).String(), SourceVersion: 1,
		MerchantEntitlementID: contract.FinancialMerchantEntitlementID.String(),
		Expected:              extcontractcancellation.ExpectedCancellationEffects{Currency: contract.Currency, PrincipalMinor: uint64(original.ReceivableAmountMinor), UpfrontRefundMinor: uint64(original.CollectedCashAmountMinor)},
	}
	if err := cmd.Validate(); err != nil {
		return zero, fmt.Errorf("%s: %w: invalid cancellation command: %w", op, ErrCancellationPreflightIntegrity, err)
	}

	return cmd, nil
}

func committedCancellationReceiptTx(ctx context.Context, tx repo.Tx, store repo.FinancialCommandExecutions, contract model.Contract) (extcontractcancellation.FinancingCancellationReceipt, error) {
	var zero extcontractcancellation.FinancingCancellationReceipt
	cmd, err := cancellationCommandTx(ctx, tx, store, contract)
	if err != nil {
		return zero, err
	}
	row, err := commandreceipt.SuccessfulFinancialExecutionTx(ctx, tx, store, financingCancellationCommandID(contract), financingCancellationOperation)
	if err != nil {
		return zero, err
	}
	fp, err := commandreceipt.Fingerprint(cmd)
	if err != nil {
		return zero, err
	}
	if row.Fingerprint != fp {
		return zero, cerr.Conflict(fmt.Errorf("committed cancellation command identity changed"))
	}
	var receipt extcontractcancellation.FinancingCancellationReceipt
	if err := json.Unmarshal(row.Result, &receipt); err != nil {
		return zero, err
	}
	if err := receipt.Validate(cmd); err != nil {
		return zero, err
	}
	return receipt, nil
}
