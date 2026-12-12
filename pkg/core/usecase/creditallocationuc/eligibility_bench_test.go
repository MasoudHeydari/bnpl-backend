package creditallocationuc

import (
	"fmt"
	"testing"
)

// BenchmarkImportEligibilityPrevalidation measures the batch conflict /
// identity validation used by a new import for a full
// Phase-2 batch (1000 rows). It does not touch PostgreSQL.
func BenchmarkImportEligibilityPrevalidation(b *testing.B) {
	const batch = 1000
	group := "bank_employees"
	rows := make([]EligibilityInput, batch)
	for i := 0; i < batch; i++ {
		rows[i] = EligibilityInput{
			NationalCode: fmt.Sprintf("%010d", i+1),
			MobileE164:   fmt.Sprintf("+98912%07d", i),
			GroupCode:    &group,
		}
	}

	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		if err := prevalidateImportBatch(rows, batch); err != nil {
			b.Fatal(err)
		}
	}
}
