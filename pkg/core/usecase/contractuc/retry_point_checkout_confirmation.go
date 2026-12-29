package contractuc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

// RetryPointCheckoutConfirmation authorizes one new attempt for an explicit
// command distinct from the original immutable financial confirmation. Known
// commands replay the exact attempt without renewing source authorization.
func (uc *UseCase) RetryPointCheckoutConfirmation(
	ctx context.Context,
	sources PointContractPreparationSources,
	claim model.PointCheckoutFinancialConfirmation,
	command uuid.UUID,
	expectedPredecessor *model.PaymentAttemptID,
	requireNew func() error,
) (CreateContractOutput, error) {
	const op = "contractuc.UseCase.RetryPointCheckoutConfirmation"
	if command == uuid.Nil || command == claim.CommandID {
		return CreateContractOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: explicit replacement command required", op))
	}

	key := checkoutPaymentIdempotencyKey(claim.ContractID, command)
	prepared, predecessor, found, err := uc.readPointRetryCommand(ctx, claim, key, expectedPredecessor)
	if err != nil {
		return CreateContractOutput{}, err
	}

	if found {
		if prepared.PaymentAttempt.ReplacementSepAdmissionCommandID != nil {
			return CreateContractOutput{}, cerr.Conflict(fmt.Errorf("%s: explicit SEP consent required for this command", op))
		}

		return uc.submitPointRetry(ctx, prepared)
	}

	if uc.BeforeTerminalCheckoutPaymentReplacement != nil {
		if err := uc.BeforeTerminalCheckoutPaymentReplacement(ctx); err != nil {
			return CreateContractOutput{}, err
		}
	}

	admission, err := uc.preparePointRetryAdmission(ctx, sources, claim, requireNew)
	if err != nil {
		return CreateContractOutput{}, err
	}

	created := false
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			if err := uc.managedRuntime.FenceMembership(ctx, tx); err != nil {
				return err
			}

			if err := uc.newCreditUsageGuard.LockCreditOwnerForCheckout(ctx, tx, claim.BuyerSubjectID); err != nil {
				return err
			}

			customerQ := uc.customerProfile.Tx(tx)
			currentBuyer, err := customerQ.LockByID(ctx, claim.Source.CustomerID)
			if err != nil {
				return err
			}

			if !currentBuyer.IsActive() || currentBuyer.ExternalSubjectID != claim.BuyerSubjectID || currentBuyer.ExternalCustomerID != admission.buyer.ExternalCustomerID || currentBuyer.CreditOwnerID != admission.buyer.CreditOwnerID {
				return extcustomer.VerifiedEvidenceRequired()
			}

			contractQ := uc.contract.Tx(tx)
			contract, err := contractQ.LockByID(ctx, claim.ContractID)
			if err != nil {
				return err
			}

			if !pointConfirmationMatchesContract(claim, contract) || currentBuyer.CreditOwnerID != contract.CreditOwnerID {
				return pointCheckoutFinancialAdmissionUnavailable()
			}

			decisionQ := uc.decision.Tx(tx)
			requiresPayment, err := uc.contractRequiresInitialPaymentInTx(ctx, decisionQ, contract, tx)
			if err != nil {
				return err
			}
			if !requiresPayment {
				return pointCheckoutFinancialAdmissionUnavailable()
			}

			installmentQ := uc.installment.Tx(tx)
			if _, err := installmentQ.LockByContractID(ctx, contract.ID); err != nil {
				return err
			}

			attemptQ := uc.paymentAttempt.Tx(tx)
			all, err := attemptQ.LockAllByContractID(ctx, contract.ID)
			if err != nil {
				return err
			}

			existing, err := readPointCommandAttempt(ctx, attemptQ, contract.ID, key)
			if err == nil {
				if !buyerCommandKindMatches(existing, false) {
					return cerr.Conflict(fmt.Errorf("%s: command kind differs", op))
				}

				prepared = pointAttemptOutput(contract, existing)
				return nil
			}

			if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return err
			}

			if err := requirePointRetryableContract(contract, requiresPayment, all, uc.clock.Now().UTC()); err != nil {
				return err
			}

			if err := uc.validatePointRetryAdmission(ctx, tx, sources, claim, contract, admission, false); err != nil {
				return err
			}

			// Check deadline after all potentially blocking locks, and copy the
			// immutable current attempt snapshot rather than recomputing amounts.
			now := uc.clock.Now().UTC()
			if err := requirePointRetryableContract(contract, requiresPayment, all, now); err != nil {
				return err
			}

			latest, err := attemptQ.GetByContractIDAndPurposeWithItems(ctx, contract.ID, model.CheckoutFirstInstallmentFinancialCorePaymentPurpose)
			if err != nil {
				return err
			}

			if predecessor != latest.ID {
				return cerr.Conflict(fmt.Errorf("%s: retry no longer targets the current failed attempt", op))
			}

			attempt, err := createPointRetryAttempt(ctx, attemptQ, contract, latest, key, now)
			if err != nil {
				return err
			}

			sessionsQ := uc.checkoutSession.Tx(tx)
			if _, err = sessionsQ.UpdateStatus(ctx, claim.Source.SessionID, model.ProcessingCheckoutSessionStatus, now); err != nil {
				return err
			}

			prepared = pointAttemptOutput(contract, attempt)
			created = true
			return nil
		})
	})
	if err != nil {
		return CreateContractOutput{}, err
	}

	if created {
		uc.observer.PaymentAttemptCreated(ctx, claim.ContractID, prepared.PaymentAttempt.ID)
	}

	return uc.submitPointRetry(ctx, prepared)
}

// RetryPointCheckoutSEP binds the buyer's affirmative disclosure to the exact
// persisted predecessor. The authenticated subject comes from the existing
// Point confirmation, not the transport payload.
func (uc *UseCase) RetryPointCheckoutSEP(ctx context.Context, sources PointContractPreparationSources, claim model.PointCheckoutFinancialConfirmation, command uuid.UUID, selection commandreceipt.CheckoutSepRetrySelection, requireNew func() error) (CreateContractOutput, error) {
	const op = "contractuc.UseCase.RetryPointCheckoutSEP"
	if command == uuid.Nil || command == claim.CommandID || selection.PreviousAttemptID.IsZero() {
		return CreateContractOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: distinct explicit SEP retry command required", op))
	}

	var buyer model.CustomerProfile
	var predecessor model.PaymentAttempt
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			customerQ := uc.customerProfile.Tx(tx)
			var err error
			buyer, err = customerQ.GetByExternalSubjectID(ctx, claim.BuyerSubjectID)
			if err != nil {
				return err
			}
			if buyer.ID != claim.Source.CustomerID {
				return extcustomer.VerifiedEvidenceRequired()
			}
			attemptQ := uc.paymentAttempt.Tx(tx)
			predecessor, err = attemptQ.GetByIDWithItems(ctx, selection.PreviousAttemptID)
			if err != nil {
				return err
			}
			if predecessor.ContractID != claim.ContractID {
				return cerr.Conflict(fmt.Errorf("%s: attempt belongs to another contract", op))
			}
			return nil
		})
	})
	if err != nil {
		return CreateContractOutput{}, err
	}

	intent, err := commandreceipt.BuildCheckoutSepRetryIntent(buyer, claim.BuyerSubjectID, predecessor, command, selection)
	if err != nil {
		return CreateContractOutput{}, err
	}

	// Fresh reads happen outside the write transaction. A transient dependency
	// failure only denies a new command; it cannot invalidate an exact prior
	// dispatch. The locked gate reuses all existing Point retry checks.
	admission, admissionErr := uc.preparePointRetryAdmission(ctx, sources, claim, requireNew)
	gate := func(ctx context.Context, tx repo.Tx, contract model.Contract, _ model.PaymentAttempt, currentBuyer model.CustomerProfile) error {
		if admissionErr != nil {
			return admissionErr
		}
		if !currentBuyer.IsActive() || currentBuyer.ExternalSubjectID != claim.BuyerSubjectID || currentBuyer.ExternalCustomerID != admission.buyer.ExternalCustomerID || currentBuyer.CreditOwnerID != admission.buyer.CreditOwnerID {
			return extcustomer.VerifiedEvidenceRequired()
		}
		if !pointConfirmationMatchesContract(claim, contract) || currentBuyer.CreditOwnerID != contract.CreditOwnerID {
			return pointCheckoutFinancialAdmissionUnavailable()
		}
		decisionQ := uc.decision.Tx(tx)
		required, err := uc.contractRequiresInitialPaymentInTx(ctx, decisionQ, contract, tx)
		if err != nil {
			return err
		}
		if !required {
			return pointCheckoutFinancialAdmissionUnavailable()
		}
		return uc.validatePointRetryAdmission(ctx, tx, sources, claim, contract, admission, true)
	}
	return uc.executeCheckoutSepRetry(ctx, intent, gate)
}

// pointRetryAdmission retains the same fresh merchant, legal, customer and
// settlement observations for ordinary and explicitly admitted SEP retry.
type pointRetryAdmission struct {
	buyer    model.CustomerProfile
	channel  model.SalesChannelSnapshot
	scope    model.MerchantPointPaymentLinkScope
	legal    agreementuc.PointActivationLegalObservation
	observed model.SettlementDestinationReference
}

func (uc *UseCase) preparePointRetryAdmission(ctx context.Context, sources PointContractPreparationSources, claim model.PointCheckoutFinancialConfirmation, requireNew func() error) (pointRetryAdmission, error) {
	const op = "contractuc.UseCase.preparePointRetryAdmission"
	if requireNew == nil || sources.Review.Agreements == nil || sources.Review.Annex.Points == nil ||
		sources.Review.ReadChannel == nil || sources.ReadSettlementDestination == nil {
		return pointRetryAdmission{}, pointCheckoutFinancialAdmissionUnavailable()
	}

	if err := requireNew(); err != nil {
		return pointRetryAdmission{}, err
	}

	input := PointContractReviewInput{Checkout: claim.Source, Subject: claim.BuyerSubjectID, DecisionID: claim.DecisionID}
	buyer, point, err := uc.pointContractReviewParties(ctx, sources.Review.Annex.Points, input)
	if err != nil {
		return pointRetryAdmission{}, err
	}

	channel, err := uc.PreflightNewPointCommitment(ctx, sources.Review.ReadChannel, claim.Source, buyer, point)
	if err != nil {
		return pointRetryAdmission{}, err
	}

	scope := model.MerchantPointPaymentLinkScope{MerchantProfileID: claim.Source.MerchantProfileID, ExternalMerchantID: channel.ExternalMerchantID, AcceptancePointID: claim.Source.AcceptancePointID}
	legal, err := uc.refreshFirstPointConfirmationLegal(ctx, sources.Review, scope, claim.ActivationRevision, claim.Source)
	if err != nil {
		return pointRetryAdmission{}, pointLegalAdmissionError(err)
	}

	observed, err := sources.ReadSettlementDestination(ctx, channel.ExternalMerchantID)
	if err != nil {
		return pointRetryAdmission{}, err
	}

	if !observed.IsValid() || observed.ID != claim.Destination.ID || observed.Version != claim.Destination.Version || observed.ObservedAt.After(uc.clock.Now().UTC()) {
		return pointRetryAdmission{}, cerr.Conflict(fmt.Errorf("%s: original settlement destination no longer ready", op))
	}

	return pointRetryAdmission{buyer: buyer, channel: channel, scope: scope, legal: legal, observed: observed}, nil
}

func (uc *UseCase) validatePointRetryAdmission(ctx context.Context, tx repo.Tx, sources PointContractPreparationSources, claim model.PointCheckoutFinancialConfirmation, contract model.Contract, admission pointRetryAdmission, allowProcessing bool) error {
	const op = "contractuc.UseCase.validatePointRetryAdmission"
	sessionsQ := uc.checkoutSession.Tx(tx)
	lock, ok := sessionsQ.(repo.PointCheckoutRetryTxQueryer)
	if !ok {
		return pointCheckoutFinancialAdmissionUnavailable()
	}

	if err := lock.LockPointRetrySource(ctx, claim, allowProcessing); err != nil {
		return err
	}

	planReader, ok := sessionsQ.(repo.PointCheckoutPlanTxQueryer)
	if !ok {
		return pointCheckoutFinancialAdmissionUnavailable()
	}

	selected, err := planReader.ReadPointCheckoutPlan(ctx, claim.Source)
	if err != nil {
		return err
	}

	active, err := sources.Review.Agreements.LockPointLinkPublicationEvidence(
		ctx,
		tx,
		sources.Review.Annex,
		admission.scope,
		sources.Review.ReadActivation,
		selected,
	)
	if err != nil {
		return pointLegalAdmissionError(err)
	}

	if active.Local.Point.LifecycleRevision != claim.ActivationRevision || active.Local.Point.ValidateCurrentSalesChannel(admission.channel) != nil || active.Activation.SettlementDestination.ID != admission.observed.ID || active.Activation.SettlementDestination.Version != admission.observed.Version {
		return pointCheckoutFinancialAdmissionUnavailable()
	}

	if err := sources.Review.Agreements.RequireCurrentActivePointLegal(ctx, tx, admission.scope, active, admission.legal); err != nil {
		return pointLegalAdmissionError(err)
	}

	now := uc.clock.Now().UTC()
	if err := uc.newCreditUsageGuard.AssertNewCreditAllowed(ctx, tx, contract.CustomerID, contract.Currency, now); err != nil {
		return err
	}

	guarantee, err := uc.newCreditUsageGuard.ResolveGuaranteeForCheckout(ctx, tx, contract.CustomerID, contract.Currency, now)
	if err != nil {
		return err
	}

	if !model.SameOptionalAgreementID(contract.GuaranteeAgreementID, guarantee) {
		return cerr.Conflict(fmt.Errorf("%s: sponsor agreement changed", op))
	}

	accountsQ := uc.creditAccount.Tx(tx)
	account, err := lockCheckoutCreditAccount(ctx, accountsQ, contract.CustomerID, contract.Currency, contract.CreditKind)
	if err != nil {
		return err
	}

	if !account.IsUsableAt(now) || account.ID != contract.CreditAccountID {
		return creditAccountNotUsableForContractError()
	}

	if account.AvailableAmountMinor() < contract.ApprovedFinancedAmountMinor {
		return insufficientCreditForContractError(account.AvailableAmountMinor(), contract.ApprovedFinancedAmountMinor)
	}

	return nil
}

// A known, changed governing agreement is an admission conflict, not a
// provider or infrastructure fault. Leave typed errors and all other failures
// untouched (including transient provider failures).
func pointLegalAdmissionError(err error) error {
	var typed *cerr.Error
	if errors.As(err, &typed) {
		return err
	}

	if errors.Is(err, model.ErrPointTermsNotCovered) || errors.Is(err, agreementuc.ErrPointCheckoutLegalEvidenceRequired) {
		return cerr.Conflict(err)
	}

	return err
}

func readPointCommandAttempt(ctx context.Context, q repo.PaymentAttemptTxQueryer, contract model.ContractID, key string) (model.PaymentAttempt, error) {
	latest, err := q.GetByContractIDAndPurposeWithItems(ctx, contract, model.CheckoutFirstInstallmentFinancialCorePaymentPurpose)
	if err != nil || latest.IdempotencyKey == key {
		return latest, err
	}

	return q.GetByInstallmentIDAndIdempotencyKeyWithItems(ctx, latest.InstallmentID, key)
}

func (uc *UseCase) readPointRetryCommand(
	ctx context.Context,
	claim model.PointCheckoutFinancialConfirmation,
	key string,
	expectedPredecessor *model.PaymentAttemptID,
) (CreateContractOutput, model.PaymentAttemptID, bool, error) {
	const op = "contractuc.UseCase.readPointRetryCommand"

	var prepared CreateContractOutput
	var found bool
	var predecessor model.PaymentAttemptID
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			contractQ := uc.contract.Tx(tx)
			contract, err := contractQ.GetByID(ctx, claim.ContractID)
			if err != nil {
				return err
			}

			if !pointConfirmationMatchesContract(claim, contract) {
				return pointCheckoutFinancialAdmissionUnavailable()
			}

			decisionQ := uc.decision.Tx(tx)
			requiresPayment, err := uc.contractRequiresInitialPaymentInTx(ctx, decisionQ, contract, tx)
			if err != nil {
				return err
			}
			if !requiresPayment {
				return pointCheckoutFinancialAdmissionUnavailable()
			}

			attemptQ := uc.paymentAttempt.Tx(tx)
			latest, err := attemptQ.GetByContractIDAndPurposeWithItems(ctx, contract.ID, model.CheckoutFirstInstallmentFinancialCorePaymentPurpose)
			if err != nil {
				return err
			}

			attempt := latest
			if latest.IdempotencyKey != key {
				attempt, err = attemptQ.GetByInstallmentIDAndIdempotencyKeyWithItems(ctx, latest.InstallmentID, key)
			}

			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				if expectedPredecessor != nil && *expectedPredecessor != latest.ID {
					return cerr.Conflict(fmt.Errorf("%s: point checkout retry predecessor differs", op))
				}

				predecessor = latest.ID

				// An ambiguous/current active attempt cannot authorize another:
				// reject before fresh provider reads, then repeat under locks.
				return requirePointRetryableContract(contract, requiresPayment, []model.PaymentAttempt{latest}, uc.clock.Now().UTC())
			}

			if err != nil {
				return err
			}

			if !buyerCommandKindMatches(attempt, false) {
				return cerr.Conflict(fmt.Errorf("%s: point checkout retry command kind differs", op))
			}

			prepared = pointAttemptOutput(contract, attempt)
			found = true
			return nil
		})
	})
	return prepared, predecessor, found, err
}

func pointAttemptOutput(contract model.Contract, attempt model.PaymentAttempt) CreateContractOutput {
	return CreateContractOutput{Result: CreateContractResultAlreadyExists, Contract: contract, PaymentRequired: true, PaymentAttempt: attempt}
}

func (uc *UseCase) submitPointRetry(ctx context.Context, prepared CreateContractOutput) (CreateContractOutput, error) {
	if prepared.Contract.Status != model.PaymentPendingContractStatus ||
		prepared.PaymentAttempt.State == model.SucceededPaymentAttemptState ||
		prepared.PaymentAttempt.FinancialPaidAt != nil || prepared.PaymentAttempt.AppliedAt != nil ||
		contractHasFinancialRecognition(prepared.Contract) ||
		strings.TrimSpace(optionalStringValue(prepared.Contract.SuccessfulFinancialPaymentAttemptID)) != "" {
		return withoutPointPaymentAction(prepared), nil
	}

	if prepared.PaymentAttempt.State == model.FailedPaymentAttemptState || prepared.PaymentAttempt.State == model.CanceledPaymentAttemptState {
		return CreateContractOutput{}, checkoutPaymentAttemptTerminalStateError(prepared.PaymentAttempt.State)
	}

	if !prepared.Contract.AllowsCheckoutPaymentInitiationAt(uc.clock.Now().UTC()) {
		return withoutPointPaymentAction(prepared), nil
	}

	// The preparation flag still represents the frozen activation mode.
	// Only the returned projection represents the customer's present action.
	submitted, err := uc.SubmitPreparedCheckoutFulfillment(ctx, prepared)
	if err != nil {
		return CreateContractOutput{}, err
	}

	if submitted.Contract.Status != model.PaymentPendingContractStatus ||
		submitted.PaymentAttempt.State != model.SubmittedPaymentAttemptState ||
		submitted.PaymentAttempt.FinancialPaidAt != nil || submitted.PaymentAttempt.AppliedAt != nil ||
		!model.CheckoutPaymentSessionUsableAt(submitted.Contract, submitted.PaymentAttempt, uc.clock.Now().UTC()) {
		return withoutPointPaymentAction(submitted), nil
	}

	return submitted, nil
}

func withoutPointPaymentAction(prepared CreateContractOutput) CreateContractOutput {
	prepared.PaymentRequired = false
	prepared.Payment = CheckoutPaymentOutput{}
	return prepared
}

func requirePointRetryableContract(contract model.Contract, requiresPayment bool, attempts []model.PaymentAttempt, now time.Time) error {
	const op = "contractuc.requirePointRetryableContract"
	if !contract.AllowsCheckoutPaymentInitiationAt(now) || !requiresPayment ||
		contract.FinancialMerchantEntitlementID != nil || strings.TrimSpace(optionalStringValue(contract.FinancialReceivableID)) != "" ||
		strings.TrimSpace(optionalStringValue(contract.SuccessfulFinancialPaymentAttemptID)) != "" || len(attempts) == 0 {
		return cerr.Conflict(fmt.Errorf("%s: contract is not eligible for a new payment attempt", op))
	}

	for _, attempt := range attempts {
		if attempt.Purpose != model.CheckoutFirstInstallmentFinancialCorePaymentPurpose || attempt.ContractID != contract.ID ||
			(attempt.State != model.FailedPaymentAttemptState && attempt.State != model.CanceledPaymentAttemptState) ||
			!attempt.FinancialOutcomeResolved || attempt.FinancialPaidAt != nil || attempt.AppliedAt != nil {
			return cerr.Conflict(fmt.Errorf("%s: original payment outcome is unresolved or successful", op))
		}
	}

	return nil
}

func createPointRetryAttempt(ctx context.Context, q repo.PaymentAttemptTxQueryer, contract model.Contract, current model.PaymentAttempt, key string, now time.Time) (model.PaymentAttempt, error) {
	const op = "contractuc.createPointRetryAttempt"
	amount, ok := model.PayableAmountFromItems(current.Items)
	if !ok || amount != current.AmountMinor || amount != contract.PayableNowAmountMinor || current.Currency != contract.Currency || current.ContractID != contract.ID || current.Purpose != model.CheckoutFirstInstallmentFinancialCorePaymentPurpose || !isCheckoutPaymentIdempotencyKey(contract.ID, current.IdempotencyKey) {
		return model.PaymentAttempt{}, cerr.InternalError(fmt.Errorf("%s: inconsistent original payment snapshot", op))
	}

	successURL := strings.TrimSpace(optionalStringValue(current.SuccessReturnURL))
	failureURL := strings.TrimSpace(optionalStringValue(current.FailureReturnURL))
	cancelURL := strings.TrimSpace(optionalStringValue(current.CancelReturnURL))
	if successURL == "" || failureURL == "" || cancelURL == "" {
		return model.PaymentAttempt{}, cerr.InternalError(fmt.Errorf("%s: missing original payment URLs", op))
	}

	created, err := q.CreateCheckoutWithItems(ctx,
		contract.ID, current.InstallmentID, current.AmountMinor, current.Currency, current.Channel,
		key, current.RequestFingerprint, optionalStringValue(current.TenantID), optionalStringValue(current.ContextID),
		current.ProviderCode, successURL, failureURL, cancelURL, current.Items, &current.ID, now, now)
	if err != nil {
		return model.PaymentAttempt{}, err
	}

	if obligationID := strings.TrimSpace(optionalStringValue(current.FinancialCollectionObligationID)); obligationID != "" {
		bound, err := q.BindCollectionObligationIfAbsent(ctx, created.ID, obligationID, now)
		if err != nil {
			return model.PaymentAttempt{}, err
		}

		bound.Items = created.Items
		created = bound
	}

	return created, nil
}
