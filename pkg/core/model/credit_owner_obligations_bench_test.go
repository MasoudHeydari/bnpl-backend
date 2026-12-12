package model_test

import (
	"testing"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func BenchmarkCreditOwnerObligationsHasOpen(b *testing.B) {
	open := model.CreditOwnerObligations{UnreleasedCheckoutClaims: 1}
	closed := model.CreditOwnerObligations{}

	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		if !open.HasOpen() || closed.HasOpen() {
			b.Fatal("unexpected HasOpen")
		}
	}
}
