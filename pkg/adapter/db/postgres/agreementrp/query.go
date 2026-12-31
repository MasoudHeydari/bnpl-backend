package agreementrp

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	uniqueTemplateCodeConstraint = "uq_agreement_templates_code"
	uniqueAcceptanceConstraint   = "uq_agreement_acceptances_signer"
	emptyJSONObject              = `{}`
)

// templateColumns is the shared template projection used by all queries.
const templateColumns = `
	id,
	code,
	agreement_type,
	name,
	status,
	current_version,
	created_by,
	created_at,
	updated_at
`

// versionColumns is the shared template version projection used by all queries.
const versionColumns = `
	id,
	template_id,
	version,
	html_body,
	published_at,
	published_by,
	created_by,
	created_at
`

// agreementColumns is the shared agreement projection used by all queries.
const agreementColumns = `
	id,
	agreement_type,
	template_id,
	template_version,
	party_type,
	merchant_profile_id,
	business_partner_id,
	acceptance_point_id,
	master_agreement_id,
	onboarding_origin_draft_id,
	onboarding_origin_draft_revision,
	CASE WHEN agreement_type = 'acceptance_point_commercial_annex' THEN
		(terms_snapshot #>> '{merchant_terms,0,plan_id}')::uuid END AS annex_plan_id,
	CASE WHEN agreement_type = 'acceptance_point_commercial_annex' THEN
		(terms_snapshot #>> '{merchant_terms,0,plan_version_id}')::uuid END AS annex_plan_version_id,
	status,
	change_kind,
	predecessor_id,
	generation_command_id,
	generation_fingerprint,
	party_snapshot,
	terms_snapshot,
	guaranteed_limit_minor,
	guaranteed_limit_currency,
	document_storage_key,
	document_sha256,
	document_content_type,
	valid_from,
	valid_to,
	required_acceptance_count,
	last_decision_id,
	governing_since,
	superseded_at,
	created_by,
	created_at,
	updated_at
`

// acceptanceColumns is the shared acceptance projection used by all queries.
const acceptanceColumns = `
	id,
	agreement_id,
	signer_subject_id,
	signing_authority_id,
	document_sha256,
	template_version,
	accepted_at,
	evidence
`

// snapshotOrEmpty returns the snapshot, or an empty JSON object when unset, so
// NOT NULL jsonb columns never receive SQL NULL.
func snapshotOrEmpty(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage(emptyJSONObject)
	}

	return raw
}

// CreateTemplate inserts a new template and returns the persisted row. A
// duplicate code is reported as a conflict.
func CreateTemplate[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	params repo.CreateAgreementTemplateParams,
) (model.AgreementTemplate, error) {
	const op = "agreementrp.CreateTemplate"

	if !params.AgreementType.IsValid() {
		return model.AgreementTemplate{}, fmt.Errorf("%s: %w", op, model.ErrInvalidAgreementType)
	}

	if !params.Status.IsValid() {
		return model.AgreementTemplate{}, fmt.Errorf("%s: %w", op, model.ErrInvalidAgreementTemplateStatus)
	}

	err := postgres.RequiredTimes(map[string]time.Time{"created_at": params.CreatedAt})
	if err != nil {
		return model.AgreementTemplate{}, err
	}

	const query = `
INSERT INTO agreement_templates (
	code,
	agreement_type,
	name,
	status,
	current_version,
	created_by,
	created_at,
	updated_at
)
VALUES ($1, $2, $3, $4, 0, $5, $6, $6)
RETURNING` + templateColumns

	template, err := postgres.QueryOne[model.AgreementTemplate](
		ctx,
		q,
		"create agreement template",
		query,
		params.Code,
		params.AgreementType,
		params.Name,
		params.Status,
		params.CreatedBy,
		params.CreatedAt,
	)
	if err != nil {
		if postgres.IsUniqueViolation(err, uniqueTemplateCodeConstraint) {
			return model.AgreementTemplate{}, cerr.Conflict(fmt.Errorf("%s: agreement template code already exists", op))
		}

		return model.AgreementTemplate{}, fmt.Errorf("%s: %w", op, err)
	}

	return template, nil
}

// GetTemplateByID returns a template by id.
func GetTemplateByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.AgreementTemplateID,
) (model.AgreementTemplate, error) {
	const query = `SELECT` + templateColumns + `FROM agreement_templates WHERE id = $1`

	return postgres.QueryOne[model.AgreementTemplate](ctx, q, "get agreement template by id", query, id)
}

// GetTemplateByCode returns a template by its unique code.
func GetTemplateByCode[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	code string,
) (model.AgreementTemplate, error) {
	const query = `SELECT` + templateColumns + `FROM agreement_templates WHERE code = $1`

	return postgres.QueryOne[model.AgreementTemplate](ctx, q, "get agreement template by code", query, code)
}

// LockTemplateByID returns a template by id and locks it for update.
func LockTemplateByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.AgreementTemplateID,
) (model.AgreementTemplate, error) {
	const query = `SELECT` + templateColumns + `FROM agreement_templates WHERE id = $1 FOR UPDATE`

	return postgres.QueryOne[model.AgreementTemplate](ctx, q, "lock agreement template by id", query, id)
}

// ListTemplates returns templates ordered by code.
func ListTemplates[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	filter repo.AgreementTemplateListFilter,
) ([]model.AgreementTemplate, error) {
	const query = `
SELECT` + templateColumns + `
FROM agreement_templates
WHERE ($1 = '' OR agreement_type = $1)
	AND ($2 = '' OR status = $2)
ORDER BY code`

	return postgres.QueryAll[model.AgreementTemplate](
		ctx,
		q,
		"list agreement templates",
		query,
		string(filter.AgreementType),
		string(filter.Status),
	)
}

// UpdateTemplateLifecycle changes name, status, and current version and
// returns the updated row.
func UpdateTemplateLifecycle[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.AgreementTemplateID,
	name string,
	status model.AgreementTemplateStatus,
	currentVersion int,
	updatedAt time.Time,
) (model.AgreementTemplate, error) {
	const op = "agreementrp.UpdateTemplateLifecycle"

	if !status.IsValid() {
		return model.AgreementTemplate{}, fmt.Errorf("%s: %w", op, model.ErrInvalidAgreementTemplateStatus)
	}

	err := postgres.RequiredTimes(map[string]time.Time{"updated_at": updatedAt})
	if err != nil {
		return model.AgreementTemplate{}, err
	}

	const query = `
UPDATE agreement_templates
SET
	name = $2,
	status = $3,
	current_version = $4,
	updated_at = $5
WHERE id = $1
RETURNING` + templateColumns

	return postgres.QueryOne[model.AgreementTemplate](
		ctx,
		q,
		"update agreement template lifecycle",
		query,
		id,
		name,
		status,
		currentVersion,
		updatedAt,
	)
}

// CreateTemplateVersion inserts the next draft version of a template. The
// caller must hold the template lock so the max+1 allocation cannot race.
func CreateTemplateVersion[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	params repo.CreateAgreementTemplateVersionParams,
) (model.AgreementTemplateVersion, error) {
	const op = "agreementrp.CreateTemplateVersion"

	err := postgres.RequiredTimes(map[string]time.Time{"created_at": params.CreatedAt})
	if err != nil {
		return model.AgreementTemplateVersion{}, err
	}

	const query = `
INSERT INTO agreement_template_versions (
	template_id,
	version,
	html_body,
	created_by,
	created_at
)
SELECT
	$1::uuid,
	COALESCE(MAX(version), 0) + 1,
	$2::text,
	$3::uuid,
	$4::timestamptz
FROM agreement_template_versions
WHERE template_id = $1::uuid
RETURNING` + versionColumns

	version, err := postgres.QueryOne[model.AgreementTemplateVersion](
		ctx,
		q,
		"create agreement template version",
		query,
		params.TemplateID,
		params.HTMLBody,
		params.CreatedBy,
		params.CreatedAt,
	)
	if err != nil {
		return model.AgreementTemplateVersion{}, fmt.Errorf("%s: %w", op, err)
	}

	return version, nil
}

// GetTemplateVersion returns one version of a template by number.
func GetTemplateVersion[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	templateID model.AgreementTemplateID,
	version int,
) (model.AgreementTemplateVersion, error) {
	const query = `SELECT` + versionColumns + `FROM agreement_template_versions WHERE template_id = $1 AND version = $2`

	return postgres.QueryOne[model.AgreementTemplateVersion](
		ctx,
		q,
		"get agreement template version",
		query,
		templateID,
		version,
	)
}

// LockTemplateVersion returns one version of a template and locks it.
func LockTemplateVersion[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	templateID model.AgreementTemplateID,
	version int,
) (model.AgreementTemplateVersion, error) {
	const query = `SELECT` + versionColumns + `
FROM agreement_template_versions
WHERE template_id = $1 AND version = $2
FOR UPDATE`

	return postgres.QueryOne[model.AgreementTemplateVersion](
		ctx,
		q,
		"lock agreement template version",
		query,
		templateID,
		version,
	)
}

// ListTemplateVersions returns every version of a template ordered by version.
func ListTemplateVersions[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	templateID model.AgreementTemplateID,
) ([]model.AgreementTemplateVersion, error) {
	const query = `SELECT` + versionColumns + `FROM agreement_template_versions WHERE template_id = $1 ORDER BY version`

	return postgres.QueryAll[model.AgreementTemplateVersion](
		ctx,
		q,
		"list agreement template versions",
		query,
		templateID,
	)
}

// MarkTemplateVersionPublished records the one-time publication of a draft
// version. An already published version is reported as a conflict.
func MarkTemplateVersionPublished[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.AgreementTemplateVersionID,
	publishedAt time.Time,
	publishedBy model.SubjectID,
) (model.AgreementTemplateVersion, error) {
	const op = "agreementrp.MarkTemplateVersionPublished"

	err := postgres.RequiredTimes(map[string]time.Time{"published_at": publishedAt})
	if err != nil {
		return model.AgreementTemplateVersion{}, err
	}

	const query = `
UPDATE agreement_template_versions
SET
	published_at = $2,
	published_by = $3
WHERE id = $1 AND published_at IS NULL
RETURNING` + versionColumns

	version, err := postgres.QueryOne[model.AgreementTemplateVersion](
		ctx,
		q,
		"mark agreement template version published",
		query,
		id,
		publishedAt,
		publishedBy,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return model.AgreementTemplateVersion{}, cerr.Conflict(
				fmt.Errorf("%s: %w", op, model.ErrAgreementTemplateVersionImmutable),
			)
		}

		return model.AgreementTemplateVersion{}, fmt.Errorf("%s: %w", op, err)
	}

	return version, nil
}

// Create inserts a new agreement and returns the persisted row.
func Create[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	params repo.CreateAgreementParams,
) (model.Agreement, error) {
	const op = "agreementrp.Create"

	if !params.AgreementType.IsValid() {
		return model.Agreement{}, fmt.Errorf("%s: %w", op, model.ErrInvalidAgreementType)
	}

	if !params.Status.IsValid() {
		return model.Agreement{}, fmt.Errorf("%s: %w", op, model.ErrInvalidAgreementStatus)
	}

	if params.AnnexPlanID != nil || params.AnnexPlanVersionID != nil {
		var terms model.MerchantAgreementTerms
		if params.AgreementType != model.AcceptancePointCommercialAnnexAgreementType ||
			params.AnnexPlanID == nil || params.AnnexPlanVersionID == nil ||
			params.AnnexPlanID.IsZero() || params.AnnexPlanVersionID.IsZero() ||
			json.Unmarshal(params.TermsSnapshot, &terms) != nil || len(terms.Rows) != 1 ||
			terms.Rows[0].PlanID != *params.AnnexPlanID || terms.Rows[0].PlanVersionID != *params.AnnexPlanVersionID {
			return model.Agreement{}, fmt.Errorf("%s: %w", op, model.ErrPointTermsNotCovered)
		}
	}

	err := postgres.RequiredTimes(map[string]time.Time{"created_at": params.CreatedAt})
	if err != nil {
		return model.Agreement{}, err
	}

	if (params.OnboardingOriginDraftID == nil) != (params.OnboardingOriginDraftRevision == nil) ||
		(params.OnboardingOriginDraftID != nil && (params.OnboardingOriginDraftID.IsZero() || *params.OnboardingOriginDraftRevision < 1 || params.AgreementType != model.AcceptancePointCommercialAnnexAgreementType)) {
		return model.Agreement{}, cerr.Conflict(model.ErrOnboardingDraftChanged)
	}

	// A manual Point-scoped reservation with no explicit Application may
	// capture the unique exact seal, never the latest among multiple matches.
	// This observation and agreement creation share the Merchant transaction.
	const query = `
WITH matching_origin AS (
	SELECT d.id, d.revision FROM merchant_onboarding_drafts d
	JOIN merchant_profiles p ON p.external_merchant_id = d.external_merchant_id
	JOIN merchant_acceptance_points point ON point.merchant_profile_id = p.id AND point.external_merchant_id = p.external_merchant_id
	WHERE $1 = 'acceptance_point_commercial_annex' AND $23::uuid IS NULL
		AND p.id = $5 AND point.id = $21 AND d.sealed_at IS NOT NULL
		AND d.selected_channel_id = point.external_sales_channel_id
		AND d.submission_snapshot #>> '{Channel,Kind}' = point.sales_channel_kind
		AND d.submission_snapshot #>> '{Channel,DestinationRevision}' = point.destination_revision
	LIMIT 2
), unique_origin AS (
	SELECT id, revision FROM matching_origin WHERE (SELECT count(*) FROM matching_origin) = 1
)
INSERT INTO agreements (
	agreement_type,
	template_id,
	template_version,
	party_type,
	merchant_profile_id,
	business_partner_id,
	status,
	change_kind,
	predecessor_id,
	party_snapshot,
	terms_snapshot,
	guaranteed_limit_minor,
	guaranteed_limit_currency,
	valid_from,
	valid_to,
	required_acceptance_count,
	created_by,
	created_at,
	updated_at,
	generation_command_id,
	generation_fingerprint,
	acceptance_point_id,
	master_agreement_id,
	onboarding_origin_draft_id,
	onboarding_origin_draft_revision
)
VALUES ($1, $2, $3, $4, $5, $6, $7, COALESCE(NULLIF($8, ''), 'initial'), $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $18, $19, $20, $21, $22,
	COALESCE($23::uuid, (SELECT id FROM unique_origin)), COALESCE($24::bigint, (SELECT revision FROM unique_origin)))
RETURNING` + agreementColumns

	agreement, err := postgres.QueryOne[model.Agreement](
		ctx,
		q,
		"create agreement",
		query,
		params.AgreementType,
		params.TemplateID,
		params.TemplateVersion,
		params.PartyType,
		postgres.Nullable(params.MerchantProfileID),
		postgres.Nullable(params.BusinessPartnerID),
		params.Status,
		string(params.ChangeKind),
		postgres.Nullable(params.PredecessorID),
		snapshotOrEmpty(params.PartySnapshot),
		snapshotOrEmpty(params.TermsSnapshot),
		params.GuaranteedLimitMinor,
		params.GuaranteedLimitCurrency,
		params.ValidFrom,
		params.ValidTo,
		params.RequiredAcceptanceCount,
		params.CreatedBy,
		params.CreatedAt,
		postgres.Nullable(params.GenerationCommandID),
		params.GenerationFingerprint,
		postgres.Nullable(params.AcceptancePointID),
		postgres.Nullable(params.MasterAgreementID),
		postgres.Nullable(params.OnboardingOriginDraftID),
		postgres.Nullable(params.OnboardingOriginDraftRevision),
	)
	if err != nil {
		return model.Agreement{}, fmt.Errorf("%s: %w", op, err)
	}

	return agreement, nil
}

// GetByID returns an agreement by id.
func GetByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.AgreementID,
) (model.Agreement, error) {
	const query = `SELECT` + agreementColumns + `FROM agreements WHERE id = $1`

	return postgres.QueryOne[model.Agreement](ctx, q, "get agreement by id", query, id)
}

// LockByID returns an agreement by id and locks it for update.
func LockByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.AgreementID,
) (model.Agreement, error) {
	const query = `SELECT` + agreementColumns + `FROM agreements WHERE id = $1 FOR UPDATE`

	return postgres.QueryOne[model.Agreement](ctx, q, "lock agreement by id", query, id)
}

// List returns agreements matching the filter newest first.
func List[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	filter repo.AgreementListFilter,
) ([]model.Agreement, error) {
	const query = `
SELECT` + agreementColumns + `
FROM agreements
WHERE ($1 = '' OR agreement_type = $1)
	AND ($2 = '' OR status = $2)
	AND ($3::uuid IS NULL OR merchant_profile_id = $3::uuid)
	AND ($4::uuid IS NULL OR business_partner_id = $4::uuid)
ORDER BY created_at DESC, id DESC`

	return postgres.QueryAll[model.Agreement](
		ctx,
		q,
		"list agreements",
		query,
		string(filter.AgreementType),
		string(filter.Status),
		postgres.Nullable(filter.MerchantProfileID),
		postgres.Nullable(filter.BusinessPartnerID),
	)
}

// FindEffectiveForMerchant returns the merchant's active agreement of the
// given type whose validity window contains the instant.
func FindEffectiveForMerchant[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantProfileID model.MerchantProfileID,
	agreementType model.AgreementType,
	at time.Time,
) (model.Agreement, error) {
	const query = `
SELECT` + agreementColumns + `
FROM agreements
WHERE merchant_profile_id = $1
	AND agreement_type = $2
	AND status = 'active'
	AND governing_since <= $3
	AND superseded_at IS NULL
	AND (valid_from IS NULL OR valid_from <= $3)
	AND (valid_to IS NULL OR valid_to > $3)
`

	return postgres.QueryOne[model.Agreement](
		ctx,
		q,
		"find effective agreement for merchant",
		query,
		merchantProfileID,
		agreementType,
		at,
	)
}

// ListEffectiveForBusinessPartner returns the business partner's active
// agreements of the given type whose validity window contains the instant.
func ListEffectiveForBusinessPartner[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	businessPartnerID model.BusinessPartnerID,
	agreementType model.AgreementType,
	at time.Time,
) ([]model.Agreement, error) {
	const query = `
SELECT` + agreementColumns + `
FROM agreements
WHERE business_partner_id = $1
	AND agreement_type = $2
	AND status = 'active'
	AND governing_since <= $3
	AND superseded_at IS NULL
	AND (valid_from IS NULL OR valid_from <= $3)
	AND (valid_to IS NULL OR valid_to > $3)
ORDER BY created_at DESC, id DESC`

	return postgres.QueryAll[model.Agreement](
		ctx,
		q,
		"list effective agreements for business partner",
		query,
		businessPartnerID,
		agreementType,
		at,
	)
}

// UpdateStatus changes the lifecycle status and decision link.
func UpdateStatus[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.AgreementID,
	status model.AgreementStatus,
	lastDecisionID *model.DecisionID,
	updatedAt time.Time,
) (model.Agreement, error) {
	const op = "agreementrp.UpdateStatus"

	if !status.IsValid() {
		return model.Agreement{}, fmt.Errorf("%s: %w", op, model.ErrInvalidAgreementStatus)
	}

	err := postgres.RequiredTimes(map[string]time.Time{"updated_at": updatedAt})
	if err != nil {
		return model.Agreement{}, err
	}

	const query = `
UPDATE agreements
SET
	status = $2,
	governing_since = CASE WHEN $2 = 'active' THEN COALESCE(governing_since, $4) ELSE governing_since END,
	last_decision_id = COALESCE($3::uuid, last_decision_id),
	updated_at = $4
WHERE id = $1
RETURNING` + agreementColumns

	return postgres.QueryOne[model.Agreement](
		ctx,
		q,
		"update agreement status",
		query,
		id,
		status,
		postgres.Nullable(lastDecisionID),
		updatedAt,
	)
}

// UpdateTerms changes the editable commercial terms. Terms of an agreement
// that already has an acceptance are immutable and reported as a conflict.
func UpdateTerms[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	params repo.UpdateAgreementTermsParams,
) (model.Agreement, error) {
	const op = "agreementrp.UpdateTerms"

	err := postgres.RequiredTimes(map[string]time.Time{"updated_at": params.UpdatedAt})
	if err != nil {
		return model.Agreement{}, err
	}

	const query = `
UPDATE agreements
SET
	party_snapshot = $2,
	terms_snapshot = $3,
	guaranteed_limit_minor = $4,
	guaranteed_limit_currency = $5,
	valid_from = $6,
	valid_to = $7,
	required_acceptance_count = $8,
	updated_at = $9
WHERE id = $1
	AND NOT EXISTS (SELECT 1 FROM agreement_acceptances a WHERE a.agreement_id = agreements.id)
RETURNING` + agreementColumns

	agreement, err := postgres.QueryOne[model.Agreement](
		ctx,
		q,
		"update agreement terms",
		query,
		params.ID,
		snapshotOrEmpty(params.PartySnapshot),
		snapshotOrEmpty(params.TermsSnapshot),
		params.GuaranteedLimitMinor,
		params.GuaranteedLimitCurrency,
		params.ValidFrom,
		params.ValidTo,
		params.RequiredAcceptanceCount,
		params.UpdatedAt,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return model.Agreement{}, cerr.Conflict(
				fmt.Errorf("%s: agreement terms are immutable once accepted", op),
			)
		}

		return model.Agreement{}, fmt.Errorf("%s: %w", op, err)
	}

	return agreement, nil
}

// UpdateDocument records the rendered document evidence. A document is
// immutable once any acceptance exists and is reported as a conflict.
func UpdateDocument[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	params repo.UpdateAgreementDocumentParams,
) (model.Agreement, error) {
	const op = "agreementrp.UpdateDocument"

	err := postgres.RequiredTimes(map[string]time.Time{"updated_at": params.UpdatedAt})
	if err != nil {
		return model.Agreement{}, err
	}

	const query = `
UPDATE agreements
SET
	document_storage_key = $2,
	document_sha256 = $3,
	document_content_type = $4,
	updated_at = $5
WHERE id = $1
	AND status = 'draft' AND document_storage_key = '' AND document_sha256 = ''
	AND NOT EXISTS (SELECT 1 FROM agreement_acceptances a WHERE a.agreement_id = agreements.id)
RETURNING` + agreementColumns

	agreement, err := postgres.QueryOne[model.Agreement](
		ctx,
		q,
		"update agreement document",
		query,
		params.ID,
		params.DocumentStorageKey,
		params.DocumentSHA256,
		params.DocumentContentType,
		params.UpdatedAt,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return model.Agreement{}, cerr.Conflict(
				fmt.Errorf("%s: agreement document is immutable once issued", op),
			)
		}

		return model.Agreement{}, fmt.Errorf("%s: %w", op, err)
	}

	return agreement, nil
}

// CreateAcceptance inserts one signer acceptance. A second acceptance by the
// same signer on the same agreement is reported as a conflict.
func CreateAcceptance[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	acceptance model.AgreementAcceptance,
) (model.AgreementAcceptance, error) {
	const op = "agreementrp.CreateAcceptance"

	err := postgres.RequiredTimes(map[string]time.Time{"accepted_at": acceptance.AcceptedAt})
	if err != nil {
		return model.AgreementAcceptance{}, err
	}

	var id any
	if !acceptance.ID.IsZero() {
		id = acceptance.ID
	}

	const query = `
INSERT INTO agreement_acceptances (
	id,
	agreement_id,
	signer_subject_id,
	signing_authority_id,
	document_sha256,
	template_version,
	accepted_at,
	evidence
)
VALUES (COALESCE($1::uuid, gen_random_uuid()), $2, $3, $4, $5, $6, $7, $8)
RETURNING` + acceptanceColumns

	created, err := postgres.QueryOne[model.AgreementAcceptance](
		ctx,
		q,
		"create agreement acceptance",
		query,
		id,
		acceptance.AgreementID,
		acceptance.SignerSubjectID,
		acceptance.SigningAuthorityID,
		acceptance.DocumentSHA256,
		acceptance.TemplateVersion,
		acceptance.AcceptedAt,
		snapshotOrEmpty(acceptance.Evidence),
	)
	if err != nil {
		if postgres.IsUniqueViolation(err, uniqueAcceptanceConstraint) {
			return model.AgreementAcceptance{}, cerr.Conflict(
				fmt.Errorf("%s: signer already accepted this agreement", op),
			)
		}

		return model.AgreementAcceptance{}, fmt.Errorf("%s: %w", op, err)
	}

	return created, nil
}

// ListAcceptances returns an agreement's acceptances oldest first.
func ListAcceptances[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	agreementID model.AgreementID,
) ([]model.AgreementAcceptance, error) {
	const query = `
SELECT` + acceptanceColumns + `
FROM agreement_acceptances
WHERE agreement_id = $1
ORDER BY accepted_at ASC, id ASC`

	return postgres.QueryAll[model.AgreementAcceptance](
		ctx,
		q,
		"list agreement acceptances",
		query,
		agreementID,
	)
}
