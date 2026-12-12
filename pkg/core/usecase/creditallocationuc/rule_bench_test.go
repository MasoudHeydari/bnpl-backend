package creditallocationuc

import (
	"testing"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// BenchmarkValidateAllocationRule measures commercial guardrails applied on
// every PutRule / PutDefault before the configuration lock.
func BenchmarkValidateAllocationRule(b *testing.B) {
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
		if err := validateRule(input); err != nil {
			b.Fatal(err)
		}
	}
}
