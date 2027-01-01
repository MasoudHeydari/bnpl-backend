package installmentrepaymentuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	repaymentpriorityv1 "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/repaymentpriority/v1"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// repaymentParty is the resolved Debtor / Payer / Actor of one repayment.
//
// The debtor is always the contract customer. A business partner payer only
// funds the session; it never becomes the debtor and the operator who starts
// the payment is never the payer.
type repaymentParty struct {
	// DebtorCustomerID is the contract customer (customer_profiles.id).
	DebtorCustomerID model.CustomerID

	// Payer funds the payment session.
	Payer model.PayerRef

	// Link is the historical partner ↔ contract link. It is set only for
	// business partner payers.
	Link *model.BusinessPartnerContractLink

	// ActorSubjectID is the operator who started a business partner payment.
	ActorSubjectID model.SubjectID
}

func (p repaymentParty) isBusinessPartner() bool {
	return p.Payer.Type == model.BusinessPartnerPayerType
}

// paymentAttemptPayer builds the immutable payer attribution record written
// next to a business partner payment attempt.
func (p repaymentParty) paymentAttemptPayer(
	attemptID model.PaymentAttemptID,
	now time.Time,
) model.PaymentAttemptPayer {
	return model.PaymentAttemptPayer{
		PaymentAttemptID:  attemptID,
		PayerType:         model.BusinessPartnerPayerType,
		BusinessPartnerID: p.Link.BusinessPartnerID,
		MembershipID:      p.Link.MembershipID,
		ActorSubjectID:    p.ActorSubjectID,
		CreatedAt:         now,
	}
}

// fingerprintContext folds the payer into the request fingerprint so an
// idempotency key cannot replay an attempt across payers or operators.
func (p repaymentParty) fingerprintContext(input CreatePaymentAttemptInput) paymentAttemptFingerprintContext {
	fingerprintContext := paymentAttemptFingerprintContext{
		TenantID:     input.TenantID.String(),
		ContextID:    input.ContextID.String(),
		ProviderCode: input.ProviderCode,
	}

	if p.isBusinessPartner() {
		fingerprintContext.PayerType = string(p.Payer.Type)
		fingerprintContext.BusinessPartnerID = p.Link.BusinessPartnerID.String()
		fingerprintContext.ActorSubjectID = p.ActorSubjectID.String()
	}

	return fingerprintContext
}

func isBusinessPartnerRepayment(input CreatePaymentAttemptInput) bool {
	return input.Payer != nil && input.Payer.Type == model.BusinessPartnerPayerType
}

// resolveRepaymentParty resolves and locks the debtor before the contract is
// locked, so both payer paths keep the customer → contract lock order.
func (uc *UseCase) resolveRepaymentParty(
	ctx context.Context,
	tx repo.Tx,
	input CreatePaymentAttemptInput,
) (repaymentParty, error) {
	if isBusinessPartnerRepayment(input) {
		return uc.resolveBusinessPartnerRepaymentParty(ctx, tx, input)
	}

	return uc.resolveCustomerRepaymentParty(ctx, tx, input)
}

func (uc *UseCase) resolveCustomerRepaymentParty(
	ctx context.Context,
	tx repo.Tx,
	input CreatePaymentAttemptInput,
) (repaymentParty, error) {
	customerProfileQ := uc.customerProfile.Tx(tx)

	profile, err := customerProfileQ.LockByExternalSubjectID(ctx, input.ExternalSubjectID)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return repaymentParty{}, contractDoesNotBelongToCustomerError(err)
		}

		return repaymentParty{}, err
	}

	payer, err := model.ResolvePayer(input.Payer, profile.ID)
	if err != nil {
		return repaymentParty{}, payerRefInvalidError()
	}

	if payer.Type != model.CustomerPayerType || *payer.CustomerID != profile.ID {
		return repaymentParty{}, payerRefInvalidError()
	}

	return repaymentParty{
		DebtorCustomerID: profile.ID,
		Payer:            payer,
	}, nil
}

// resolveBusinessPartnerRepaymentParty accepts a business partner payer when
// the partner historically stood behind the contract. Membership termination,
// suspension, and guarantee expiry deliberately do not block paying the
// obligations created while the link was in force.
func (uc *UseCase) resolveBusinessPartnerRepaymentParty(
	ctx context.Context,
	tx repo.Tx,
	input CreatePaymentAttemptInput,
) (repaymentParty, error) {
	const op = "installmentrepaymentuc.UseCase.resolveBusinessPartnerRepaymentParty"

	obligationQ := uc.businessPartnerObligation.Tx(tx)
	contractQ := uc.contract.Tx(tx)
	customerProfileQ := uc.customerProfile.Tx(tx)

	partnerID := *input.Payer.BusinessPartnerID

	link, err := obligationQ.GetContractLink(ctx, partnerID, input.ContractID)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return repaymentParty{}, contractNotLinkedToBusinessPartnerError(err)
		}

		return repaymentParty{}, fmt.Errorf("%s: load business partner contract link: %w", op, err)
	}

	contractRow, err := contractQ.GetByID(ctx, input.ContractID)
	if err != nil {
		return repaymentParty{}, fmt.Errorf("%s: load contract: %w", op, err)
	}

	if contractRow.CreditOwnerID != link.CreditOwnerID {
		return repaymentParty{}, contractNotLinkedToBusinessPartnerError(
			fmt.Errorf("%s: contract credit owner does not match the partner link", op),
		)
	}

	if _, err := customerProfileQ.LockByID(ctx, contractRow.CustomerID); err != nil {
		return repaymentParty{}, fmt.Errorf("%s: lock debtor customer profile: %w", op, err)
	}

	return repaymentParty{
		DebtorCustomerID: contractRow.CustomerID,
		Payer:            model.BusinessPartnerPayerRef(partnerID),
		Link:             &link,
		ActorSubjectID:   input.ActorSubjectID,
	}, nil
}

// repaymentPriorityCandidates returns the debtor's next payable installments
// the payer may fund. A business partner competes only among contracts it is
// linked to; obligations it never stood behind are not its priority.
func (uc *UseCase) repaymentPriorityCandidates(
	ctx context.Context,
	tx repo.Tx,
	party repaymentParty,
	nextPerContract []model.Installment,
) ([]repaymentpriorityv1.Candidate, error) {
	const op = "installmentrepaymentuc.UseCase.repaymentPriorityCandidates"

	candidates := make([]repaymentpriorityv1.Candidate, 0, len(nextPerContract))
	if !party.isBusinessPartner() {
		for _, row := range nextPerContract {
			candidates = append(candidates, repaymentpriorityv1.Candidate{Installment: row})
		}

		return candidates, nil
	}

	obligationQ := uc.businessPartnerObligation.Tx(tx)

	for _, row := range nextPerContract {
		if row.ContractID == nil {
			continue
		}

		if *row.ContractID != party.Link.ContractID {
			_, err := obligationQ.GetContractLink(ctx, party.Link.BusinessPartnerID, *row.ContractID)
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				continue
			}

			if err != nil {
				return nil, fmt.Errorf("%s: load business partner contract link: %w", op, err)
			}
		}

		candidates = append(candidates, repaymentpriorityv1.Candidate{Installment: row})
	}

	return candidates, nil
}
