package invariants

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRegistryMatchesInitialSchema(t *testing.T) {
	sql, e := os.ReadFile("../migrationsrp/" + Migration)
	require.NoError(t, e)
	sum := sha256.Sum256(sql)
	require.Equal(t, MigrationSHA256, "sha256:"+hex.EncodeToString(sum[:]))

	bodies := map[string]string{}
	const functionPattern = `(?is)CREATE\s+(?:OR\s+REPLACE\s+)?FUNCTION\s+bnpl\.(\w+)\s*\(\s*\)\s+RETURNS\s+trigger\s+` +
		`LANGUAGE\s+plpgsql(?:\s+SECURITY\s+DEFINER)?\s+SET\s+search_path\s*=\s*pg_catalog,\s*bnpl(?:,\s*pg_temp)?\s+AS\s+` +
		`\$body\$(.*?)\$body\$;`
	for _, m := range regexp.MustCompile(functionPattern).FindAllStringSubmatch(string(sql), -1) {
		sum := sha256.Sum256([]byte(m[2]))
		bodies[m[1]] = hex.EncodeToString(sum[:])
	}

	triggers := map[string]bool{}
	const triggerPattern = `(?i)CREATE\s+(?:CONSTRAINT\s+)?TRIGGER\s+(\w+)\b`
	for _, m := range regexp.MustCompile(triggerPattern).FindAllStringSubmatch(string(sql), -1) {
		triggers[m[1]] = true
	}

	seen := map[string]bool{}
	for _, v := range Registry() {
		require.False(t, seen[v.Trigger])
		seen[v.Trigger] = true
		if v.Trigger == "guard_merchant_onboarding_review" {
			require.Equal(t, "merchant_onboarding_reviews", v.Table)
			require.Equal(t, "bnpl", v.Schema)
		}
		require.NotEmpty(t, v.Description)
		require.NotEmpty(t, v.Guidance)
		require.Equal(t, bodies[v.Function], v.FunctionSHA256)
		require.True(t, triggers[v.Trigger])
	}

	require.Len(t, seen, 69)
	require.Contains(t, seen, "payment_attempt_sep_retry_lineage")
	require.Contains(t, seen, "guard_repayment_batch_snapshot")
	require.Contains(t, seen, "guard_merchant_point_plan_control")
	require.Contains(t, seen, "guard_merchant_onboarding_review")
	require.Contains(t, seen, "credit_owner_checkout_claims_immutable")
	require.Contains(t, seen, "checkout_sessions_person_claim")
	require.Contains(t, seen, "release_checkout_claim_after_activation")
	require.Contains(t, seen, "guard_financial_command_execution")
	require.Contains(t, seen, "guard_point_checkout_financial_confirmation")
	require.Contains(t, seen, "guard_merchant_point_eligibility")
	require.Contains(t, seen, "guard_checkout_point_decision_source")
	require.Contains(t, seen, "guard_contract_point_decision_source")
	require.Contains(t, seen, "guard_merchant_onboarding_consent")
	require.Contains(t, seen, "guard_merchant_onboarding_draft")
	require.True(t, seen["enforce_merchant_payment_link_lifecycle"])
	copy := Registry()
	copy[0].Name = "corrupted"
	require.NotEqual(t, "corrupted", Registry()[0].Name)
}

func TestRuntimeReadFunctionRegistryMatchesSchema(t *testing.T) {
	sql, err := os.ReadFile("../migrationsrp/" + Migration)
	require.NoError(t, err)
	entries := RuntimeReadFunctions()
	require.Len(t, entries, 4)
	allowed := map[string]string{"point_plan_blocked": "uuid, uuid", "merchant_point_channel_held": "uuid, text", "merchant_point_channel_generation": "uuid, text", "point_live_plan_evidence": "uuid, bigint, timestamp with time zone"}
	for _, entry := range entries {
		require.Equal(t, allowed[entry.Name], entry.Arguments)
		delete(allowed, entry.Name)
		pattern := `(?is)CREATE OR REPLACE FUNCTION bnpl\.` + regexp.QuoteMeta(entry.Name) + `\b.*?LANGUAGE\s+sql\s+STABLE\s+SET\s+search_path\s*=\s*pg_catalog,\s*bnpl\s+AS\s+\$body\$(.*?)\$body\$;`
		match := regexp.MustCompile(pattern).FindStringSubmatch(string(sql))
		require.Len(t, match, 2)
		sum := sha256.Sum256([]byte(match[1]))
		require.Equal(t, entry.BodySHA256, hex.EncodeToString(sum[:]))
	}
	require.Empty(t, allowed)
}
