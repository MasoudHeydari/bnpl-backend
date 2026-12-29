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
	draftID model.MerchantOnboardingDraftID,
) (repo.OnboardingWizardSnapshot, error) {
	return readWizardSnapshot(ctx, postgres.MustConn(conn), owner, at, draftID)
}

// ReadWizardSnapshotTx reads the same projection inside the caller's short
// Merchant-fenced review transaction, without provider I/O.
func ReadWizardSnapshotTx(ctx context.Context, tx repo.Tx, owner model.ExternalMerchantID, at time.Time, draftID model.MerchantOnboardingDraftID) (repo.OnboardingWizardSnapshot, error) {
	return readWizardSnapshot(ctx, postgres.MustTx(tx), owner, at, draftID)
}

func readWizardSnapshot[Q postgres.Queryer](ctx context.Context, queryer Q, owner model.ExternalMerchantID, at time.Time, draftID model.MerchantOnboardingDraftID) (repo.OnboardingWizardSnapshot, error) {
	const op = "merchantonboardingdraftrp.ReadWizardSnapshot"
	type result struct {
		Snapshot []byte `db:"snapshot"`
	}

	var selected *model.MerchantOnboardingDraftID
	if !draftID.IsZero() {
		selected = &draftID
	}

	row, err := postgres.QueryOne[result](
		ctx,
		queryer,
		op,
		wizardSnapshotSQL,
		owner,
		at,
		selected,
	)
	if err != nil {
		return repo.OnboardingWizardSnapshot{}, err
	}

	var out repo.OnboardingWizardSnapshot
	err = json.Unmarshal(row.Snapshot, &out)
	if err != nil {
		return repo.OnboardingWizardSnapshot{}, fmt.Errorf("%s: decode status snapshot: %w", op, err)
	}

	if out.Review != nil {
		out.Review.OccurredAt = out.Review.OccurredAt.UTC()
	}
	return out, nil
}

const wizardSnapshotSQL = `WITH input AS (SELECT $1::uuid AS merchant_id, $2::timestamptz AS at, $3::uuid AS draft_id)` + wizardSnapshotCTEs

// The same snapshot projection backs both the exact read and the bounded
// operator queue. Each queue candidate supplies its own immutable application ID.
const wizardSnapshotCTEs = `
, owner AS (SELECT merchant_id AS id FROM input),
draft AS (
    SELECT d.* FROM merchant_onboarding_drafts d JOIN owner o ON o.id = d.external_merchant_id
    WHERE ((SELECT draft_id FROM input) IS NULL OR d.id = (SELECT draft_id FROM input))
    ORDER BY (d.sealed_at IS NULL) DESC, d.updated_at DESC, d.id DESC LIMIT 1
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
    SELECT a.public_fields FROM documents a LEFT JOIN draft d ON true
    WHERE a.agreement_type = 'merchant_master'
      AND (
        (d.sealed_at IS NOT NULL AND a.terms_snapshot->>'onboarding_draft_id' = d.id::text
          AND a.terms_snapshot->>'onboarding_draft_revision' = d.revision::text)
        OR (a.status = 'active' AND a.governing_since <= (SELECT at FROM input) AND a.superseded_at IS NULL
          AND (a.valid_from IS NULL OR a.valid_from <= (SELECT at FROM input))
          AND (a.valid_to IS NULL OR a.valid_to > (SELECT at FROM input))
          AND a.acknowledged AND a.document_sha256 <> '' AND a.document_storage_key <> '')
        OR (a.generation_command_id IS NOT NULL AND a.change_kind = 'initial'
          AND a.status = 'pending_acceptance' AND a.superseded_at IS NULL
          AND (a.valid_to IS NULL OR a.valid_to > (SELECT at FROM input))
          AND a.document_sha256 <> '' AND a.document_storage_key <> '')
      )
    ORDER BY CASE
      WHEN a.status = 'active' AND a.governing_since <= (SELECT at FROM input) AND a.superseded_at IS NULL
        AND (a.valid_from IS NULL OR a.valid_from <= (SELECT at FROM input))
        AND (a.valid_to IS NULL OR a.valid_to > (SELECT at FROM input))
        AND a.acknowledged AND a.document_sha256 <> '' AND a.document_storage_key <> '' THEN 0
      WHEN a.status = 'pending_acceptance' AND a.document_sha256 <> '' AND a.document_storage_key <> '' THEN 1
      WHEN a.status = 'draft' THEN 2
      ELSE 3
    END, a.created_at DESC, a.id DESC LIMIT 1
),
point_facts AS (
    SELECT p.*, COALESCE(l.to_status, p.status) AS current_status,
        COALESCE(l.revision, 0) AS lifecycle_revision,
        l.activation_evidence->'settlement_destination' AS settlement_destination,
        EXISTS (
            SELECT 1 FROM merchant_acceptance_point_lifecycle h
            WHERE h.acceptance_point_id = p.id AND h.merchant_profile_id = p.merchant_profile_id
              AND h.to_status = 'active'
        ) AS ever_activated
    FROM merchant_acceptance_points p
    JOIN profile f ON f.id = p.merchant_profile_id AND f.external_merchant_id = p.external_merchant_id
    LEFT JOIN LATERAL (
        SELECT to_status, revision, activation_evidence FROM merchant_acceptance_point_lifecycle
        WHERE acceptance_point_id = p.id AND merchant_profile_id = p.merchant_profile_id
        ORDER BY revision DESC LIMIT 1
    ) l ON true
),
point_link_facts AS (
    SELECT p.id AS point_id, l.root_link_id, l.point_activation_revision, l.point_plan_version_id,
        p.current_status = 'active' AND l.point_activation_revision = p.lifecycle_revision
          AND l.valid_from <= (SELECT at FROM input)
          AND (l.status = 'active' OR (l.status = 'retiring' AND l.valid_until > (SELECT at FROM input)))
          AND EXISTS (
            SELECT 1 FROM merchant_acceptance_point_lifecycle event
            CROSS JOIN LATERAL jsonb_array_elements(event.activation_evidence->'plans') AS proof
            JOIN financing_plan_versions v ON v.id=l.point_plan_version_id AND v.plan_id=l.point_plan_id
            JOIN financing_plans fp ON fp.id=v.plan_id AND fp.status='active' AND fp.current_version=v.version
            JOIN LATERAL (
                SELECT h.revision, h.status FROM merchant_point_eligibility_history h
                WHERE h.acceptance_point_id=p.id AND h.merchant_profile_id=p.merchant_profile_id
                    AND h.financing_plan_id=fp.id AND h.financing_plan_version_id=v.id AND h.channel='payment_link'
                ORDER BY h.revision DESC LIMIT 1
            ) current_grant ON current_grant.status='approved' AND current_grant.revision::text=proof->>'approval_revision'
            JOIN agreements annex ON annex.id::text=proof #>> '{annex,ID}'
                AND annex.acceptance_point_id=p.id AND annex.merchant_profile_id=p.merchant_profile_id
                AND annex.status='active' AND annex.superseded_at IS NULL
                AND annex.governing_since <= (SELECT at FROM input)
                AND (annex.valid_from IS NULL OR annex.valid_from <= (SELECT at FROM input))
                AND (annex.valid_to IS NULL OR annex.valid_to > (SELECT at FROM input))
            WHERE event.acceptance_point_id=p.id AND event.revision=l.point_activation_revision
                AND proof->>'plan_id'=l.point_plan_id::text AND proof->>'plan_version_id'=l.point_plan_version_id::text
                AND NOT bnpl.point_plan_blocked(p.id, l.point_plan_id)
                AND v.published_at <= (SELECT at FROM input)
          ) AS usable
    FROM point_facts p
    JOIN merchant_payment_links l ON l.external_merchant_id = p.external_merchant_id
      AND l.merchant_profile_id = p.merchant_profile_id AND l.merchant_acceptance_point_id = p.id
),
point_links AS (
    SELECT point_id,
        count(DISTINCT root_link_id) FILTER (WHERE point_activation_revision IS NULL) AS prepared_count,
        count(DISTINCT root_link_id) FILTER (WHERE point_activation_revision IS NOT NULL) AS published_count,
        count(DISTINCT root_link_id) FILTER (WHERE usable) AS usable_published_count,
        jsonb_agg(DISTINCT point_plan_version_id ORDER BY point_plan_version_id)
            FILTER (WHERE usable) AS usable_published_plan_versions
    FROM point_link_facts
    GROUP BY point_id
),
owned_points AS (
    SELECT p.id, p.merchant_profile_id, jsonb_build_object(
        'id', p.id,
        'sales_channel_id', p.external_sales_channel_id,
        'status', p.current_status,
        'lifecycle_revision', p.lifecycle_revision,
        'ever_activated', p.ever_activated,
        'settlement_destination', p.settlement_destination,
        'payment_links', jsonb_build_object(
            'prepared_count', COALESCE(links.prepared_count, 0),
            'published_count', COALESCE(links.published_count, 0),
            'usable_published_count', COALESCE(links.usable_published_count, 0),
            'usable_published_plan_versions', COALESCE(links.usable_published_plan_versions, '[]'::jsonb)
        ),
        'selected', COALESCE(d.sealed_at IS NOT NULL AND d.selected_channel_id = p.external_sales_channel_id
          AND d.submission_snapshot #>> '{Channel,DestinationRevision}' = p.destination_revision, false),
        'eligibility', COALESCE(g.entries, '[]'::jsonb),
        'annexes', COALESCE(a.entries, '[]'::jsonb)
    ) AS public_fields
    FROM point_facts p
    LEFT JOIN draft d ON d.external_merchant_id = p.external_merchant_id
    LEFT JOIN point_links links ON links.point_id = p.id
    LEFT JOIN LATERAL (
        SELECT jsonb_agg(jsonb_build_object(
          'plan_id', latest.financing_plan_id, 'plan_version_id', latest.financing_plan_version_id,
          'plan_code', fplan.code, 'status', latest.status, 'source', latest.source, 'revision', latest.revision,
          'control_revision', COALESCE(control.revision,0), 'merchant_paused', COALESCE(control.merchant_paused,false), 'admin_suspended', COALESCE(control.admin_suspended,false),
          'current', fplan.status = 'active' AND v.version = fplan.current_version AND v.published_at IS NOT NULL
        ) ORDER BY fplan.code, latest.financing_plan_version_id) AS entries
        FROM (
          SELECT DISTINCT ON (financing_plan_version_id)
            financing_plan_id, financing_plan_version_id, status, source, revision
          FROM merchant_point_eligibility_history
          WHERE acceptance_point_id = p.id AND merchant_profile_id = p.merchant_profile_id AND channel = 'payment_link'
          ORDER BY financing_plan_version_id, revision DESC
        ) latest
        JOIN financing_plans fplan ON fplan.id = latest.financing_plan_id
        JOIN financing_plan_versions v ON v.id = latest.financing_plan_version_id AND v.plan_id = fplan.id
        LEFT JOIN LATERAL (
            SELECT max(revision) AS revision, bool_or(blocked) FILTER (WHERE axis='merchant') AS merchant_paused,
              bool_or(blocked) FILTER (WHERE axis='administrator') AS admin_suspended
            FROM (SELECT DISTINCT ON (axis) axis, blocked, revision FROM merchant_point_plan_controls c
                WHERE c.acceptance_point_id=p.id AND c.financing_plan_id=fplan.id ORDER BY axis, revision DESC) current_control
        ) control ON true
    ) g ON true
    LEFT JOIN LATERAL (
        SELECT jsonb_agg(public_fields ORDER BY created_at DESC, id DESC) AS entries FROM documents
        WHERE acceptance_point_id = p.id AND merchant_profile_id = p.merchant_profile_id
          AND agreement_type = 'acceptance_point_commercial_annex'
    ) a ON true
)
SELECT jsonb_build_object(
    'review', (SELECT jsonb_build_object('draft_id', r.draft_id, 'merchant_id', r.external_merchant_id, 'revision', r.revision, 'stage', r.stage, 'status', r.status, 'reason_code', r.reason_code, 'reason', r.reason, 'actor_type', r.actor_type, 'actor_subject_id', r.actor_subject_id, 'actor_tenant_id', r.actor_tenant_id, 'actor_context_id', r.actor_context_id, 'command_id', r.command_id, 'occurred_at', r.occurred_at) FROM merchant_onboarding_reviews r JOIN draft d ON d.id=r.draft_id AND d.external_merchant_id=r.external_merchant_id ORDER BY r.revision DESC LIMIT 1),
    'draft', (SELECT jsonb_build_object('id', id, 'revision', revision, 'sales_channel_id', COALESCE(selected_channel_id, ''),
                    'sealed', sealed_at IS NOT NULL) FROM draft),
    'profile', (SELECT jsonb_build_object('id', id, 'status', status, 'commercial_status', commercial_status) FROM profile),
    'master', (SELECT public_fields FROM selected_master),
    'points', COALESCE((SELECT jsonb_agg(public_fields ORDER BY id) FROM owned_points), '[]'::jsonb)
) AS snapshot
`
