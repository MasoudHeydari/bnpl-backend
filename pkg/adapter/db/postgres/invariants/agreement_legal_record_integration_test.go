//go:build development && integration

package invariants

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/test/support/agreementfixture"
)

func TestAgreementLegalRecordUnderRuntimePrivileges(t *testing.T) {
	f := newSecurityFixture(t)
	f.init(t)
	_, err := f.admin.Exec(f.ctx, "SET search_path TO bnpl")
	require.NoError(t, err)
	_, err = f.admin.Exec(f.ctx, agreementfixture.SeedTemplateSQL)
	require.NoError(t, err)

	agreement, merchant, subject := uuid.New(), uuid.New(), uuid.New()
	_, err = f.admin.Exec(f.ctx,
		"INSERT INTO merchant_profiles(id,external_merchant_id,display_name,status,risk_tier,max_tenure_months,jurisdiction) VALUES($1,$2,'Synthetic merchant','active','low',12,'IR')",
		merchant,
		uuid.New(),
	)
	require.NoError(t, err)

	const issue = `INSERT INTO bnpl.agreements(id,agreement_type,template_id,template_version,party_type,
		merchant_profile_id,status,document_storage_key,document_sha256,created_by,valid_from)
		VALUES($1,'merchant_cooperation',$2,1,'merchant',$3,$4,'fixture/document.pdf',$5,$6,now())`
	hash := strings.Repeat("a", 64)
	_, err = f.runtime.Exec(
		f.ctx,
		issue,
		agreement,
		agreementfixture.MerchantCooperationTemplateID,
		merchant,
		"active",
		hash,
		subject,
	)
	assertViolation(t, err, "23514")
	_, err = f.runtime.Exec(
		f.ctx,
		issue,
		agreement,
		agreementfixture.MerchantCooperationTemplateID,
		merchant,
		"pending_acceptance",
		hash,
		subject,
	)
	require.NoError(t, err)

	for _, tc := range []struct{ name, sql, code string }{
		{"terms", "UPDATE bnpl.agreements SET terms_snapshot=jsonb_build_object('changed',true) WHERE id=$1", "23514"},
		{"identity snapshot", "UPDATE bnpl.agreements SET party_snapshot=jsonb_build_object('changed',true) WHERE id=$1", "23514"},
		{"effective period", "UPDATE bnpl.agreements SET valid_to=now()+interval '1 day' WHERE id=$1", "23514"},
		{"document location", "UPDATE bnpl.agreements SET document_storage_key='fixture/other.pdf' WHERE id=$1", "23514"},
		{"template identity", "UPDATE bnpl.agreements SET template_version=2 WHERE id=$1", "42501"},
		{"activation without acceptances", "UPDATE bnpl.agreements SET status='active',governing_since=now() WHERE id=$1", "23514"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := f.runtime.Exec(f.ctx, tc.sql, agreement)
			assertViolation(t, err, tc.code)
		})
	}

	var authority uuid.UUID
	err = f.admin.QueryRow(f.ctx, `SELECT bnpl.seed_test_signing_authority($1,$2,'merchant','merchant_cooperation',NULL,now()-interval '1 minute')`,
		merchant, subject).Scan(&authority)
	require.NoError(t, err)
	const accept = `INSERT INTO bnpl.agreement_acceptances(agreement_id,signer_subject_id,signing_authority_id,document_sha256,template_version)
	   VALUES($1,$2,$3,$4,1)`
	_, err = f.runtime.Exec(
		f.ctx,
		accept,
		agreement,
		subject,
		authority,
		strings.Repeat("c", 64),
	)
	assertViolation(t, err, "23514")
	_, err = f.runtime.Exec(
		f.ctx,
		accept,
		agreement,
		uuid.New(),
		authority,
		hash,
	)
	assertViolation(t, err, "23514")
	_, err = f.runtime.Exec(
		f.ctx,
		accept,
		agreement,
		subject,
		authority,
		hash,
	)
	require.NoError(t, err)
	_, err = f.runtime.Exec(
		f.ctx,
		accept,
		agreement,
		subject,
		authority,
		hash,
	)
	assertViolation(t, err, "23505")

	_, err = f.runtime.Exec(f.ctx, `UPDATE bnpl.agreements SET status='active',governing_since=now() WHERE id=$1`, agreement)
	require.NoError(t, err)
	_, err = f.runtime.Exec(f.ctx, `UPDATE bnpl.agreement_acceptances SET evidence='{"replaced":true}'::jsonb WHERE agreement_id=$1`, agreement)
	assertViolation(t, err, "42501")
	_, err = f.runtime.Exec(f.ctx, `UPDATE bnpl.agreements SET terms_snapshot='{"replaced":true}'::jsonb WHERE id=$1`, agreement)
	assertViolation(t, err, "23514")
	_, err = f.runtime.Exec(f.ctx, `DELETE FROM bnpl.agreement_acceptances WHERE agreement_id=$1`, agreement)
	assertViolation(t, err, "42501")
}
