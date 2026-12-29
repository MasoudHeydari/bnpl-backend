package contractuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const checkoutSepReplacementOperation = "checkout.sep_retry.replace"

// checkoutSepRetryGate is provided by the existing buyer checkout admission
// flow. It rechecks the current commercial/legal/credit authorization under
// the same transaction before either newly authorized financial command.
type checkoutSepRetryGate func(context.Context, repo.Tx, model.Contract, model.PaymentAttempt, model.CustomerProfile) error

type checkoutSepRetryContext struct {
	buyer       model.CustomerProfile
	contract    model.Contract
	predecessor model.PaymentAttempt
	attempts    []model.PaymentAttempt
}

// checkoutSepReplacementIntent separates the one FC grant from the stable
// command that consumes it. The request is copied from the original attempt's
// immutable Create body and contains the new idempotency key.
type checkoutSepReplacementIntent struct {
	AdmissionCommandID uuid.UUID
	BuyerCommandID     uuid.UUID
	PredecessorID      model.PaymentAttemptID
	Request            extcheckoutpayment.CreateSepReplacementCheckoutInput
}

func checkoutSepReplacementCommandID(admissionID string) uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("bnpl.checkout.sep-retry.replace.v1:"+admissionID))
}

func (uc *UseCase) lockCheckoutSepRetryContext(
	ctx context.Context,
	tx repo.Tx,
	intent commandreceipt.CheckoutSepRetryIntent,
) (checkoutSepRetryContext, error) {
	const op = "contractuc.UseCase.lockCheckoutSepRetryContext"

	var out checkoutSepRetryContext
	customerQ := uc.customerProfile.Tx(tx)
	buyer, err := customerQ.LockByID(ctx, intent.CustomerID)
	if err != nil {
		return out, err
	}

	contractQ := uc.contract.Tx(tx)
	contract, err := contractQ.LockByID(ctx, intent.ContractID)
	if err != nil {
		return out, err
	}

	if contract.CustomerID != buyer.ID || contract.CreditOwnerID != buyer.CreditOwnerID {
		return out, cerr.Conflict(fmt.Errorf("%s: contract and authenticated buyer differ", op))
	}

	installmentQ := uc.installment.Tx(tx)
	if _, err := installmentQ.LockByContractID(ctx, contract.ID); err != nil {
		return out, err
	}

	attemptQ := uc.paymentAttempt.Tx(tx)
	all, err := attemptQ.LockAllByContractID(ctx, contract.ID)
	if err != nil {
		return out, err
	}

	predecessor, err := attemptQ.GetByIDWithItems(ctx, intent.PredecessorID)
	if err != nil {
		return out, err
	}

	if err := intent.ValidateConsentEvidence(buyer, predecessor); err != nil {
		return out, err
	}

	return checkoutSepRetryContext{buyer: buyer, contract: contract, predecessor: predecessor, attempts: all}, nil
}

// requireNewCheckoutSepAuthority only denies local incompatible evidence. FC
// alone determines whether either SEP mode is authorized.
func requireNewCheckoutSepAuthority(state checkoutSepRetryContext, now time.Time) error {
	const op = "contractuc.requireNewCheckoutSepAuthority"

	contract, predecessor := state.contract, state.predecessor
	if !state.buyer.IsActive() || !contract.AllowsCheckoutPaymentInitiationAt(now) || contract.PayableNowAmountMinor == 0 ||
		contractHasFinancialRecognition(contract) || strings.TrimSpace(optionalStringValue(contract.SuccessfulFinancialPaymentAttemptID)) != "" ||
		!model.CheckoutSEPPredecessorHasUnresolvedEvidence(predecessor) || predecessor.ClosedBySepAdmissionCommandID != nil {
		return cerr.Conflict(fmt.Errorf("%s: checkout is not eligible for a new admission", op))
	}

	return requireCheckoutSepNoPositiveOrOtherAction(state)
}

func requireCheckoutSepNoPositiveOrOtherAction(state checkoutSepRetryContext) error {
	const op = "contractuc.requireCheckoutSepNoPositiveOrOtherAction"

	for _, attempt := range state.attempts {
		if attempt.Purpose != model.CheckoutFirstInstallmentFinancialCorePaymentPurpose ||
			attempt.FinancialPaidAt != nil || attempt.FinancialPositiveObservedAt != nil || attempt.AppliedAt != nil || attempt.State == model.SucceededPaymentAttemptState {
			return cerr.Conflict(fmt.Errorf("%s: recorded positive or unrelated financial evidence", op))
		}

		if attempt.ID != state.predecessor.ID && attempt.ClosedBySepAdmissionCommandID == nil && !attempt.FinancialOutcomeResolved {
			return cerr.Conflict(fmt.Errorf("%s: another checkout attempt has unresolved customer action", op))
		}
	}

	return nil
}

// checkoutSepAdmissionFence runs with the predecessor locked. A competing
// command can proceed only after all prior dispatches were explicitly refused;
// an ambiguous or successful operation retains exclusive admission authority.
func (uc *UseCase) checkoutSepAdmissionFence(ctx context.Context, tx repo.Tx, intent commandreceipt.CheckoutSepRetryIntent) error {
	rows, err := uc.financialExecutions.ListCheckoutSepAdmissionExecutions(ctx, tx, intent.PredecessorID)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row.CommandID == intent.Consent.OperationID {
			continue
		}
		allowed, err := commandreceipt.CheckoutSepAdmissionAllowsAnotherExplicitCommand(row)
		if err != nil {
			return err
		}
		if !allowed {
			return cerr.Conflict(fmt.Errorf("checkout predecessor already owns another admission operation"))
		}
	}
	return nil
}

func (uc *UseCase) admitCheckoutSepRetry(
	ctx context.Context,
	intent commandreceipt.CheckoutSepRetryIntent,
	gate checkoutSepRetryGate,
) (model.SepRetryAdmission, error) {
	const op = "contractuc.UseCase.admitCheckoutSepRetry"

	if gate == nil {
		return model.SepRetryAdmission{}, cerr.ServiceUnavailable(fmt.Errorf("%s: buyer financial admission is required", op))
	}

	commandID := intent.Consent.OperationID
	request := extcheckoutpayment.AdmitSepRetryInput{
		SourceType: financialSourceType, SourceID: intent.ContractID.String(), SourceVersion: financialSourceVersion(),
		PreviousPaymentIntentID: intent.PreviousIntentID, PreviousPaymentAttemptID: intent.PreviousAttemptID,
		Consent: intent.Consent,
	}
	if err := request.Validate(); err != nil {
		return model.SepRetryAdmission{}, cerr.InvalidArgument(err)
	}

	var generation int64
	var sendErr error
	receipt, err := commandreceipt.RunExclusiveWithEvidence(ctx, uc.pool, uc.financialExecutions, commandreceipt.ExecutionRequest{
		CommandID: commandID, Operation: commandreceipt.CheckoutSepRetryAdmissionOperation,
		Intent: intent, Policy: commandreceipt.ReplayExactIdempotent, Clock: uc.clock,
		Lease: 2 * time.Minute, MaxDispatches: model.MaxFinancialSessionCreateAttempts,
		BindDispatch: func(ctx context.Context, tx repo.Tx) error {
			row, err := uc.financialExecutions.Lock(ctx, tx, commandID)
			if err != nil {
				return err
			}
			generation = row.Generation
			recovery, refused, mayEvaluate, err := commandreceipt.CheckoutSepPriorDispatch(row)
			if err != nil {
				return err
			}
			if refused && !mayEvaluate {
				return cerr.Conflict(fmt.Errorf("%s: prior FC refusal requires review", op))
			}

			if !recovery {
				if err := uc.managedRuntime.FenceMembership(ctx, tx); err != nil {
					return err
				}

				if err := uc.newCreditUsageGuard.LockCreditOwnerForCheckout(ctx, tx, intent.BuyerSubjectID); err != nil {
					return err
				}
			}

			state, err := uc.lockCheckoutSepRetryContext(ctx, tx, intent)
			if err != nil {
				return err
			}

			if recovery {
				// FC determines whether exact replay returns a historical
				// receipt or rejects an uncommitted grant after positive evidence.
				return nil
			}

			if err := uc.checkoutSepAdmissionFence(ctx, tx, intent); err != nil {
				return err
			}

			if err := requireNewCheckoutSepAuthority(state, uc.clock.Now().UTC()); err != nil {
				return err
			}

			if err := gate(ctx, tx, state.contract, state.predecessor, state.buyer); err != nil {
				return err
			}

			return requireNewCheckoutSepAuthority(state, uc.clock.Now().UTC())
		},
	}, func(ctx context.Context) (model.SepRetryAdmission, error) {
		receipt, err := uc.checkoutPaymentClient.AdmitSepRetry(ctx, request)
		if err != nil {
			sendErr = err
			return model.SepRetryAdmission{}, err
		}

		if err := receipt.Validate(intent.PreviousIntentID, intent.PreviousAttemptID, intent.Consent.Mode); err != nil {
			return model.SepRetryAdmission{}, extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassAmbiguous, err)
		}

		return receipt, nil
	}, func(model.SepRetryAdmission) map[string]any {
		return commandreceipt.CheckoutSepRejectionEvidence(generation, sendErr)
	})
	return receipt, checkoutSepDependencyError(err)
}

func checkoutSepDependencyError(err error) error {
	var failure *extcheckoutpayment.ClassifiedFailure
	if errors.As(err, &failure) && failure != nil && failure.Class.AllowsAutomaticRetry() {
		return financialCoreCheckoutPaymentUnavailableError(err)
	}
	return err
}

// executeCheckoutSepRetry uses two independent exact financial commands. The
// gate must implement the same current checkout admission as ordinary retry.
// The old attempt remains unresolved until authoritative bank/accounting
// evidence arrives, even if FC has already accepted the replacement.
func (uc *UseCase) executeCheckoutSepRetry(
	ctx context.Context,
	intent commandreceipt.CheckoutSepRetryIntent,
	gate checkoutSepRetryGate,
) (CreateContractOutput, error) {
	const op = "contractuc.UseCase.executeCheckoutSepRetry"

	// The grant closes the previous customer action. Prove that the exact
	// immutable replacement body is recoverable before requesting that grant,
	// including when the previous attempt was itself a replacement.
	var contract model.Contract
	var predecessor model.PaymentAttempt
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			contractQ := uc.contract.Tx(tx)
			var err error
			contract, err = contractQ.GetByID(ctx, intent.ContractID)
			if err != nil {
				return err
			}
			attemptQ := uc.paymentAttempt.Tx(tx)
			predecessor, err = attemptQ.GetByIDWithItems(ctx, intent.PredecessorID)
			return err
		})
	})
	if err != nil {
		return CreateContractOutput{}, err
	}
	if _, err := uc.checkoutSepPredecessorCommand(ctx, contract, predecessor); err != nil {
		return CreateContractOutput{}, err
	}

	admission, err := uc.admitCheckoutSepRetry(ctx, intent, gate)
	if err != nil {
		return CreateContractOutput{}, err
	}

	// An already consumed observation cannot create a payment from scratch.
	// Our own recorded unconsumed receipt remains immutable across exact replay.
	if admission.Status != model.SepRetryRecordedUnconsumed {
		return CreateContractOutput{}, cerr.Conflict(fmt.Errorf("%s: admission already consumed; recover its existing command", op))
	}

	bound, err := uc.bindCheckoutSepPredecessor(ctx, intent, admission)
	if err != nil {
		return CreateContractOutput{}, err
	}

	original, err := uc.checkoutSepPredecessorCommand(ctx, bound.contract, bound.predecessor)
	if err != nil {
		return CreateContractOutput{}, err
	}

	original.IdempotencyKey = checkoutPaymentIdempotencyKey(intent.ContractID, intent.ClientCommandID)
	// The explicit FC admission is authoritative for the SEP provider.
	original.ProviderCode = "sep"
	original.ProviderCodeFrozen = true

	replacement := checkoutSepReplacementIntent{
		AdmissionCommandID: intent.Consent.OperationID, BuyerCommandID: intent.ClientCommandID, PredecessorID: intent.PredecessorID,
		Request: extcheckoutpayment.CreateSepReplacementCheckoutInput{
			Checkout: original, PreviousPaymentIntentID: intent.PreviousIntentID, AdmissionID: admission.ID, Mode: intent.Consent.Mode,
		},
	}
	return uc.submitCheckoutSepReplacement(ctx, intent, admission, replacement, gate)
}

func (uc *UseCase) submitCheckoutSepReplacement(
	ctx context.Context,
	intent commandreceipt.CheckoutSepRetryIntent,
	admission model.SepRetryAdmission,
	replacement checkoutSepReplacementIntent,
	gate checkoutSepRetryGate,
) (CreateContractOutput, error) {
	const op = "contractuc.UseCase.submitCheckoutSepReplacement"

	commandID := checkoutSepReplacementCommandID(admission.ID)
	request := replacement.Request
	if err := request.Validate(); err != nil {
		return CreateContractOutput{}, cerr.InvalidArgument(err)
	}

	var created bool
	var generation int64
	var sendErr error
	result, err := commandreceipt.RunExclusiveWithEvidence(ctx, uc.pool, uc.financialExecutions, commandreceipt.ExecutionRequest{
		CommandID: commandID, Operation: checkoutSepReplacementOperation, Intent: replacement,
		Policy: commandreceipt.ReplayExactIdempotent, Clock: uc.clock, Lease: 2 * time.Minute,
		MaxDispatches: model.MaxFinancialSessionCreateAttempts,
		Prerequisites: []commandreceipt.ExecutionPrerequisite{commandreceipt.CheckoutSepRetryPrerequisite(intent, admission.ID)},
		BindDispatch: func(ctx context.Context, tx repo.Tx) error {
			row, err := uc.financialExecutions.Lock(ctx, tx, commandID)
			if err != nil {
				return err
			}
			generation = row.Generation
			recovery, refused, _, err := commandreceipt.CheckoutSepPriorDispatch(row)
			if err != nil {
				return err
			}
			if refused {
				return cerr.Conflict(fmt.Errorf("%s: FC refused consumption; retain reconciliation", op))
			}

			if !recovery {
				if err := uc.managedRuntime.FenceMembership(ctx, tx); err != nil {
					return err
				}

				if err := uc.newCreditUsageGuard.LockCreditOwnerForCheckout(ctx, tx, intent.BuyerSubjectID); err != nil {
					return err
				}
			}

			state, err := uc.lockCheckoutSepRetryContext(ctx, tx, intent)
			if err != nil {
				return err
			}

			attemptQ := uc.paymentAttempt.Tx(tx)
			existing, err := attemptQ.GetByInstallmentIDAndIdempotencyKeyWithItems(ctx, state.predecessor.InstallmentID, request.Checkout.IdempotencyKey)
			if err == nil {
				if existing.RetryOfAttemptID == nil || *existing.RetryOfAttemptID != intent.PredecessorID ||
					existing.ReplacementSepAdmissionCommandID == nil || *existing.ReplacementSepAdmissionCommandID != replacement.AdmissionCommandID ||
					existing.ContractID != intent.ContractID {
					return cerr.IdempotencyConflict(fmt.Errorf("%s: existing successor differs", op))
				}

				if !recovery {
					return cerr.Conflict(fmt.Errorf("%s: successor exists without the original dispatch", op))
				}

				return nil
			}

			if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return err
			}

			if recovery {
				return cerr.Conflict(fmt.Errorf("%s: original replacement dispatch lacks its successor", op))
			}

			if !state.buyer.IsActive() || !state.contract.AllowsCheckoutPaymentInitiationAt(uc.clock.Now().UTC()) ||
				contractHasFinancialRecognition(state.contract) || strings.TrimSpace(optionalStringValue(state.contract.SuccessfulFinancialPaymentAttemptID)) != "" ||
				!model.CheckoutSEPPredecessorHasUnresolvedEvidence(state.predecessor) ||
				state.predecessor.ClosedBySepAdmissionCommandID == nil ||
				*state.predecessor.ClosedBySepAdmissionCommandID != replacement.AdmissionCommandID {
				return cerr.Conflict(fmt.Errorf("%s: checkout replacement no longer eligible", op))
			}

			if err := requireCheckoutSepNoPositiveOrOtherAction(state); err != nil {
				return err
			}

			if err := gate(ctx, tx, state.contract, state.predecessor, state.buyer); err != nil {
				return err
			}

			if !state.contract.AllowsCheckoutPaymentInitiationAt(uc.clock.Now().UTC()) {
				return checkoutPaymentSessionExpiredError(fmt.Errorf("%s: contract deadline passed during admission", op))
			}

			_, err = attemptQ.CreateSepReplacementWithItems(ctx, intent.PredecessorID, replacement.AdmissionCommandID, request.Checkout.IdempotencyKey, uc.clock.Now().UTC())
			created = err == nil
			return err
		},
	}, func(ctx context.Context) (extcheckoutpayment.CreateCheckoutPaymentResult, error) {
		response, err := uc.checkoutPaymentClient.CreateSepReplacementCheckout(ctx, request)
		if err != nil {
			sendErr = err
			return extcheckoutpayment.CreateCheckoutPaymentResult{}, err
		}

		if response.PaymentIntentID == intent.PreviousIntentID || response.PaymentAttemptID == intent.PreviousAttemptID ||
			response.PaymentIntentID == "" || response.PaymentAttemptID == "" ||
			response.AmountMinor != request.Checkout.AmountMinor || response.Currency != request.Checkout.Currency {
			return extcheckoutpayment.CreateCheckoutPaymentResult{}, extcheckoutpayment.NewFailure(
				extcheckoutpayment.FailureClassAmbiguous, fmt.Errorf("%s: replacement does not match exact admitted debt", op))
		}

		return response, nil
	}, func(extcheckoutpayment.CreateCheckoutPaymentResult) map[string]any {
		return commandreceipt.CheckoutSepRejectionEvidence(generation, sendErr)
	})
	if err != nil {
		return CreateContractOutput{}, checkoutSepDependencyError(err)
	}

	var contract model.Contract
	var successor model.PaymentAttempt
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			state, err := uc.lockCheckoutSepRetryContext(ctx, tx, intent)
			if err != nil {
				return err
			}

			contract = state.contract
			attemptQ := uc.paymentAttempt.Tx(tx)
			successor, err = attemptQ.GetByInstallmentIDAndIdempotencyKeyWithItems(ctx, state.predecessor.InstallmentID, request.Checkout.IdempotencyKey)
			if err != nil {
				return err
			}

			if successor.ReplacementSepAdmissionCommandID == nil || *successor.ReplacementSepAdmissionCommandID != replacement.AdmissionCommandID {
				return cerr.Conflict(fmt.Errorf("%s: persisted successor does not match grant", op))
			}

			return nil
		})
	})
	if err != nil {
		return CreateContractOutput{}, err
	}

	if created {
		uc.observer.PaymentAttemptCreated(ctx, contract.ID, successor.ID)
	}

	saved, attempt, payment, err := uc.persistCheckoutPaymentCreateResult(ctx, contract, successor, result)
	if err != nil {
		return CreateContractOutput{}, err
	}

	output := CreateContractOutput{Result: CreateContractResultAlreadyExists, Contract: saved, PaymentRequired: true, PaymentAttempt: attempt, Payment: payment}
	if saved.Status != model.PaymentPendingContractStatus || attempt.State != model.SubmittedPaymentAttemptState ||
		attempt.FinancialPaidAt != nil || attempt.AppliedAt != nil || contractHasFinancialRecognition(saved) ||
		!model.CheckoutPaymentSessionUsableAt(saved, attempt, uc.clock.Now().UTC()) {
		return withoutPointPaymentAction(output), nil
	}

	blocked, err := uc.CheckoutSepActionBlocked(ctx, nil, attempt.ID)
	if err != nil {
		return CreateContractOutput{}, err
	}
	if blocked {
		return withoutPointPaymentAction(output), nil
	}

	return output, nil
}

// checkoutSepPredecessorCommand preserves the original debt through a chain of
// admitted replacements. A replacement's exact body lives in its own journal.
func (uc *UseCase) checkoutSepPredecessorCommand(ctx context.Context, contract model.Contract, attempt model.PaymentAttempt) (extcheckoutpayment.CreateCheckoutPaymentInput, error) {
	if attempt.ReplacementSepAdmissionCommandID == nil {
		return decodeCheckoutSessionCreateCommand(contract, attempt)
	}

	_, _, replacement, err := uc.readCheckoutSepReplacement(ctx, attempt)
	if err != nil {
		return extcheckoutpayment.CreateCheckoutPaymentInput{}, err
	}

	request := replacement.Request.Checkout
	if err := validateCheckoutSessionCreateCommand(request, contract, attempt); err != nil {
		return extcheckoutpayment.CreateCheckoutPaymentInput{}, err
	}

	return request, nil
}

// readCheckoutSepReplacement reads the original authorized command, including
// its exact receipt and immutable request. It never constructs a new command.
func (uc *UseCase) readCheckoutSepReplacement(ctx context.Context, attempt model.PaymentAttempt) (commandreceipt.CheckoutSepRetryIntent, model.SepRetryAdmission, checkoutSepReplacementIntent, error) {
	const op = "contractuc.UseCase.readCheckoutSepReplacement"
	var intent commandreceipt.CheckoutSepRetryIntent
	var admission model.SepRetryAdmission
	var replacement checkoutSepReplacementIntent
	if attempt.ReplacementSepAdmissionCommandID == nil || attempt.RetryOfAttemptID == nil {
		return intent, admission, replacement, cerr.Conflict(fmt.Errorf("%s: replacement identity is missing", op))
	}

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			row, err := commandreceipt.SuccessfulFinancialExecutionTx(ctx, tx, uc.financialExecutions, *attempt.ReplacementSepAdmissionCommandID, commandreceipt.CheckoutSepRetryAdmissionOperation)
			if err != nil {
				return err
			}
			if err := json.Unmarshal(row.ImmutableInput, &intent); err != nil {
				return cerr.InternalError(err)
			}
			if err := json.Unmarshal(row.Result, &admission); err != nil {
				return cerr.InternalError(err)
			}
			if err := commandreceipt.CheckoutSepRetryPrerequisite(intent, admission.ID).Validate(row); err != nil {
				return err
			}
			return nil
		})
	})
	if err != nil {
		return intent, admission, replacement, err
	}

	// Release the admission lock before reading the dependent execution.
	// RunExclusive obtains both prerequisites in its canonical UUID order
	// before any later dispatch, preventing inverted journal lock ordering.
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			commandID := checkoutSepReplacementCommandID(admission.ID)
			stored, err := uc.financialExecutions.Lock(ctx, tx, commandID)
			if err != nil {
				return err
			}
			if err := json.Unmarshal(stored.ImmutableInput, &replacement); err != nil {
				return cerr.InternalError(err)
			}
			fingerprint, err := commandreceipt.Fingerprint(replacement)
			if err != nil {
				return err
			}
			if stored.CommandID != commandID || stored.Operation != checkoutSepReplacementOperation || stored.Generation < 1 || stored.HasFinancialConflict() || stored.Fingerprint != fingerprint ||
				replacement.AdmissionCommandID != *attempt.ReplacementSepAdmissionCommandID || replacement.PredecessorID != *attempt.RetryOfAttemptID || replacement.BuyerCommandID != intent.ClientCommandID ||
				replacement.Request.AdmissionID != admission.ID || replacement.Request.PreviousPaymentIntentID != intent.PreviousIntentID || replacement.Request.Mode != intent.Consent.Mode || replacement.Request.Checkout.IdempotencyKey != attempt.IdempotencyKey {
				return cerr.Conflict(fmt.Errorf("%s: replacement command scope differs", op))
			}
			return replacement.Request.Validate()
		})
	})
	return intent, admission, replacement, err
}

// recoverCheckoutSepReplacement is used when a previously authorized successor
// is resumed outside the explicit buyer command path. An ordinary Create RPC
// must never consume or reconstruct the admission.
func (uc *UseCase) recoverCheckoutSepReplacement(ctx context.Context, contract model.Contract, attempt model.PaymentAttempt) (CreateContractOutput, error) {
	intent, admission, replacement, err := uc.readCheckoutSepReplacement(ctx, attempt)
	if err != nil {
		return CreateContractOutput{}, err
	}

	if err := validateCheckoutSessionCreateCommand(replacement.Request.Checkout, contract, attempt); err != nil {
		return CreateContractOutput{}, err
	}

	return uc.submitCheckoutSepReplacement(ctx, intent, admission, replacement, func(context.Context, repo.Tx, model.Contract, model.PaymentAttempt, model.CustomerProfile) error {
		return cerr.Conflict(fmt.Errorf("SEP replacement recovery cannot authorize a new operation"))
	})
}

// bindCheckoutSepPredecessor attaches a genuine admission receipt without
// authorizing a replacement. Both buyer flow and background recovery share
// the same exact prerequisite and domain lock ordering.
func (uc *UseCase) bindCheckoutSepPredecessor(
	ctx context.Context,
	intent commandreceipt.CheckoutSepRetryIntent,
	admission model.SepRetryAdmission,
) (checkoutSepRetryContext, error) {
	const op = "contractuc.UseCase.bindCheckoutSepPredecessor"
	var bound checkoutSepRetryContext
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			prerequisite := commandreceipt.CheckoutSepRetryPrerequisite(intent, admission.ID)
			row, err := commandreceipt.SuccessfulFinancialExecutionTx(ctx, tx, uc.financialExecutions, prerequisite.CommandID, prerequisite.Operation)
			if err != nil {
				return err
			}

			if err := prerequisite.Validate(row); err != nil {
				return err
			}

			bound, err = uc.lockCheckoutSepRetryContext(ctx, tx, intent)
			if err != nil {
				return err
			}

			if bound.predecessor.ClosedBySepAdmissionCommandID != nil {
				if *bound.predecessor.ClosedBySepAdmissionCommandID != prerequisite.CommandID {
					return cerr.Conflict(fmt.Errorf("%s: predecessor belongs to another admission", op))
				}

				return nil
			}

			attemptQ := uc.paymentAttempt.Tx(tx)
			bound.predecessor, err = attemptQ.CloseCheckoutSepPredecessor(ctx, intent.PredecessorID, prerequisite.CommandID, uc.clock.Now().UTC())
			return err
		})
	})
	return bound, err
}
