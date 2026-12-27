package merchantsettlementuc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	positionActivationCommand    = "merchant_settlement.activate_new_position"
	positionActivationReceipt    = "merchant_settlement.accepted_position"
	settlementPayoutCommand      = "merchant_settlement.request"
	settlementPayoutReceipt      = "merchant_settlement.accepted_request"
	settlementWriteDispatchLimit = 8
)

// SettlementLifecycle journals official FC commands independent of sales
// channel. Financial Core owns the position scope and payment provider routing.
type SettlementLifecycle struct {
	pool         repo.Pool
	receipts     repo.CommandReceipts
	executions   repo.FinancialCommandExecutions
	clock        clock.Clock
	client       extmerchantsettlement.BusinessSettlementClient
	providerCode string
}

// NewSettlementLifecycle requires a separately approved settlement provider code;
// the checkout collection provider is not a suitable default.
func NewSettlementLifecycle(
	pool repo.Pool,
	receipts repo.CommandReceipts,
	executions repo.FinancialCommandExecutions,
	clk clock.Clock,
	client extmerchantsettlement.BusinessSettlementClient,
	providerCode string,
) (*SettlementLifecycle, error) {
	const op = "merchantsettlementuc.NewSettlementLifecycle"

	if nilDependency(pool) || nilDependency(receipts) || nilDependency(executions) || nilDependency(clk) ||
		nilDependency(client) || providerCode == "" || strings.TrimSpace(providerCode) != providerCode {
		return nil, fmt.Errorf("%s: complete durable settlement dependency and approved routing configuration are required", op)
	}

	return &SettlementLifecycle{
		pool: pool, receipts: receipts, executions: executions, clock: clk, client: client, providerCode: providerCode,
	}, nil
}

// SettlementJournalKey pairs the first durable command with its independently
// journaled authoritative receipt. Replays always use both original IDs.
type SettlementJournalKey struct {
	CommandID uuid.UUID
	ReceiptID uuid.UUID
}

func (k SettlementJournalKey) valid() bool {
	return k.CommandID != uuid.Nil && k.ReceiptID != uuid.Nil && k.CommandID != k.ReceiptID
}

const positionBindingOperation = "merchant_settlement.position_binding"
const positionRejectionOperation = "merchant_settlement.position_activation_rejected"

type positionActivationRejection struct {
	Reason extcheckoutpayment.FailureClass
}

func positionRejectionID(commandID uuid.UUID) uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("bnpl.merchant-settlement.activation-rejection.v1:"+commandID.String()))
}

func isActivationPrecondition(err error) bool {
	var failure *extcheckoutpayment.ClassifiedFailure
	return errors.As(err, &failure) && failure.Class == extcheckoutpayment.FailureClassPermanentFailedPrecondition
}

func storedActivationRejection(op string, reason extcheckoutpayment.FailureClass) error {
	return cerr.Conflict(extcheckoutpayment.NewFailure(
		reason,
		fmt.Errorf("%s: previous activation rejected; current eligible lookup is required", op),
	))
}

func positionBindingID(positionID uuid.UUID) uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("bnpl.merchant-settlement.position-binding.v1:"+positionID.String()))
}

// PositionActivationIntent is allowed only after an authoritative negative
// lookup. A missing reference must not be interpreted as this intent.
type PositionActivationIntent struct {
	Journal       SettlementJournalKey
	ContractID    model.ContractID
	Command       extmerchantsettlement.NewPositionCommand
	LookupOutcome extmerchantsettlement.PositionLookupOutcome
}

// authorizePositionActivation binds the exact first command and checks fresh
// commercial authority before network I/O. Previously authorized journal
// recovery retains its original identity and is not a new sale.
func (w *SettlementLifecycle) authorizePositionActivation(
	ctx context.Context,
	intent PositionActivationIntent,
	observation *PositionLookupEvidence,
	freshGuard func(context.Context, repo.Tx) error,
) (extmerchantsettlement.SettlementPosition, error) {
	const op = "merchantsettlementuc.SettlementLifecycle.ActivateNewPosition"

	key, input := intent.Journal, intent.Command
	entitlementID, err := model.ParseExternalMerchantEntitlementID(input.EntitlementID)
	if err != nil {
		return extmerchantsettlement.SettlementPosition{}, cerr.InvalidArgument(err)
	}

	input.EntitlementID = entitlementID.String()
	intent.Command = input
	if intent.LookupOutcome != "" && intent.LookupOutcome != extmerchantsettlement.PositionLookupNoActive {
		return extmerchantsettlement.SettlementPosition{}, cerr.InvalidArgument(fmt.Errorf("%s: invalid activation observation", op))
	}

	intent.LookupOutcome = extmerchantsettlement.PositionLookupNoActive
	if intent.ContractID.IsZero() || !key.valid() || key.CommandID != input.RequestID || input.PositionID == uuid.Nil ||
		input.PositionID == key.CommandID || input.PositionID == key.ReceiptID ||
		input.MerchantID.IsZero() || strings.TrimSpace(input.EntitlementID) == "" {
		return extmerchantsettlement.SettlementPosition{}, cerr.InvalidArgument(fmt.Errorf("%s: incomplete explicitly new position identity", op))
	}

	// An existing journal proves a first dispatch was bound under a valid
	// negative lookup. Recover that exact command, never replace its IDs.
	_, journaled, err := commandreceipt.Read[PositionActivationIntent](
		ctx,
		w.pool,
		w.receipts,
		key.CommandID,
		positionActivationCommand,
		intent,
	)
	if err != nil {
		return extmerchantsettlement.SettlementPosition{}, err
	}

	if !journaled {
		if freshGuard == nil {
			return extmerchantsettlement.SettlementPosition{}, cerr.Conflict(fmt.Errorf("%s: new position requires commercial authorization", op))
		}

		lookupIntent := PositionLookupIntent{
			ContractID: intent.ContractID, MerchantID: input.MerchantID, EntitlementID: entitlementID,
		}
		if observation == nil {
			observed, lookupErr := w.LookupPosition(ctx, lookupIntent)
			if lookupErr != nil {
				return extmerchantsettlement.SettlementPosition{}, lookupErr
			}

			observation = &observed
		}

		if observation.Intent != lookupIntent || !observation.Result.IsValid() ||
			observation.Result.Outcome != extmerchantsettlement.PositionLookupNoActive {
			return extmerchantsettlement.SettlementPosition{}, cerr.Conflict(fmt.Errorf("%s: authoritative lookup does not permit new position activation", op))
		}
	}

	slotID := positionBindingID(input.PositionID)
	if slotID == key.CommandID || slotID == key.ReceiptID {
		return extmerchantsettlement.SettlementPosition{}, cerr.InvalidArgument(fmt.Errorf("%s: position binding and command identities must be distinct", op))
	}

	rejectionID := positionRejectionID(key.CommandID)
	if rejectionID == key.CommandID || rejectionID == key.ReceiptID || rejectionID == slotID {
		return extmerchantsettlement.SettlementPosition{}, cerr.InvalidArgument(fmt.Errorf("%s: rejection identity must be distinct", op))
	}

	// Exact journal recovery is not a new authorization. Preserve its
	// existing execution budget and binding even if later commercial state
	// changes; a first Position write must pass the fresh domain fence.
	var domainGuard func(context.Context, repo.Tx) error
	if !journaled {
		domainGuard = freshGuard
	}

	return runSettlementCommand(
		ctx,
		w,
		key,
		positionActivationCommand,
		positionActivationReceipt,
		intent,
		settlementDispatchBinding{
			slotID: slotID, slotOperation: positionBindingOperation, policy: commandreceipt.ReplayExactIdempotent,
			domainGuard: domainGuard,
			guardID:     rejectionID,
			guard: func(ctx context.Context, tx repo.Tx) error {
				if err := w.receipts.Lock(ctx, tx, rejectionID); err != nil {
					return err
				}

				row, err := w.receipts.Get(ctx, tx, rejectionID)
				if cerr.IsCode(err, cerr.CodeResourceNotFound) {
					return nil
				}

				if err != nil {
					return err
				}

				fingerprint, err := commandreceipt.Fingerprint(intent)
				if err != nil {
					return err
				}

				rejection, err := commandreceipt.Decode[positionActivationRejection](row, positionRejectionOperation, fingerprint)
				if err != nil {
					return err
				}
				if !rejection.Reason.RequiresOperationalIntervention() {
					return cerr.Conflict(fmt.Errorf("%s: invalid activation rejection", op))
				}
				return storedActivationRejection(op, rejection.Reason)
			},
			persistFailure: func(ctx context.Context, tx repo.Tx, err error) error {
				var failure *extcheckoutpayment.ClassifiedFailure
				if !errors.As(err, &failure) || !failure.Class.RequiresOperationalIntervention() {
					return nil
				}

				_, saveErr := commandreceipt.Run(
					ctx,
					w.receipts,
					tx,
					rejectionID,
					positionRejectionOperation,
					intent,
					func() (positionActivationRejection, error) {
						return positionActivationRejection{Reason: failure.Class}, nil
					},
				)
				return saveErr
			},
		},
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
		nil,
	)
}

// SettlementPayoutIntent is derived from trusted contract and installment
// facts by the shared worker. The caller does not choose a Position.
type SettlementPayoutIntent struct {
	Journal       SettlementJournalKey
	MerchantID    model.ExternalMerchantID
	ContractID    model.ContractID
	EntitlementID model.ExternalMerchantEntitlementID
	InstallmentID model.MerchantSettlementInstallmentID
	Destination   model.SettlementDestinationReference
	Currency      model.Currency
	AmountMinor   int64
}

// requestSettlement resolves current FC authority for a new payout. An already
// dispatched payout reuses its exact durable input without another lookup.
func (w *SettlementLifecycle) requestSettlement(
	ctx context.Context,
	intent SettlementPayoutIntent,
	authorizePosition func(context.Context, repo.Tx) error,
	validateDomain func(context.Context, repo.Tx) error,
) (extmerchantsettlement.SettlementAcceptance, error) {
	const op = "merchantsettlementuc.SettlementLifecycle.RequestSettlement"

	var zero extmerchantsettlement.SettlementAcceptance
	key := intent.Journal
	if !key.valid() || intent.ContractID.IsZero() || intent.EntitlementID.IsZero() ||
		intent.MerchantID.IsZero() || intent.InstallmentID.IsZero() || intent.AmountMinor <= 0 ||
		!intent.Currency.IsValid() || !intent.Destination.IsValid() {
		return zero, cerr.InvalidArgument(fmt.Errorf("%s: incomplete settlement binding", op))
	}

	saleGuard := commandreceipt.MerchantEntitlementPrerequisite(
		intent.ContractID,
		intent.MerchantID,
		intent.EntitlementID,
		&intent.Destination,
		intent.Currency,
	)
	evidence, journaled, err := readImmutableReceipt[settlementPayoutCommandEvidence](
		ctx,
		w,
		key.CommandID,
		settlementPayoutCommand,
	)
	if err != nil {
		return zero, err
	}

	if !journaled {
		if authorizePosition == nil || validateDomain == nil {
			return zero, cerr.Conflict(fmt.Errorf("%s: new payout requires commercial authorization", op))
		}

		// Avoid even a Position activation for an invalid sale/destination.
		err = commandreceipt.RequireFinancialPrerequisites(ctx, w.pool, w.executions, []commandreceipt.ExecutionPrerequisite{saleGuard})
		if err != nil {
			return zero, err
		}

		observed, err := w.resolvePosition(ctx, PositionLookupIntent{
			ContractID: intent.ContractID, MerchantID: intent.MerchantID, EntitlementID: intent.EntitlementID,
		}, authorizePosition)
		if err != nil {
			return zero, err
		}

		owner, err := w.positionActivationOwner(ctx, observed)
		if err != nil {
			return zero, err
		}

		evidence = settlementPayoutCommandEvidence{
			Intent: intent, Lookup: observed, Activation: owner,
			Request: w.payoutCommand(intent, observed.Result.Position),
		}
	}

	// Reject changed economics even if the caller is reusing a request ID.
	want, err := commandreceipt.Fingerprint(intent)
	if err != nil {
		return zero, err
	}

	actual, err := commandreceipt.Fingerprint(evidence.Intent)
	if err != nil {
		return zero, err
	}

	cmd := w.payoutCommand(intent, evidence.Lookup.Result.Position)
	// The provider routing code is part of the original immutable wire
	// command. Deployment configuration changes apply only to new requests.
	if journaled {
		if evidence.Request.ProviderCode == "" || strings.TrimSpace(evidence.Request.ProviderCode) != evidence.Request.ProviderCode {
			return zero, cerr.IdempotencyConflict(fmt.Errorf("%s: invalid journaled provider code", op))
		}
		cmd.ProviderCode = evidence.Request.ProviderCode
	}
	expectedRequest, err := commandreceipt.Fingerprint(cmd)
	if err != nil {
		return zero, err
	}

	storedRequest, err := commandreceipt.Fingerprint(evidence.Request)
	if err != nil {
		return zero, err
	}

	if actual != want || storedRequest != expectedRequest ||
		evidence.Lookup.Intent != (PositionLookupIntent{ContractID: intent.ContractID, MerchantID: intent.MerchantID, EntitlementID: intent.EntitlementID}) ||
		evidence.Lookup.Result.Outcome != extmerchantsettlement.PositionLookupActive || !evidence.Lookup.Result.IsValid() {
		return zero, cerr.IdempotencyConflict(fmt.Errorf("%s: payout does not match immutable entitlement/position lookup", op))
	}

	prerequisites := []commandreceipt.ExecutionPrerequisite{saleGuard}
	if evidence.Activation != nil {
		prerequisites = append(prerequisites, activePositionConflictPrerequisite(*evidence.Activation, evidence.Lookup))
	}

	slotID := payoutBindingForInstallment(intent.InstallmentID)
	ownerSlot := positionBindingID(cmd.Position.ID)
	rejectionID := payoutRejectionID(key.CommandID)
	if rejectionID == slotID || rejectionID == ownerSlot || rejectionID == key.ReceiptID || rejectionID == key.CommandID {
		return zero, cerr.InvalidArgument(fmt.Errorf("%s: payout rejection identity is not distinct", op))
	}
	if slotID == key.CommandID || slotID == key.ReceiptID || ownerSlot == key.CommandID ||
		ownerSlot == key.ReceiptID || ownerSlot == slotID {
		return zero, cerr.InvalidArgument(fmt.Errorf("%s: settlement binding identities must be distinct", op))
	}

	return runSettlementCommand(
		ctx,
		w,
		key,
		settlementPayoutCommand,
		settlementPayoutReceipt,
		evidence,
		settlementDispatchBinding{
			slotID: slotID, slotOperation: "merchant_settlement.installment_binding", policy: commandreceipt.ReplayExactIdempotent,
			guardID: ownerSlot,
			guard: func(ctx context.Context, tx repo.Tx) error {
				return w.verifyPositionOwnerTx(ctx, tx, ownerSlot, evidence.Activation)
			},
			domainGuard:      validateDomain,
			rejectionGuardID: rejectionID,
			rejectionGuard: func(ctx context.Context, tx repo.Tx) error {
				return w.requirePayoutNotRejected(ctx, tx, rejectionID, evidence)
			},
			persistFailure: func(ctx context.Context, tx repo.Tx, err error) error {
				return w.persistPayoutRejection(ctx, tx, rejectionID, evidence, err)
			},
		},
		prerequisites,
		func(ctx context.Context) (extmerchantsettlement.SettlementAcceptance, error) {
			result, err := w.client.RequestSettlement(ctx, evidence.Request)
			accepted, valid := result.Normalize()
			if err != nil {
				return accepted, err
			}

			if !valid {
				return accepted, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: incomplete Financial Core settlement acceptance", op))
			}

			return accepted, nil
		},
		settlementAcceptanceEvidence,
	)
}

func (w *SettlementLifecycle) payoutCommand(
	intent SettlementPayoutIntent,
	position extmerchantsettlement.SettlementPosition,
) extmerchantsettlement.SettlementCommand {
	return extmerchantsettlement.SettlementCommand{
		RequestID: intent.Journal.CommandID, EntitlementID: intent.EntitlementID.String(), MerchantID: intent.MerchantID,
		AmountMinor: intent.AmountMinor, Currency: intent.Currency, SourceType: "bnpl_contract",
		SourceID: intent.ContractID.String(), SourceVersion: 1, Position: position,
		Destination: intent.Destination, ProviderCode: w.providerCode,
	}
}

func settlementAcceptanceEvidence(a extmerchantsettlement.SettlementAcceptance) map[string]any {
	facts := map[string]any{}
	if a.AllocationID != "" {
		facts["allocation_id"] = a.AllocationID
	}

	if a.PayoutID != "" {
		facts["payout_id"] = a.PayoutID
	}

	if a.PayoutAttemptID != "" {
		facts["payout_attempt_id"] = a.PayoutAttemptID
	}

	return facts
}

type settlementPayoutCommandEvidence struct {
	Intent     SettlementPayoutIntent
	Request    extmerchantsettlement.SettlementCommand
	Lookup     PositionLookupEvidence
	Activation *PositionActivationIntent
}

type settlementDispatchBinding struct {
	slotID           uuid.UUID
	slotOperation    string
	policy           commandreceipt.ReplayPolicy
	guardID          uuid.UUID
	guard            func(context.Context, repo.Tx) error
	persistFailure   func(context.Context, repo.Tx, error) error
	domainGuard      func(context.Context, repo.Tx) error
	rejectionGuardID uuid.UUID
	rejectionGuard   func(context.Context, repo.Tx) error
}

func runSettlementCommand[T, I any](
	ctx context.Context,
	w *SettlementLifecycle,
	key SettlementJournalKey,
	operation string,
	receiptOperation string,
	intent I,
	binding settlementDispatchBinding,
	prerequisites []commandreceipt.ExecutionPrerequisite,
	send func(context.Context) (T, error),
	evidenceReader func(T) map[string]any,
) (T, error) {
	const op = "merchantsettlementuc.runSettlementCommand"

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

	result, err := commandreceipt.RunExclusiveWithEvidence(
		ctx,
		w.pool,
		w.executions,
		commandreceipt.ExecutionRequest{
			CommandID:     key.CommandID,
			Operation:     operation,
			Intent:        intent,
			Policy:        binding.policy,
			Clock:         w.clock,
			Prerequisites: prerequisites,
			MaxDispatches: settlementWriteDispatchLimit,
			BindDispatch: func(ctx context.Context, tx repo.Tx) error {
				if binding.domainGuard != nil {
					if err := binding.domainGuard(ctx, tx); err != nil {
						return err
					}
				}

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

				// Every receipt lock follows all prerequisite/target execution
				// locks and is acquired in ascending UUID order.
				type receiptStep struct {
					id  uuid.UUID
					run func() error
				}
				steps := []receiptStep{{id: key.CommandID, run: func() error { return bind(key.CommandID, operation) }}}
				if binding.slotID != uuid.Nil {
					steps = append(steps, receiptStep{id: binding.slotID, run: func() error {
						return bind(binding.slotID, binding.slotOperation)
					}})
				}

				if binding.guard != nil {
					steps = append(steps, receiptStep{id: binding.guardID, run: func() error {
						return binding.guard(ctx, tx)
					}})
				}

				if binding.rejectionGuard != nil {
					steps = append(steps, receiptStep{id: binding.rejectionGuardID, run: func() error {
						return binding.rejectionGuard(ctx, tx)
					}})
				}
				sort.Slice(steps, func(i, j int) bool { return bytes.Compare(steps[i].id[:], steps[j].id[:]) < 0 })
				for _, step := range steps {
					if err := step.run(); err != nil {
						return err
					}
				}

				return nil
			},
			PersistDispatchFailure: binding.persistFailure,
		},
		send,
		evidenceReader,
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

// recoverAcceptedPayout materializes a late authoritative success from the
// exact historical journal and execution. This path does not authorize writes
// to FC or require that a historical Position is still currently eligible.
func (w *SettlementLifecycle) recoverAcceptedPayout(ctx context.Context, intent SettlementPayoutIntent) (extmerchantsettlement.SettlementAcceptance, bool, error) {
	const op = "merchantsettlementuc.SettlementLifecycle.recoverAcceptedPayout"
	var accepted extmerchantsettlement.SettlementAcceptance
	key := intent.Journal
	journal, found, err := readImmutableReceipt[settlementPayoutCommandEvidence](ctx, w, key.CommandID, settlementPayoutCommand)
	if err != nil || !found {
		return accepted, false, err
	}
	want, err := commandreceipt.Fingerprint(intent)
	if err != nil {
		return accepted, false, err
	}
	got, err := commandreceipt.Fingerprint(journal.Intent)
	if err != nil {
		return accepted, false, err
	}
	if want != got {
		return accepted, false, cerr.IdempotencyConflict(fmt.Errorf("%s: immutable payout intent differs", op))
	}
	journalFingerprint, err := commandreceipt.Fingerprint(journal)
	if err != nil {
		return accepted, false, err
	}
	recovered := false
	err = w.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			execution, err := w.executions.Lock(ctx, tx, key.CommandID)
			if err != nil {
				return err
			}
			if execution.Operation != settlementPayoutCommand || execution.CommandID != key.CommandID || execution.Fingerprint != journalFingerprint {
				return cerr.IdempotencyConflict(fmt.Errorf("%s: execution identity differs from journal", op))
			}
			if execution.HasFinancialConflict() {
				return cerr.Conflict(commandreceipt.ErrFinancialEvidenceConflict)
			}
			if execution.Status != repo.FinancialCommandSucceeded {
				return nil
			}
			var result extmerchantsettlement.SettlementAcceptance
			if err := json.Unmarshal(execution.Result, &result); err != nil {
				return cerr.IdempotencyConflict(fmt.Errorf("%s: malformed authoritative acceptance: %w", op, err))
			}
			normalized, ok := result.Normalize()
			if !ok || normalized != result {
				return cerr.IdempotencyConflict(fmt.Errorf("%s: invalid authoritative acceptance", op))
			}
			accepted, err = commandreceipt.Run(ctx, w.receipts, tx, key.ReceiptID, settlementPayoutReceipt, journal, func() (extmerchantsettlement.SettlementAcceptance, error) { return result, nil })
			if err != nil {
				return err
			}
			if accepted != result {
				return cerr.IdempotencyConflict(fmt.Errorf("%s: receipt differs from authoritative acceptance", op))
			}
			recovered = true
			return nil
		})
	})
	return accepted, recovered, err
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
