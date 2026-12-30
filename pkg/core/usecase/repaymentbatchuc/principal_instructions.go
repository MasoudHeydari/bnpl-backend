package repaymentbatchuc

import (
	"context"
	"fmt"
	"math"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/identifier"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const (
	principalRecoveryRuleReference = "bnpl.principal.receivable_recovery"
	principalRecoveryRuleVersion   = "1"
)

// PrincipalFinancialInstructionsResolver implements the agreed FC V10
// recognized-principal rule. It cannot invent provisioning for a charge or
// funding share, and does not make a financial RPC.
type PrincipalFinancialInstructionsResolver struct {
	ids identifier.Generator
}

var _ FinancialInstructionsResolver = (*PrincipalFinancialInstructionsResolver)(nil)

// NewPrincipalFinancialInstructionsResolver constructs the production rule
// using the same UUID generator as the remaining collection lifecycle.
func NewPrincipalFinancialInstructionsResolver(ids identifier.Generator) (*PrincipalFinancialInstructionsResolver, error) {
	const op = "repaymentbatchuc.NewPrincipalFinancialInstructionsResolver"

	if ids == nil {
		return nil, fmt.Errorf("%s: id generator is required", op)
	}

	return &PrincipalFinancialInstructionsResolver{ids: ids}, nil
}

// Resolve builds one immutable, fully allocated principal component for each
// recognized obligation. The caller owns customer selection and durable claims.
func (r *PrincipalFinancialInstructionsResolver) Resolve(ctx context.Context, obligations []Obligation) ([]FinancialInstructions, error) {
	const op = "repaymentbatchuc.PrincipalFinancialInstructionsResolver.Resolve"

	if len(obligations) == 0 {
		return nil, cerr.InvalidArgument(fmt.Errorf("%s: obligations are required", op))
	}

	instructions := make([]FinancialInstructions, 0, len(obligations))
	for _, obligation := range obligations {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		inst, contract := obligation.Installment, obligation.Contract
		if inst.ID.IsZero() || inst.ContractID == nil || *inst.ContractID != contract.ID ||
			contract.ID.IsZero() || contract.CustomerID != inst.CustomerID ||
			contract.MerchantProfileID != obligation.Merchant.ID ||
			inst.MerchantProfileID != obligation.Merchant.ID || obligation.Merchant.ExternalMerchantID.IsZero() ||
			contract.CreditAccountID != obligation.CreditAccount.ID ||
			contract.Currency != inst.Currency || obligation.CreditAccount.Currency != inst.Currency ||
			!inst.Currency.IsValid() || !inst.Status.IsActive() || contract.Status != model.ActiveContractStatus {
			return nil, cerr.Conflict(fmt.Errorf("%s: obligation identity or state mismatch", op))
		}

		if contract.FinancialMerchantEntitlementID == nil || contract.FinancialMerchantEntitlementID.IsZero() ||
			contract.ActivatedAt == nil || contract.ActivatedAt.IsZero() {
			return nil, cerr.ServiceUnavailable(fmt.Errorf("%s: authoritative recognition evidence is missing", op))
		}

		// The currently approved rule covers recognized principal only. Do not
		// silently discard a charge (including a net-zero fee/waiver pair),
		// a partial payment, or the initial purchase cash.
		for _, charge := range obligation.Charges {
			if model.IsCustomerPayableCharge(charge) {
				return nil, cerr.ServiceUnavailable(fmt.Errorf("%s: customer charge requires its own allocation authority", op))
			}
		}

		principal := inst.PrincipalAmountMinor
		if principal == 0 || principal > math.MaxInt64 || inst.PaidAmountMinor != 0 ||
			inst.UpfrontAmountMinor != 0 || obligation.PayableMinor != principal {
			return nil, cerr.ServiceUnavailable(fmt.Errorf("%s: obligation cannot use the principal-only allocation rule", op))
		}

		componentID, err := r.newID()
		if err != nil {
			return nil, err
		}
		allocationID, err := r.newID()
		if err != nil {
			return nil, err
		}

		entitlement := contract.FinancialMerchantEntitlementID.String()
		instructions = append(instructions, FinancialInstructions{
			FundingShares: []collectionpayment.FundingShare{},
			Components: []collectionpayment.Component{{
				ID: componentID, Kind: collectionpayment.PrincipalComponent,
				FinancialClaimID: entitlement, GrossMinor: principal, NetMinor: principal,
				Assessment: collectionpayment.Assessment{
					SourceType: "bnpl_installment", SourceID: inst.ID.String(), SourceVersion: 1,
					PolicyReference: principalRecoveryRuleReference, PolicyVersion: principalRecoveryRuleVersion,
					AssessedAt: contract.ActivatedAt.UTC(),
				},
				Allocations: []collectionpayment.Allocation{{
					ID: allocationID, Purpose: collectionpayment.ReceivableRecoveryPurpose,
					BeneficiaryType: "platform", AmountMinor: principal,
					RuleReference: principalRecoveryRuleReference, RuleVersion: principalRecoveryRuleVersion,
					EntitlementReference: entitlement, RecognitionReference: entitlement,
				}},
			}},
		})
	}

	return instructions, nil
}

func (r *PrincipalFinancialInstructionsResolver) newID() (uuid.UUID, error) {
	const op = "repaymentbatchuc.PrincipalFinancialInstructionsResolver.newID"

	id, err := uuid.Parse(r.ids.Generate())
	if err != nil || id == uuid.Nil {
		return uuid.Nil, cerr.InternalError(fmt.Errorf("%s: id generator returned invalid UUID", op))
	}

	return id, nil
}
