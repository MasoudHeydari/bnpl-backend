package creditallocationuc

import (
	"testing"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	v1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit/v1"
	v3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit/v3"
)

// BenchmarkValidateAllocationRule measures commercial guardrails applied on
// every PutRule / PutDefault before the configuration lock.
func BenchmarkValidateAllocationRule(b *testing.B) {
	uc := &UseCase{installments: v1.New(), monthly: v3.New()}
	group := "bank_employees"
	input := RuleInput{
		Scope:            model.GroupCreditAllocationScope,
		GroupCode:        &group,
		Currency:         model.IRRCurrency,
		CreditKind:       model.PayInInstallmentsCreditKind,
		Strategy:         model.FixedLimitCreditAllocationStrategy,
		FixedAmountMinor: 500_000_000,
	}

	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		if err := uc.validateRule(input); err != nil {
			b.Fatal(err)
		}
	}
}
