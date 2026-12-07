package agreementfixture

import "github.com/google/uuid"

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
`

// InsertMerchantAgreementSQL creates an active merchant_cooperation agreement
// for $1 (merchant_profiles.id) returning nothing; callers supply agreement id
// as $2.
const InsertMerchantAgreementSQL = `
INSERT INTO agreements (
    id,
    agreement_type,
    template_id,
    template_version,
    party_type,
    merchant_profile_id,
    status,
    party_snapshot,
    terms_snapshot,
    created_by,
    created_at,
    updated_at,
    valid_from
) VALUES (
    $2,
    'merchant_cooperation',
    'a1111111-1111-4111-8111-111111111101',
    1,
    'merchant',
    $1,
    'active',
    '{}'::jsonb,
    '{}'::jsonb,
    'a1111111-1111-4111-8111-111111111001',
    now(),
    now(),
    now()
)
`
