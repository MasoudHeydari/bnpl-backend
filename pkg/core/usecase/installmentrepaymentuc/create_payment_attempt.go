package installmentrepaymentuc

import (
	"context"
	"fmt"
	"strings"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	repaymentpriorityv1 "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/repaymentpriority/v1"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CreatePaymentAttemptInput carries installment repayment initiation inputs.
//
// ExternalSubjectID is the authenticated Identity Service subject ID
// (x-auth-subject-id / customer_profiles.external_subject_id). Ownership checks use the
// resolved customer_profiles.id against contracts.customer_id.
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
					customerProfileQ := uc.customerProfile.Tx(tx)
					contractQ := uc.contract.Tx(tx)
					installmentQ := uc.installment.Tx(tx)
					installmentChargeQ := uc.installmentCharge.Tx(tx)
					paymentAttemptQ := uc.paymentAttempt.Tx(tx)
					outboxQ := uc.outbox.Tx(tx)

					profile, profileErr := customerProfileQ.LockByExternalSubjectID(ctx, input.ExternalSubjectID)
					if profileErr != nil {
						if cerr.IsCode(profileErr, cerr.CodeResourceNotFound) {
							return contractDoesNotBelongToCustomerError(profileErr)
						}

						return profileErr
					}

					customerID := profile.ID

					if _, payerErr := resolveAndValidateRepaymentPayer(input, customerID); payerErr != nil {
						return payerErr
					}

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
							paymentAttemptFingerprintContext{
								TenantID:     input.TenantID.String(),
								ContextID:    input.ContextID.String(),
								ProviderCode: input.ProviderCode,
							},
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

					priorityCandidates := make([]repaymentpriorityv1.Candidate, 0, len(nextPerContract))
					for _, row := range nextPerContract {
						priorityCandidates = append(priorityCandidates, repaymentpriorityv1.Candidate{
							Installment: row,
						})
					}

					selection := repaymentpriorityv1.New().Select(priorityCandidates, now)
					if !selection.IsSelected(input.InstallmentID) {
						return installmentIsNotCurrentPriorityRepaymentError()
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
						return cerr.NewPublic(cerr.CodeConflict, "error.installment_financial_adjustment_required", fmt.Errorf("installment %s has %s cash economics", installmentRow.ID, cash.Kind), cerr.Details{})
					}

					payableAmount := cash.AmountMinor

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

					fingerprint := paymentAttemptRequestFingerprint(
						input.ContractID,
						input.InstallmentID,
						customerID,
						contractRow.Currency,
						input.Channel,
						paymentAttemptFingerprintContext{
							TenantID:     input.TenantID.String(),
							ContextID:    input.ContextID.String(),
							ProviderCode: input.ProviderCode,
						},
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

					if err := uc.insertCreatePaymentAttemptAuditOutbox(
						ctx,
						outboxQ,
						created,
						installmentRepaymentAuditFacts{
							ExternalSubjectID: input.ExternalSubjectID,
							CustomerID:        customerID,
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

	if input.ExternalSubjectID.IsZero() {
		return externalSubjectIDRequiredError()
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

	if input.Payer != nil {
		if err := input.Payer.Validate(); err != nil {
			return payerRefInvalidError()
		}
	}

	return nil
}
