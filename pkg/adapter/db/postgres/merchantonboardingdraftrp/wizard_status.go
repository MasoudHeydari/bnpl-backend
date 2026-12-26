package merchantonboardingdraftrp

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ReadWizardSnapshot loads the complete merchant-local view in one MVCC
// statement; it never creates onboarding rows or contacts a provider.
func ReadWizardSnapshot(
	ctx context.Context,
	conn repo.Conn,
	owner model.ExternalMerchantID,
	at time.Time,
) (repo.OnboardingWizardSnapshot, error) {
	return readWizardSnapshot(ctx, postgres.MustConn(conn), owner, at)
}

func readWizardSnapshot[Q postgres.Queryer](ctx context.Context, queryer Q, owner model.ExternalMerchantID, at time.Time) (repo.OnboardingWizardSnapshot, error) {
	const op = "merchantonboardingdraftrp.ReadWizardSnapshot"
	type result struct {
		Snapshot []byte `db:"snapshot"`
	}

	row, err := postgres.QueryOne[result](ctx, queryer, op, wizardSnapshotSQL, owner, at)
	if err != nil {
		return repo.OnboardingWizardSnapshot{}, err
	}

	var out repo.OnboardingWizardSnapshot
	err = json.Unmarshal(row.Snapshot, &out)
	if err != nil {
		return repo.OnboardingWizardSnapshot{}, fmt.Errorf("%s: decode status snapshot: %w", op, err)
	}

	return out, nil
}

const wizardSnapshotSQL = `
WITH owner AS (SELECT $1::uuid AS id),
draft AS (
    SELECT d.* FROM merchant_onboarding_drafts d JOIN owner o ON o.id = d.external_merchant_id
),
profile AS (
    SELECT p.id, p.status, p.commercial_status, p.external_merchant_id
    FROM merchant_profiles p JOIN owner o ON o.id = p.external_merchant_id
),
owned_documents AS (
    SELECT a.*,
        EXISTS (
            SELECT 1 FROM merchant_onboarding_consents c
            WHERE c.agreement_id = a.id AND c.merchant_profile_id = a.merchant_profile_id
              AND c.template_id = a.template_id AND c.template_version = a.template_version
              AND c.document_sha256 = a.document_sha256
        ) AS acknowledged
    FROM agreements a JOIN profile p ON p.id = a.merchant_profile_id
    WHERE a.party_type = 'merchant' AND a.agreement_type IN ('merchant_master', 'acceptance_point_commercial_annex')
),
documents AS (
    SELECT a.*, jsonb_build_object(
        'id', a.id,
        'status', a.status,
        'template_id', a.template_id,
        'template_version', a.template_version,
        'document_sha256', CASE WHEN a.document_storage_key <> '' THEN a.document_sha256 ELSE '' END,
        'acknowledged', a.acknowledged,
        'master_id', a.master_agreement_id,
        'plan_version_id', a.terms_snapshot #>> '{merchant_terms,0,plan_version_id}',
        'approval_revision', CASE WHEN a.terms_snapshot->>'point_approval_revision' ~ '^[1-9][0-9]{0,17}$'
            THEN (a.terms_snapshot->>'point_approval_revision')::bigint ELSE 0 END,
        'governing_since', a.governing_since,
        'superseded_at', a.superseded_at,
        'valid_from', a.valid_from,
        'valid_to', a.valid_to
    ) AS public_fields
    FROM owned_documents a
),
selected_master AS (
    SELECT a.public_fields FROM documents a JOIN draft d
      ON d.sealed_at IS NOT NULL AND a.terms_snapshot->>'onboarding_draft_id' = d.id::text
      AND a.terms_snapshot->>'onboarding_draft_revision' = d.revision::text
    WHERE a.agreement_type = 'merchant_master'
    ORDER BY CASE
      WHEN a.status = 'active' AND a.governing_since <= $2::timestamptz AND a.superseded_at IS NULL
        AND (a.valid_from IS NULL OR a.valid_from <= $2::timestamptz)
        AND (a.valid_to IS NULL OR a.valid_to > $2::timestamptz)
        AND a.acknowledged AND a.document_sha256 <> '' AND a.document_storage_key <> '' THEN 0
      WHEN a.status = 'pending_acceptance' AND a.document_sha256 <> '' AND a.document_storage_key <> '' THEN 1
      WHEN a.status = 'draft' THEN 2
      ELSE 3
    END, a.created_at DESC, a.id DESC LIMIT 1
),
owned_points AS (
    SELECT p.id, p.merchant_profile_id, jsonb_build_object(
        'id', p.id,
        'sales_channel_id', p.external_sales_channel_id,
        'status', COALESCE(l.to_status, p.status),
        'lifecycle_revision', COALESCE(l.revision, 0),
        'selected', COALESCE(d.sealed_at IS NOT NULL AND d.selected_channel_id = p.external_sales_channel_id
          AND d.submission_snapshot #>> '{Channel,DestinationRevision}' = p.destination_revision, false),
        'eligibility', COALESCE(g.entries, '[]'::jsonb),
        'annexes', COALESCE(a.entries, '[]'::jsonb)
    ) AS public_fields
    FROM merchant_acceptance_points p
    JOIN profile f ON f.id = p.merchant_profile_id AND f.external_merchant_id = p.external_merchant_id
    LEFT JOIN draft d ON d.external_merchant_id = p.external_merchant_id
    LEFT JOIN LATERAL (
        SELECT to_status, revision FROM merchant_acceptance_point_lifecycle
        WHERE acceptance_point_id = p.id AND merchant_profile_id = p.merchant_profile_id
        ORDER BY revision DESC LIMIT 1
    ) l ON true
    LEFT JOIN LATERAL (
        SELECT jsonb_agg(jsonb_build_object(
          'plan_id', latest.financing_plan_id, 'plan_version_id', latest.financing_plan_version_id,
          'plan_code', fplan.code, 'status', latest.status, 'revision', latest.revision,
          'current', fplan.status = 'active' AND v.version = fplan.current_version AND v.published_at IS NOT NULL
        ) ORDER BY fplan.code, latest.financing_plan_version_id) AS entries
        FROM (
          SELECT DISTINCT ON (financing_plan_version_id)
            financing_plan_id, financing_plan_version_id, status, revision
          FROM merchant_point_eligibility_history
          WHERE acceptance_point_id = p.id AND merchant_profile_id = p.merchant_profile_id AND channel = 'payment_link'
          ORDER BY financing_plan_version_id, revision DESC
        ) latest
        JOIN financing_plans fplan ON fplan.id = latest.financing_plan_id
        JOIN financing_plan_versions v ON v.id = latest.financing_plan_version_id AND v.plan_id = fplan.id
    ) g ON true
    LEFT JOIN LATERAL (
        SELECT jsonb_agg(public_fields ORDER BY created_at DESC, id DESC) AS entries FROM documents
        WHERE acceptance_point_id = p.id AND merchant_profile_id = p.merchant_profile_id
          AND agreement_type = 'acceptance_point_commercial_annex'
    ) a ON true
)
SELECT jsonb_build_object(
    'draft', (SELECT jsonb_build_object('id', id, 'revision', revision, 'sales_channel_id', COALESCE(selected_channel_id, ''),
                    'sealed', sealed_at IS NOT NULL) FROM draft),
    'profile', (SELECT jsonb_build_object('id', id, 'status', status, 'commercial_status', commercial_status) FROM profile),
    'master', (SELECT public_fields FROM selected_master),
    'points', COALESCE((SELECT jsonb_agg(public_fields ORDER BY id) FROM owned_points), '[]'::jsonb)
) AS snapshot
`
