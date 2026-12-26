package v1

import (
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
)

const (
	policyID      = "checkout_contract_approval"
	policyVersion = "v1"

	installmentCount       = 4
	decisionTTL            = 15 * time.Minute
	gracePeriodDays        = uint(5)
	maxFinancedAmountMinor = uint64(2_000_000_000)
	reminderLeadDays       = uint(3)

	// firstInstallmentPaymentWindow is how long the customer has to pay the
	// first installment after it is offered. It is aligned with decisionTTL
	// by value, though the two remain independent, explicitly separate terms.
	firstInstallmentPaymentWindow = 15 * time.Minute
)

type policyV1 struct {
	ref        policy.Ref
	configured *checkout.Terms
}

// New constructs the v1 checkout policy. The returned value is immutable and
// entirely hard-coded; there is no config/DB/rule-engine input.
func New() checkout.Policy {
	return policyV1{}
}

// Ref returns the v1 checkout policy identity.
func (p policyV1) Ref() policy.Ref {
	if p.configured != nil {
		return p.ref
	}
	return policy.Ref{ID: policyID, Version: policyVersion}
}

// Terms returns the hard-coded v1 checkout business terms.
func (p policyV1) Terms() checkout.Terms {
	if p.configured != nil {
		return *p.configured
	}
	return checkout.Terms{
		CreditKind:                    model.PayInInstallmentsCreditKind,
		InstallmentCount:              installmentCount,
		DecisionTTL:                   decisionTTL,
		MaxFinancedAmountMinor:        maxFinancedAmountMinor,
		FinancingMode:                 checkout.PartialWithUpfrontFinancing,
		ActivationMode:                checkout.ActivationAfterInitialPayment,
		ScheduleAnchor:                checkout.ScheduleFromContractActivation,
		FirstInstallmentPaymentWindow: firstInstallmentPaymentWindow,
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
	return policyV1{ref: ref, configured: &terms}
}
