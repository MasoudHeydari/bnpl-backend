package businesspartnerobligationuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/installmentrepaymentuc"
)

// PayInput starts a repayment of one installment funded by the partner.
type PayInput struct {
	// BusinessPartnerID is the payer.
	BusinessPartnerID model.BusinessPartnerID

	// ActorSubjectID is the operator acting for the partner. The operator is
	// the actor, never the payer.
	ActorSubjectID model.SubjectID

	// TenantID identifies the tenant.
	TenantID model.TenantID

	// ContextID identifies the payment context.
	ContextID model.ContextID

	// ContractID identifies the debtor's contract.
	ContractID model.ContractID

	// InstallmentID identifies the installment to pay.
	InstallmentID model.InstallmentID

	// IdempotencyKey is the client idempotency key for the operation.
	IdempotencyKey string

	// Channel is the payment initiation channel.
	Channel model.PaymentChannel

	// ProviderCode optionally selects the Financial Core payment provider.
	ProviderCode string
}

// Pay starts a repayment where the partner is the payer, the contract
// customer stays the debtor, and the operator is the actor.
//
// Only an operator with an approved signing authority for the partner may
// pay. The contract must be historically linked to the partner; a terminated
// membership or an expired guarantee does not block paying it. Paying reduces
// exposure only after Financial Core confirms success and never reactivates
// an expired credit account.
//
// Until Financial Core accepts an organizational payer, new payment initiation
// fails closed before creating an attempt or outbox command. Historical exact
// replay remains available under the original authorization.
func (uc *UseCase) Pay(
	ctx context.Context,
	input PayInput,
) (installmentrepaymentuc.CreatePaymentAttemptOutput, error) {
	if err := validateCaller(input.BusinessPartnerID, PartnerOperatorAccess, input.ActorSubjectID); err != nil {
		return installmentrepaymentuc.CreatePaymentAttemptOutput{}, err
	}

	now := uc.clock.Now().UTC()

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return uc.authorize(
			ctx,
			conn,
			input.BusinessPartnerID,
			PartnerOperatorAccess,
			input.ActorSubjectID,
			now,
		)
	})
	if err != nil {
		return installmentrepaymentuc.CreatePaymentAttemptOutput{}, err
	}

	payer := model.BusinessPartnerPayerRef(input.BusinessPartnerID)

	return uc.repayment.CreatePaymentAttempt(ctx, installmentrepaymentuc.CreatePaymentAttemptInput{
		TenantID:       input.TenantID,
		ContextID:      input.ContextID,
		ContractID:     input.ContractID,
		InstallmentID:  input.InstallmentID,
		IdempotencyKey: input.IdempotencyKey,
		Channel:        input.Channel,
		ProviderCode:   input.ProviderCode,
		Payer:          &payer,
		ActorSubjectID: input.ActorSubjectID,
	})
}
