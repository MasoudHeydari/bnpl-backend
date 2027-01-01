package invariants

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPrivilegeRegistryMatchesInitialSchema(t *testing.T) {
	baseline, e := os.ReadFile("../migrationsrp/" + PrivilegeMigration)
	require.NoError(t, e)
	require.Equal(t, PrivilegeMigrationSHA256, MigrationFingerprint(baseline))

	migrationSQL := string(baseline)

	seen := map[string]bool{}
	for _, p := range PrivilegeRegistry() {
		require.False(t, seen[p.Table])
		seen[p.Table] = true
		require.Equal(t, "bnpl", p.Schema)
		require.NotEmpty(t, p.Description)
		require.Equal(t, PrivilegeMigration, p.Migration)
		for _, op := range p.Operations {
			require.Contains(t, []Operation{SelectOperation, InsertOperation, UpdateOperation}, op)
		}

		if p.Table == "repayment_batch_reversal_observations" {
			require.ElementsMatch(t, []Operation{SelectOperation, InsertOperation}, p.Operations)
			require.Empty(t, p.UpdateColumns)
			require.Contains(t, migrationSQL, "GRANT SELECT, INSERT ON bnpl.repayment_batch_reversal_observations TO bnpl;")
		}

		if len(p.UpdateColumns) > 0 {
			require.NotContains(t, p.Operations, UpdateOperation)
			require.Truef(
				t,
				strings.Contains(
					migrationSQL,
					"GRANT UPDATE ("+strings.Join(p.UpdateColumns, ", ")+") ON bnpl."+p.Table+" TO bnpl;",
				) || grantColumnsCovered(migrationSQL, p.Table, p.UpdateColumns),
				"missing reviewed UPDATE column grant for bnpl.%s",
				p.Table,
			)
		}

	}
	require.Len(t, seen, 94)
	require.Contains(t, seen, "repayment_batch_reversal_observations")
	require.Contains(t, seen, "merchant_onboarding_continuations")
	require.Contains(t, seen, "merchant_point_plan_controls")
	require.Contains(t, seen, "merchant_onboarding_reviews")
	require.Contains(t, seen, "financial_command_executions")
	require.Contains(t, seen, "point_checkout_financial_confirmations")
	require.Contains(t, seen, "checkout_point_decision_sources")
	require.Contains(t, seen, "merchant_point_eligibility_history")
	require.Contains(t, seen, "merchant_onboarding_consents")
	require.Contains(t, seen, "merchant_onboarding_drafts")
	require.Contains(t, seen, "merchant_acceptance_point_lifecycle")
	require.Contains(t, seen, "merchant_acceptance_points")
	require.NotContains(t, seen, "credit_eligibility_mobiles")
	require.Contains(t, seen, "merchant_settlement_adjustments")
	require.Contains(t, seen, "merchant_settlement_refund_inbox")
	require.Contains(t, seen, "merchant_participation_requests")
	require.Contains(t, seen, "merchant_financing_eligibilities")
	require.NotContains(t, seen, "merchant_presences")
	require.Contains(t, seen, "merchant_payment_links")
	require.Contains(t, seen, "merchant_payment_link_issuance_deliveries")
	require.Contains(t, seen, "agreements")
	require.Contains(t, seen, "agreement_acceptances")
	require.Contains(t, seen, "signing_authorities")
	a := PrivilegeRegistry()
	a[0].Operations[0] = "DELETE"
	require.Equal(t, SelectOperation, PrivilegeRegistry()[0].Operations[0])
}

// grantColumnsCovered reports whether every required UPDATE column appears in
// one or more GRANT UPDATE (...) statements for the table.
func grantColumnsCovered(sql, table string, required []string) bool {
	marker := ") ON bnpl." + table + " TO bnpl;"
	granted := map[string]bool{}
	for {
		end := strings.Index(sql, marker)
		if end < 0 {
			break
		}
		head := sql[:end]
		start := strings.LastIndex(head, "GRANT UPDATE (")
		if start < 0 {
			sql = sql[end+len(marker):]
			continue
		}
		cols := head[start+len("GRANT UPDATE ("):]
		for _, c := range strings.Split(cols, ",") {
			granted[strings.TrimSpace(c)] = true
		}
		sql = sql[end+len(marker):]
	}
	for _, c := range required {
		if !granted[c] {
			return false
		}
	}

	return true
}
