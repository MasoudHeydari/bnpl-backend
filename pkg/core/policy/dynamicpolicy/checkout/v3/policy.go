package v3

import (
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
)

// Version v3 introduces a distinct pay-next-month credit product without
// altering the immutable installment policies v1/v2.
const (
	policyID      = "checkout_contract_approval"
	policyVersion = "v3"

	installmentCount = 1
	decisionTTL      = 15 * time.Minute
	// Monthly installments are due at the end of day 1 of the following Jalali
	// month (Asia/Tehran) and receive four grace days before overdue.
	gracePeriodDays        = uint(4)
	maxFinancedAmountMinor = uint64(2_000_000_000)
	reminderLeadDays       = uint(3)
)

type policyV3 struct {
	ref        policy.Ref
	configured *checkout.Terms
}

// New creates the reviewed immutable next-month checkout policy.
func New() checkout.Policy { return policyV3{} }

func (p policyV3) Ref() policy.Ref {
	if p.configured != nil {
		return p.ref
	}
	return policy.Ref{ID: policyID, Version: policyVersion}
}

func (p policyV3) Terms() checkout.Terms {
	if p.configured != nil {
		return *p.configured
	}
	return checkout.Terms{
		CreditKind:                    model.PayNextMonthCreditKind,
		DueDateRule:                   checkout.DueNextJalaliMonthFirst,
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
			Reminder:        checkout.ReminderTerms{LeadDays: reminderLeadDays},
		},
	}
}

// NewConfigured binds immutable, previously validated terms to this evaluator.
func NewConfigured(ref policy.Ref, terms checkout.Terms) checkout.Policy {
	return policyV3{ref: ref, configured: &terms}
}
