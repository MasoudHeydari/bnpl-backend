package creditallocationuc

import (
	"fmt"
	"testing"
)

// BenchmarkImportEligibilityPrevalidation measures the batch conflict /
// identity validation that runs before the import transaction for a full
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

func prevalidateImportBatch(rows []EligibilityInput, importMaxItems int) error {
	if len(rows) == 0 || len(rows) > importMaxItems {
		return invalidInput("rows")
	}

	groups := make(map[string]*string, len(rows))
	mobiles := make(map[string]string, len(rows))
	for _, row := range rows {
		if !nationalCodePattern.MatchString(row.NationalCode) {
			return invalidInput("national_code")
		}

		if !mobilePattern.MatchString(row.MobileE164) {
			return invalidInput("mobile_e164")
		}

		if g, ok := groups[row.NationalCode]; ok && !sameGroup(g, row.GroupCode) {
			return invalidInput("group_code")
		}

		groups[row.NationalCode] = row.GroupCode
		if n, ok := mobiles[row.MobileE164]; ok && n != row.NationalCode {
			return identityConflict()
		}

		mobiles[row.MobileE164] = row.NationalCode
	}

	return nil
}
