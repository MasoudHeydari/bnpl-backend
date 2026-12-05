package v2

import (
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
)

const (
	policyID      = "checkout_contract_approval"
	policyVersion = "v2"

	installmentCount       = 3
	decisionTTL            = 15 * time.Minute
	gracePeriodDays        = uint(4)
	maxFinancedAmountMinor = uint64(2_000_000_000)
	reminderLeadDays       = uint(3)
)

type policyV2 struct {
	ref        policy.Ref
	configured *checkout.Terms
}

// New constructs the immutable v2 checkout policy.
func New() checkout.Policy {
	return policyV2{}
}

// Ref returns the v2 checkout policy identity.
func (p policyV2) Ref() policy.Ref {
	if p.configured != nil {
		return p.ref
	}
	return policy.Ref{ID: policyID, Version: policyVersion}
}

// Terms returns the hard-coded v2 checkout business terms.
func (p policyV2) Terms() checkout.Terms {
	if p.configured != nil {
		return *p.configured
	}
	return checkout.Terms{
		CreditKind:                    model.PayInInstallmentsCreditKind,
		InstallmentCount:              installmentCount,
		DecisionTTL:                   decisionTTL,
		MaxFinancedAmountMinor:        maxFinancedAmountMinor,
		FinancingMode:                 checkout.FullFinancingOnly,
		ActivationMode:                checkout.ActivationAfterMerchantFunding,
		ScheduleAnchor:                checkout.ScheduleFromContractActivation,
		FirstInstallmentPaymentWindow: 0,
		Repayment: checkout.RepaymentTerms{
			Cadence: checkout.RepaymentCadence{
				Unit:  checkout.CadenceJalaliMonth,
				Every: 1,
			},
			GracePeriodDays: gracePeriodDays,
			Reminder: checkout.ReminderTerms{
				LeadDays: reminderLeadDays,
			},
		},
	}
}

// NewConfigured binds immutable, previously validated terms to this evaluator.
func NewConfigured(ref policy.Ref, terms checkout.Terms) checkout.Policy {
	return policyV2{ref: ref, configured: &terms}
}
