package agreementfixture

import (
	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ContractingSubjectID is Merchant Reference's synthetic contracting party,
// distinct from the Product/Commercial identifier and the person signing it.
var ContractingSubjectID = model.ExternalSubjectID(uuid.MustParse(contractingSubjectUUID))

const contractingSubjectUUID = "a1111111-1111-4111-8111-111111111201"

// Stable catalog IDs for fixture joins onto contracts / allocations.
var (
	MerchantCooperationTemplateID = uuid.MustParse("a1111111-1111-4111-8111-111111111101")
	SeedActorSubjectID            = uuid.MustParse("a1111111-1111-4111-8111-111111111001")
)

// TemplateVersion is the published template version seeded below.
const TemplateVersion = 1

// SeedTemplateSQL inserts the published merchant_cooperation template + version.
// Callers must run it after 000_schema.sql. Merchant-scoped agreements still
// need InsertMerchantAgreement after the merchant_profiles row exists.
const SeedTemplateSQL = `
INSERT INTO agreement_templates (
    id, code, agreement_type, name, status, current_version, created_by, created_at, updated_at
) VALUES (
    'a1111111-1111-4111-8111-111111111101',
    'merchant_cooperation_fixture',
    'merchant_cooperation',
    'Merchant cooperation (fixture)',
    'active',
    1,
    'a1111111-1111-4111-8111-111111111001',
    now(),
    now()
) ON CONFLICT (id) DO NOTHING;

INSERT INTO agreement_template_versions (
    id, template_id, version, html_body, published_at, published_by, created_by, created_at
) VALUES (
    'a1111111-1111-4111-8111-111111111102',
    'a1111111-1111-4111-8111-111111111101',
    1,
    '<html><body>fixture</body></html>',
    now(),
    'a1111111-1111-4111-8111-111111111001',
    'a1111111-1111-4111-8111-111111111001',
    now()
) ON CONFLICT (id) DO NOTHING;

-- Build a genuine lifecycle fixture without privileged bypasses. This function
-- is installed exclusively in disposable test schemas.
CREATE OR REPLACE FUNCTION seed_test_signing_authority(pid uuid, subject uuid, party text, kind text, currency text, valid_from timestamptz) RETURNS uuid
LANGUAGE plpgsql AS $authority$
DECLARE
    authority uuid;
    approval uuid := gen_random_uuid();
    reviewer uuid := gen_random_uuid();
    validator uuid := gen_random_uuid();
    digest constant text := repeat('b', 64);
    accepted_after timestamptz := valid_from + interval '1 second';
    typed_scope jsonb := jsonb_build_object('version',1,'agreement_type',kind);
BEGIN
    IF currency IS NOT NULL THEN
        typed_scope := typed_scope || jsonb_build_object('currency', currency);
    END IF;
    INSERT INTO signing_authorities (
        subject_id, party_type, party_id, scope, submitted_by, evidence_sha256, evidence_source,
        evidence_reference, evidence_storage_key, valid_from, status
    ) VALUES (
        subject, party, pid, typed_scope, subject, digest, 'identity_document', 'test-evidence',
        'signing-authority-evidence/sha256/' || digest, valid_from, 'pending_review'
    ) RETURNING id INTO authority;

    INSERT INTO decisions (id,type,target_type,target_id,outcome,reason_codes,policy_id,policy_version,jurisdiction,
      actor_type,actor_id,decided_at)
    VALUES (approval,'eligibility','signing_authority',authority,'approved',ARRAY['SIGNING_AUTHORITY_APPROVED'],
      'signing-authority','v1','IR','admin',reviewer,accepted_after);

    UPDATE signing_authorities SET validated_by=validator, validated_at=accepted_after WHERE id=authority;
    UPDATE signing_authorities SET status='approved', reviewed_by=reviewer, reviewed_at=accepted_after,
        last_decision_id=approval WHERE id=authority;
    RETURN authority;
END;
$authority$;

CREATE OR REPLACE FUNCTION seed_test_merchant_agreement(
    mid uuid, aid uuid, terms jsonb DEFAULT '{}'::jsonb, attributed boolean DEFAULT true
) RETURNS void
LANGUAGE plpgsql AS $seed$
DECLARE
    actor constant uuid := 'a1111111-1111-4111-8111-111111111001';
    authority uuid;
    at_time timestamptz := CURRENT_TIMESTAMP;
    document_hash constant text := repeat('a', 64);
    snapshot jsonb := '{}'::jsonb;
BEGIN
    IF attributed THEN
        SELECT jsonb_build_object(
            'schema', 1,
            'name', 'Fixture Merchant',
            'counterparty', jsonb_build_object(
                'name', 'Fixture Merchant',
                'source', 'merchant_legal_reference_v1',
                'merchant_version', greatest(aggregate_version, 1),
                'merchant_legal', jsonb_build_object(
                    'external_merchant_id', external_merchant_id,
                    'subject_id', coalesce(external_subject_id, '` + contractingSubjectUUID + `'::uuid),
                    'kind', 'company',
                    'national_identifier', '10000000001',
                    'legal_data_version', 'fixture-reference-v1',
                    'evidence_reference', 'fixture-merchant-legal-evidence',
                    'verified_at', at_time
                )
            ),
            'issuer', jsonb_build_object(
                'name', 'Fixture BNPL Issuer',
                'registration_id', '10000000002',
                'authority_subject_id', 'fixture-bnpl-issuer',
                'source', 'bnpl_issuer_configuration',
                'source_revision', 1
            )
        ) INTO STRICT snapshot
        FROM merchant_profiles WHERE id = mid;
    END IF;

    INSERT INTO agreements (
        id, agreement_type, template_id, template_version, party_type, merchant_profile_id,
        status, party_snapshot, terms_snapshot, created_by, created_at, updated_at, valid_from,
        document_storage_key, document_sha256
    ) VALUES (
        aid, 'merchant_cooperation', 'a1111111-1111-4111-8111-111111111101', 1, 'merchant', mid,
        'pending_acceptance', snapshot, terms, actor, at_time, at_time, at_time,
        'fixtures/' || aid::text || '.pdf', document_hash
    );

    authority := seed_test_signing_authority(mid, actor, 'merchant', 'merchant_cooperation', NULL, at_time - interval '1 minute');

    INSERT INTO agreement_acceptances (
        agreement_id, signer_subject_id, signing_authority_id, document_sha256, template_version, accepted_at
    ) VALUES (aid, actor, authority, document_hash, 1, at_time);

    UPDATE agreements SET status = 'active', governing_since = at_time WHERE id = aid;
END;
$seed$;
`

// InsertMerchantAgreementSQL creates an issued, accepted and active synthetic
// merchant cooperation agreement for $1 (profile) and $2 (agreement ID).
const InsertMerchantAgreementSQL = `SELECT seed_test_merchant_agreement($1, $2)`

// InsertHistoricalMerchantAgreementSQL is explicit non-attributed historical
// evidence, for tests that operate on already committed financial obligations.
const InsertHistoricalMerchantAgreementSQL = `SELECT seed_test_merchant_agreement($1, $2, '{}'::jsonb, false)`

// InsertTypedMerchantAgreementSQL adds the exact signed commercial snapshot as $3.
const InsertTypedMerchantAgreementSQL = `SELECT seed_test_merchant_agreement($1, $2, $3::jsonb)`
