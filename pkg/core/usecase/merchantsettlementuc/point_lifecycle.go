package merchantsettlementuc

import (
	"bytes"
	"context"
	"encoding/json"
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
	client       extmerchantsettlement.BusinessSettlementClient
	providerCode string
}

// NewPointLifecycle requires a separately approved settlement provider code;
// the checkout collection provider is not a suitable default.
func NewPointLifecycle(
	pool repo.Pool,
	receipts repo.CommandReceipts,
	executions repo.FinancialCommandExecutions,
	clk clock.Clock,
	client extmerchantsettlement.BusinessSettlementClient,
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
	Journal    PointJournalKey
	ContractID model.ContractID
	Command    extmerchantsettlement.NewPositionCommand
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
	if intent.ContractID.IsZero() || !key.valid() || key.CommandID != input.RequestID || input.PositionID == uuid.Nil ||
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
		uuid.Nil,
		[]commandreceipt.ExecutionPrerequisite{commandreceipt.MerchantEntitlementPrerequisite(
			intent.ContractID,
			input.MerchantID,
			entitlementID,
			nil,
			"",
		)},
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
	Journal    PointJournalKey
	Position   PointPositionIntent
	ContractID model.ContractID
	// EntitlementID identifies this sale, not necessarily the sale that activated Position.
	EntitlementID model.ExternalMerchantEntitlementID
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
	positionEntitlementID, err := model.ParseExternalMerchantEntitlementID(position.Command.EntitlementID)
	if err != nil {
		return extmerchantsettlement.SettlementAcceptance{}, cerr.InvalidArgument(err)
	}

	position.Command.EntitlementID = positionEntitlementID.String()
	intent.Position = position
	if !key.valid() || !position.Journal.valid() ||
		key.CommandID == position.Journal.CommandID || key.CommandID == position.Journal.ReceiptID ||
		key.ReceiptID == position.Journal.CommandID || key.ReceiptID == position.Journal.ReceiptID ||
		key.CommandID == position.Command.PositionID || key.ReceiptID == position.Command.PositionID ||
		intent.ContractID.IsZero() || intent.EntitlementID.IsZero() || position.ContractID.IsZero() || intent.InstallmentID.IsZero() || intent.AmountMinor <= 0 ||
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

	// The receipt points to an accepted position, but the authoritative
	// execution row is checked again inside the final claim transaction.
	// The activation's original entitlement is deliberately NOT a dependency
	// of other sales using that same position.
	prerequisites := []commandreceipt.ExecutionPrerequisite{
		commandreceipt.MerchantEntitlementPrerequisite(
			intent.ContractID,
			position.Command.MerchantID,
			intent.EntitlementID,
			&intent.Destination,
			intent.Currency,
		),
		pointPositionPrerequisite(position, accepted),
	}

	request := extmerchantsettlement.SettlementCommand{
		RequestID:     key.CommandID,
		EntitlementID: intent.EntitlementID.String(),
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
	if slotID == key.CommandID || slotID == key.ReceiptID {
		return extmerchantsettlement.SettlementAcceptance{}, cerr.InvalidArgument(fmt.Errorf("%s: installment binding and command identities must be distinct", op))
	}

	return runPointCommand(
		ctx,
		w,
		key,
		pointPayoutCommand,
		pointPayoutReceipt,
		evidence,
		slotID,
		prerequisites,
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
	slotID uuid.UUID,
	prerequisites []commandreceipt.ExecutionPrerequisite,
	send func(context.Context) (T, error),
) (T, error) {
	const op = "merchantsettlementuc.runPointCommand"

	var zero T
	// The receipt is only a fast replay path. The dispatch transaction below
	// validates prerequisite rows, claims the immutable command, and binds
	// the installment/journal together before any external call.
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
		own := executionReceiptPrerequisite(key.CommandID, operation, intent, saved)
		guards := append(append([]commandreceipt.ExecutionPrerequisite(nil), prerequisites...), own)
		err = commandreceipt.RequireFinancialPrerequisites(ctx, w.pool, w.executions, guards)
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
			CommandID:     key.CommandID,
			Operation:     operation,
			Intent:        intent,
			Policy:        commandreceipt.NeverReplayAmbiguous,
			Clock:         w.clock,
			Prerequisites: prerequisites,
			BindDispatch: func(ctx context.Context, tx repo.Tx) error {
				bind := func(id uuid.UUID, kind string) error {
					_, err := commandreceipt.Run(
						ctx,
						w.receipts,
						tx,
						id,
						kind,
						intent,
						func() (I, error) { return intent, nil },
					)
					return err
				}

				// Receipt locks follow the execution row locks and are taken
				// in UUID byte order, even when two workers use distinct
				// requests for the same installment.
				if slotID != uuid.Nil && bytes.Compare(slotID[:], key.CommandID[:]) < 0 {
					if err := bind(slotID, "point_settlement.installment_binding"); err != nil {
						return err
					}

					return bind(key.CommandID, operation)
				}

				if err := bind(key.CommandID, operation); err != nil {
					return err
				}

				if slotID != uuid.Nil {
					return bind(slotID, "point_settlement.installment_binding")
				}

				return nil
			},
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

// pointPositionPrerequisite proves that the accepted position matches the exact
// activation command and receipt, not just a successful command of that kind.
func pointPositionPrerequisite(intent PointPositionIntent, accepted extmerchantsettlement.SettlementPosition) commandreceipt.ExecutionPrerequisite {
	return executionReceiptPrerequisite(intent.Journal.CommandID, pointPositionCommand, intent, accepted)
}

func executionReceiptPrerequisite[I, T any](id uuid.UUID, operation string, intent I, accepted T) commandreceipt.ExecutionPrerequisite {
	return commandreceipt.ExecutionPrerequisite{
		CommandID: id,
		Operation: operation,
		Validate: func(row repo.FinancialCommandExecution) error {
			const op = "merchantsettlementuc.executionReceiptPrerequisite"
			fingerprint, err := commandreceipt.Fingerprint(intent)
			if err != nil {
				return err
			}

			if row.Fingerprint != fingerprint {
				return cerr.IdempotencyConflict(fmt.Errorf("%s: execution input differs from receipt identity", op))
			}

			var persisted T
			err = json.Unmarshal(row.Result, &persisted)
			if err != nil {
				return cerr.ServiceUnavailable(fmt.Errorf("%s: invalid accepted execution result: %w", op, err))
			}

			actual, err := commandreceipt.Fingerprint(persisted)
			if err != nil {
				return err
			}

			expected, err := commandreceipt.Fingerprint(accepted)
			if err != nil {
				return err
			}

			if actual != expected {
				return cerr.IdempotencyConflict(fmt.Errorf("%s: accepted execution result differs from receipt", op))
			}

			return nil
		},
	}
}
