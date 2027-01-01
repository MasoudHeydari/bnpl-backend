package installmentrepaymentuc

import (
	"context"
	"fmt"
	"strings"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	paymentlimitsv1 "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/paymentlimits/v1"
	repaymentpriorityv1 "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/repaymentpriority/v1"
	"github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/repaymentselection"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CreatePaymentAttemptInput carries installment repayment initiation inputs.
//
// Self-paid repayment: ExternalSubjectID is the authenticated Identity Service
// subject ID (x-auth-subject-id / customer_profiles.external_subject_id).
// Ownership checks use the resolved customer_profiles.id against
// contracts.customer_id. Payer is nil or the same customer and
// ActorSubjectID is empty.
//
// Business partner repayment: Payer is a business partner reference,
// ActorSubjectID is the authenticated operator, and ExternalSubjectID is
// empty. The contract must be historically linked to the partner; the debtor
// is taken from the contract. Callers must authorize the operator for the
// partner before calling.
type CreatePaymentAttemptInput struct {
	// TenantID identifies the tenant.
	TenantID model.TenantID
	// ContextID identifies the payment context.
	ContextID model.ContextID

	// ContractID identifies the contract.
	ContractID model.ContractID
	// InstallmentID identifies the installment.
	InstallmentID model.InstallmentID

	// ExternalSubjectID is the Identity Service subject mapped to customer_profiles.external_subject_id.
	ExternalSubjectID model.ExternalSubjectID

	// IdempotencyKey is the client idempotency key for the operation.
	IdempotencyKey string
	// Channel is the payment initiation channel.
	Channel model.PaymentChannel
	// ProviderCode optionally selects the Financial Core checkout payment provider.
	ProviderCode string

	// Payer optionally identifies who funds the payment session. Nil means the
	// contract customer (debtor) pays for themselves.
	Payer *model.PayerRef

	// ActorSubjectID is the operator who starts a business partner payment.
	// It is required with a business partner Payer and forbidden otherwise.
	ActorSubjectID model.SubjectID
}

// CreatePaymentAttemptOutput reports installment repayment initiation results.
type CreatePaymentAttemptOutput struct {
	// Result reports the use-case outcome classification.
	Result CreatePaymentAttemptResult
	// PaymentAttempt is the created or replayed payment attempt.
	PaymentAttempt model.PaymentAttempt
}

// CreatePaymentAttempt queues a BNPL installment repayment through the transactional outbox.
func (uc *UseCase) CreatePaymentAttempt(
	ctx context.Context,
	input CreatePaymentAttemptInput,
) (CreatePaymentAttemptOutput, error) {
	const op = "installmentrepaymentuc.UseCase.CreatePaymentAttempt"

	if err := validateCreatePaymentAttemptInput(input); err != nil {
		return CreatePaymentAttemptOutput{}, err
	}

	uc.observer.RepaymentRequested(ctx, input.ContractID, input.InstallmentID)

	now := uc.clock.Now().UTC()

	var (
		paymentAttempt model.PaymentAttempt
		result         CreatePaymentAttemptResult
	)

	err := uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(
				ctx,
				func(ctx context.Context, tx repo.Tx) error {
					contractQ := uc.contract.Tx(tx)
					installmentQ := uc.installment.Tx(tx)
					installmentChargeQ := uc.installmentCharge.Tx(tx)
					paymentAttemptQ := uc.paymentAttempt.Tx(tx)
					paymentAttemptPayerQ := uc.paymentAttemptPayer.Tx(tx)
					outboxQ := uc.outbox.Tx(tx)

					party, partyErr := uc.resolveRepaymentParty(ctx, tx, input)
					if partyErr != nil {
						return partyErr
					}

					customerID := party.DebtorCustomerID
					fingerprintContext := party.fingerprintContext(input)

					// Exact idempotent replay takes precedence over dynamic
					// priority eligibility so a previously accepted attempt is
					// returned even when another installment is now priority.
					existing, existingErr := paymentAttemptQ.GetByInstallmentIDAndIdempotencyKeyWithItems(
						ctx,
						input.InstallmentID,
						input.IdempotencyKey,
					)
					if existingErr == nil {
						contractRow, lockErr := contractQ.LockByID(ctx, input.ContractID)
						if lockErr != nil {
							return lockErr
						}

						if contractRow.CustomerID != customerID {
							return contractDoesNotBelongToCustomerError(
								fmt.Errorf("%s: contract does not belong to customer profile", op),
							)
						}

						fingerprint := paymentAttemptRequestFingerprint(
							input.ContractID,
							input.InstallmentID,
							customerID,
							contractRow.Currency,
							input.Channel,
							fingerprintContext,
						)
						if existing.RequestFingerprint != fingerprint {
							return idempotencyKeyConflictError(
								fmt.Errorf("%s: idempotency key reused with different payment inputs", op),
							)
						}

						paymentAttempt = existing
						result = CreatePaymentAttemptResultAlreadyExists

						return nil
					}

					if !cerr.IsCode(existingErr, cerr.CodeResourceNotFound) {
						return existingErr
					}

					contractRow, lockErr := contractQ.LockByID(ctx, input.ContractID)
					if lockErr != nil {
						return lockErr
					}

					if contractRow.CustomerID != customerID {
						return contractDoesNotBelongToCustomerError(
							fmt.Errorf("%s: contract does not belong to customer profile", op),
						)
					}

					if contractRow.Status == model.CancelingContractStatus {
						return contractIsCancelingError()
					}

					if contractRow.Status != model.ActiveContractStatus {
						return contractNotActiveError()
					}

					installmentRow, lockErr := installmentQ.LockByID(ctx, input.InstallmentID)
					if lockErr != nil {
						return lockErr
					}

					if !installmentBelongsToContract(installmentRow, input.ContractID) {
						return installmentDoesNotBelongToContractError()
					}

					if !isPayableInstallmentStatus(installmentRow.Status) {
						return installmentStatusDoesNotAllowPaymentError()
					}

					if party.isBusinessPartner() {
						// Preserve partner-specific authorization and historical
						// recovery. New partner dispatch is addressed by the
						// dedicated FC payer/obligor contract phase.
						siblings, siblingsErr := installmentQ.ListByContractID(ctx, input.ContractID)
						if siblingsErr != nil {
							return siblingsErr
						}

						if !model.IsNextPayableInSequence(installmentRow, siblings) {
							return installmentNotNextPayableError()
						}

						nextPerContract, nextErr := installmentQ.ListNextPayablePerContractByCustomerID(
							ctx,
							customerID,
						)
						if nextErr != nil {
							return nextErr
						}

						priorityCandidates, candidatesErr := uc.repaymentPriorityCandidates(
							ctx,
							tx,
							party,
							nextPerContract,
						)
						if candidatesErr != nil {
							return candidatesErr
						}

						selection := repaymentpriorityv1.New().Select(priorityCandidates, now)
						if !selection.IsSelected(input.InstallmentID) {
							return installmentIsNotCurrentPriorityRepaymentError()
						}

					} else {
						outstanding, err := installmentQ.ListCollectionsObligationsByCustomerID(ctx, customerID)
						if err != nil {
							return err
						}
						debt := make([]model.Installment, 0, len(outstanding))
						for _, obligation := range outstanding {
							debt = append(debt, obligation.Installment)
						}
						selected := map[model.InstallmentID]struct{}{input.InstallmentID: {}}
						if err := repaymentselection.RequireChronologicalInstallments(selected, debt, uc.clock.BusinessLocation()); err != nil {
							return err
						}
					}

					charges, chargesErr := installmentChargeQ.ListByInstallmentIDs(
						ctx,
						[]model.InstallmentID{installmentRow.ID},
					)
					if chargesErr != nil {
						return chargesErr
					}

					cash := model.ClassifyCustomerCash(installmentRow, charges)
					if cash.Kind != model.PositiveCashObligation {
						return cashAdjustmentRequiredError(fmt.Errorf("installment %s has %s cash economics", installmentRow.ID, cash.Kind))
					}

					payableAmount := cash.AmountMinor

					if err := paymentlimitsv1.ValidateAmount(installmentRow.Currency, payableAmount); err != nil {
						return err
					}

					if amountErr := model.ValidatePositiveAmountMinor(payableAmount); amountErr != nil {
						// Programming invariant: payable amount was already confirmed non-zero.
						return cerr.InternalError(fmt.Errorf("%s: installment payable amount: %w", op, amountErr))
					}

					// FC receives only the validated aggregate. BNPL retains the immutable
					// principal/charge/effect breakdown and applies it after FC confirms success.

					snapshotItems, snapshotErr := model.BuildPaymentAttemptItems(installmentRow, charges)
					if snapshotErr != nil {
						return snapshotErr
					}

					if itemTotal, ok := model.PayableAmountFromItems(snapshotItems); !ok || itemTotal != payableAmount {
						// Programming invariant: snapshot items must match computed payable amount.
						return cerr.InternalError(fmt.Errorf("%s: payment attempt snapshot total is inconsistent", op))
					}

					// An organizational payer that Financial Core cannot accept
					// yet must not leave an active attempt behind: it would hold
					// the installment's single in-flight slot and block the
					// debtor's own repayment until the session TTL.
					if party.isBusinessPartner() {
						if payerErr := validateFinancialCoreRepaymentPayer(input); payerErr != nil {
							return payerErr
						}
					}

					fingerprint := paymentAttemptRequestFingerprint(
						input.ContractID,
						input.InstallmentID,
						customerID,
						contractRow.Currency,
						input.Channel,
						fingerprintContext,
					)

					created, createErr := paymentAttemptQ.CreateWithItems(
						ctx,
						input.ContractID,
						input.InstallmentID,
						payableAmount,
						contractRow.Currency,
						model.CreatedPaymentAttemptState,
						input.Channel,
						input.IdempotencyKey,
						fingerprint,
						snapshotItems,
						now,
						now,
					)
					if createErr != nil {
						if cerr.IsCode(createErr, cerr.CodeConflict) {
							return activePaymentAttemptExistsError(createErr)
						}

						return createErr
					}

					providerCode := optionalTrimmedString(input.ProviderCode)
					bound, bindErr := paymentAttemptQ.BindFinancialRequestContextIfAbsent(
						ctx,
						created.ID,
						input.TenantID.String(),
						input.ContextID.String(),
						providerCode,
						uc.paymentReturnURL,
						uc.paymentReturnURL,
						uc.paymentReturnURL,
						now,
					)
					if bindErr != nil {
						return bindErr
					}

					bound.Items = created.Items
					created = bound

					if party.isBusinessPartner() {
						if _, payerErr := paymentAttemptPayerQ.Create(
							ctx,
							party.paymentAttemptPayer(created.ID, now),
						); payerErr != nil {
							return fmt.Errorf("%s: record business partner payer: %w", op, payerErr)
						}
					}

					if err := uc.insertCreatePaymentAttemptAuditOutbox(
						ctx,
						outboxQ,
						created,
						installmentRepaymentAuditFacts{
							ExternalSubjectID: input.ExternalSubjectID,
							CustomerID:        customerID,
							Party:             party,
							Installment:       installmentRow,
							Charges:           charges,
						},
						now,
					); err != nil {
						return err
					}

					paymentAttempt = created
					result = CreatePaymentAttemptResultQueued

					return nil
				},
			)
		},
	)
	if err != nil {
		return CreatePaymentAttemptOutput{}, err
	}

	switch result {
	case CreatePaymentAttemptResultQueued:
		uc.observer.PaymentAttemptCreated(ctx, paymentAttempt.ContractID, paymentAttempt.ID)

	case CreatePaymentAttemptResultAlreadyExists:
		uc.observer.PaymentAttemptReplayed(ctx, paymentAttempt.ContractID, paymentAttempt.ID)
	}

	paymentAttempt, err = uc.ensureFinancialCoreInstallmentPayment(ctx, paymentAttempt, input)
	if err != nil {
		return CreatePaymentAttemptOutput{}, err
	}

	return CreatePaymentAttemptOutput{
		Result:         result,
		PaymentAttempt: paymentAttempt,
	}, nil
}

const (
	maxInstallmentIdempotencyKeyLength = 256
)

func validateCreatePaymentAttemptInput(input CreatePaymentAttemptInput) error {
	if input.TenantID.IsZero() {
		return tenantIDRequiredError()
	}

	if input.ContextID.IsZero() {
		return contextIDRequiredError()
	}

	if input.ContractID.IsZero() {
		return contractIDRequiredError()
	}

	if input.InstallmentID.IsZero() {
		return installmentIDRequiredError()
	}

	if err := validateCreatePaymentAttemptParty(input); err != nil {
		return err
	}

	if strings.TrimSpace(input.IdempotencyKey) == "" ||
		len(strings.TrimSpace(input.IdempotencyKey)) > maxInstallmentIdempotencyKeyLength {
		return idempotencyKeyInvalidError()
	}

	if !input.Channel.IsValid() {
		return paymentChannelInvalidError()
	}

	if len(strings.TrimSpace(input.ProviderCode)) > 128 {
		return providerCodeTooLongError()
	}

	return nil
}

func validateCreatePaymentAttemptParty(input CreatePaymentAttemptInput) error {
	if input.Payer != nil {
		if err := input.Payer.Validate(); err != nil {
			return payerRefInvalidError()
		}
	}

	if isBusinessPartnerRepayment(input) {
		if input.ActorSubjectID.IsZero() {
			return actorSubjectIDRequiredError()
		}

		if !input.ExternalSubjectID.IsZero() {
			return payerRefInvalidError()
		}

		return nil
	}

	if input.ExternalSubjectID.IsZero() {
		return externalSubjectIDRequiredError()
	}

	if !input.ActorSubjectID.IsZero() {
		return payerRefInvalidError()
	}

	return nil
}
