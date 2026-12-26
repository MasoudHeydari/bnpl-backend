package merchantsettlementuc

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	pointPositionCommand = "point_settlement.activate_new_position"
	pointPositionReceipt = "point_settlement.accepted_position"
	pointPayoutCommand   = "point_settlement.request"
	pointPayoutReceipt   = "point_settlement.accepted_request"
)

// PointLifecycle journals the official FC commands without using the legacy
// settlement client. It cannot determine whether a position is new or which
// provider owns a route. Those authoritative inputs must precede composition.
type PointLifecycle struct {
	pool         repo.Pool
	receipts     repo.CommandReceipts
	executions   repo.FinancialCommandExecutions
	clock        clock.Clock
	client       extmerchantsettlement.PointClient
	providerCode string
}

// NewPointLifecycle requires a separately approved settlement provider code;
// the checkout collection provider is not a suitable default.
func NewPointLifecycle(
	pool repo.Pool,
	receipts repo.CommandReceipts,
	executions repo.FinancialCommandExecutions,
	clk clock.Clock,
	client extmerchantsettlement.PointClient,
	providerCode string,
) (*PointLifecycle, error) {
	const op = "merchantsettlementuc.NewPointLifecycle"

	if nilDependency(pool) || nilDependency(receipts) || nilDependency(executions) || nilDependency(clk) ||
		nilDependency(client) || providerCode == "" || strings.TrimSpace(providerCode) != providerCode {
		return nil, fmt.Errorf("%s: complete durable settlement dependency and approved routing configuration are required", op)
	}

	return &PointLifecycle{
		pool: pool, receipts: receipts, executions: executions, clock: clk, client: client, providerCode: providerCode,
	}, nil
}

// PointJournalKey pairs the first durable command with its independently
// journaled authoritative receipt. Replays always use both original IDs.
type PointJournalKey struct {
	CommandID uuid.UUID
	ReceiptID uuid.UUID
}

func (k PointJournalKey) valid() bool {
	return k.CommandID != uuid.Nil && k.ReceiptID != uuid.Nil && k.CommandID != k.ReceiptID
}

// PointPositionIntent is allowed only after explicit authority that this is a
// NEW position. A missing reference must not be interpreted as this intent.
type PointPositionIntent struct {
	Journal PointJournalKey
	Command extmerchantsettlement.NewPositionCommand
}

// ActivateNewPosition stores the exact first command before network I/O and
// then stores the correlated FC position version. A failed or ambiguous response
// cannot create a receipt. The caller must not retry permanent outcomes.
func (w *PointLifecycle) ActivateNewPosition(
	ctx context.Context,
	intent PointPositionIntent,
) (extmerchantsettlement.SettlementPosition, error) {
	const op = "merchantsettlementuc.PointLifecycle.ActivateNewPosition"

	key, input := intent.Journal, intent.Command
	entitlementID, err := model.ParseExternalMerchantEntitlementID(input.EntitlementID)
	if err != nil {
		return extmerchantsettlement.SettlementPosition{}, cerr.InvalidArgument(err)
	}

	input.EntitlementID = entitlementID.String()
	intent.Command = input
	if !key.valid() || key.CommandID != input.RequestID || input.PositionID == uuid.Nil ||
		input.PositionID == key.CommandID || input.PositionID == key.ReceiptID ||
		input.MerchantID.IsZero() || strings.TrimSpace(input.EntitlementID) == "" {
		return extmerchantsettlement.SettlementPosition{}, cerr.InvalidArgument(fmt.Errorf("%s: incomplete explicitly new position identity", op))
	}

	return runPointCommand(
		ctx,
		w,
		key,
		pointPositionCommand,
		pointPositionReceipt,
		intent,
		nil,
		func(ctx context.Context) (extmerchantsettlement.SettlementPosition, error) {
			result, err := w.client.ActivateNewPosition(ctx, input)
			if err != nil {
				return extmerchantsettlement.SettlementPosition{}, err
			}

			if result.ID != input.PositionID || result.Version != 2 {
				return extmerchantsettlement.SettlementPosition{}, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: position acceptance does not match the explicitly new command", op))
			}

			return result, nil
		},
	)
}

// PointPayoutIntent uses trusted original Contract/plan attribution, including
// the exact destination observed for checkout. It is not an HTTP input.
type PointPayoutIntent struct {
	Journal       PointJournalKey
	Position      PointPositionIntent
	ContractID    model.ContractID
	InstallmentID model.MerchantSettlementInstallmentID
	Destination   model.SettlementDestinationReference
	Currency      model.Currency
	AmountMinor   int64
}

// RequestSettlement uses only an already accepted position. No legacy payout,
// destination replacement, or position recreation is available on this path.
func (w *PointLifecycle) RequestSettlement(
	ctx context.Context,
	intent PointPayoutIntent,
) (extmerchantsettlement.SettlementAcceptance, error) {
	const op = "merchantsettlementuc.PointLifecycle.RequestSettlement"

	key, position := intent.Journal, intent.Position
	entitlementID, err := model.ParseExternalMerchantEntitlementID(position.Command.EntitlementID)
	if err != nil {
		return extmerchantsettlement.SettlementAcceptance{}, cerr.InvalidArgument(err)
	}

	position.Command.EntitlementID = entitlementID.String()
	intent.Position = position
	if !key.valid() || !position.Journal.valid() ||
		key.CommandID == position.Journal.CommandID || key.CommandID == position.Journal.ReceiptID ||
		key.ReceiptID == position.Journal.CommandID || key.ReceiptID == position.Journal.ReceiptID ||
		key.CommandID == position.Command.PositionID || key.ReceiptID == position.Command.PositionID ||
		intent.ContractID.IsZero() || intent.InstallmentID.IsZero() || intent.AmountMinor <= 0 ||
		!intent.Currency.IsValid() || !intent.Destination.IsValid() {
		return extmerchantsettlement.SettlementAcceptance{}, cerr.InvalidArgument(fmt.Errorf("%s: incomplete original point settlement binding", op))
	}

	accepted, found, err := commandreceipt.Read[extmerchantsettlement.SettlementPosition](
		ctx,
		w.pool,
		w.receipts,
		position.Journal.ReceiptID,
		pointPositionReceipt,
		position,
	)
	if err != nil {
		return extmerchantsettlement.SettlementAcceptance{}, err
	}

	if !found || accepted.ID != position.Command.PositionID || accepted.Version != 2 {
		return extmerchantsettlement.SettlementAcceptance{}, cerr.ServiceUnavailable(fmt.Errorf("%s: authoritative position receipt is unavailable", op))
	}

	err = commandreceipt.RequireNoFinancialConflict(
		ctx,
		w.pool,
		w.executions,
		position.Journal.CommandID,
		pointPositionCommand,
	)
	if err != nil {
		return extmerchantsettlement.SettlementAcceptance{}, err
	}

	request := extmerchantsettlement.SettlementCommand{
		RequestID:     key.CommandID,
		EntitlementID: position.Command.EntitlementID,
		MerchantID:    position.Command.MerchantID,
		AmountMinor:   intent.AmountMinor,
		Currency:      intent.Currency,
		SourceType:    "bnpl_contract",
		SourceID:      intent.ContractID.String(),
		SourceVersion: 1,
		Position:      accepted,
		Destination:   intent.Destination,
		ProviderCode:  w.providerCode,
	}
	evidence := pointPayoutCommandEvidence{Intent: intent, Request: request}

	// The installment may never be rerouted under a fresh request ID. This
	// local slot is separate from the FC request identity and survives restart.
	slotID := uuid.NewSHA1(uuid.NameSpaceOID, []byte("bnpl.point-settlement.installment.v1:"+intent.InstallmentID.String()))
	_, _, err = commandreceipt.RunInPool(
		ctx,
		w.pool,
		w.receipts,
		slotID,
		"point_settlement.installment_binding",
		evidence,
		func(_ context.Context, _ repo.Tx) (pointPayoutCommandEvidence, error) { return evidence, nil },
	)
	if err != nil {
		return extmerchantsettlement.SettlementAcceptance{}, err
	}

	return runPointCommand(
		ctx,
		w,
		key,
		pointPayoutCommand,
		pointPayoutReceipt,
		evidence,
		&commandreceipt.ExecutionPrerequisite{CommandID: position.Journal.CommandID, Operation: pointPositionCommand},
		func(ctx context.Context) (extmerchantsettlement.SettlementAcceptance, error) {
			result, err := w.client.RequestSettlement(ctx, request)
			if err != nil {
				return extmerchantsettlement.SettlementAcceptance{}, err
			}

			if strings.TrimSpace(result.AllocationID) == "" || strings.TrimSpace(result.PayoutID) == "" ||
				strings.TrimSpace(result.PayoutAttemptID) == "" {
				return extmerchantsettlement.SettlementAcceptance{}, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: incomplete Financial Core settlement acceptance", op))
			}

			return result, nil
		},
	)
}

type pointPayoutCommandEvidence struct {
	Intent  PointPayoutIntent
	Request extmerchantsettlement.SettlementCommand
}

func runPointCommand[T, I any](
	ctx context.Context,
	w *PointLifecycle,
	key PointJournalKey,
	operation string,
	receiptOperation string,
	intent I,
	prerequisite *commandreceipt.ExecutionPrerequisite,
	send func(context.Context) (T, error),
) (T, error) {
	const op = "merchantsettlementuc.runPointCommand"

	var zero T
	// Journal the first command even if the RPC response is lost. Changed
	// inputs under the same ID fail before any further call. Neither receipt
	// operation updates the old settlement installment to financially settled.
	_, _, err := commandreceipt.RunInPool(
		ctx,
		w.pool,
		w.receipts,
		key.CommandID,
		operation,
		intent,
		func(_ context.Context, _ repo.Tx) (I, error) { return intent, nil },
	)
	if err != nil {
		return zero, err
	}

	saved, found, err := commandreceipt.Read[T](
		ctx,
		w.pool,
		w.receipts,
		key.ReceiptID,
		receiptOperation,
		intent,
	)
	if err != nil {
		return zero, err
	}

	if found {
		err = commandreceipt.RequireNoFinancialConflict(ctx, w.pool, w.executions, key.CommandID, operation)
		if err != nil {
			return zero, err
		}

		return saved, nil
	}

	result, err := commandreceipt.RunExclusive(
		ctx,
		w.pool,
		w.executions,
		commandreceipt.ExecutionRequest{
			CommandID:    key.CommandID,
			Operation:    operation,
			Intent:       intent,
			Policy:       commandreceipt.NeverReplayAmbiguous,
			Clock:        w.clock,
			Prerequisite: prerequisite,
		},
		send,
	)
	if err != nil {
		return zero, err
	}

	saved, _, err = commandreceipt.RunInPool(
		ctx,
		w.pool,
		w.receipts,
		key.ReceiptID,
		receiptOperation,
		intent,
		func(_ context.Context, _ repo.Tx) (T, error) { return result, nil },
	)
	if err != nil {
		return zero, fmt.Errorf("%s: persist provider acceptance: %w", op, err)
	}

	return saved, nil
}
