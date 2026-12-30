package agreementrp

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func (q txQueryer) AppendMerchantOnboardingConsent(ctx context.Context, consent model.MerchantOnboardingConsent) error {
	const op = "agreementrp.AppendMerchantOnboardingConsent"

	affected, err := q.Exec(
		ctx,
		`
		WITH accepted AS (
            INSERT INTO merchant_onboarding_consents (
                command_id, agreement_id, merchant_profile_id, template_id, template_version,
                document_sha256, actor_subject_id, actor_tenant_id, actor_context_id, acknowledged_at
            ) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
            ON CONFLICT (agreement_id) DO NOTHING
            RETURNING command_id, agreement_id, merchant_profile_id, acknowledged_at
        ), scoped AS (
            SELECT c.command_id, d.id AS draft_id, c.acknowledged_at
            FROM accepted c
            JOIN agreements a ON a.id = c.agreement_id AND a.merchant_profile_id = c.merchant_profile_id
            JOIN merchant_profiles p ON p.id = c.merchant_profile_id
            LEFT JOIN merchant_acceptance_points point ON point.id = a.acceptance_point_id
                AND point.merchant_profile_id = p.id AND point.external_merchant_id = p.external_merchant_id
            JOIN LATERAL (
                SELECT s.id FROM merchant_onboarding_drafts s
                WHERE s.external_merchant_id = p.external_merchant_id AND s.sealed_at IS NOT NULL
                  AND (
                    (a.agreement_type = 'merchant_master' AND s.id::text = a.terms_snapshot->>'onboarding_draft_id'
                        AND s.revision::text = a.terms_snapshot->>'onboarding_draft_revision')
                    OR
                    (a.agreement_type = 'acceptance_point_commercial_annex' AND s.selected_channel_id = point.external_sales_channel_id
                        AND s.submission_snapshot #>> '{Channel,DestinationRevision}' = point.destination_revision)
                  )
                ORDER BY s.sealed_at DESC, s.id DESC LIMIT 1
            ) d ON true
        )
        INSERT INTO merchant_onboarding_continuations (consent_command_id, draft_id, next_attempt_at)
        SELECT command_id, draft_id, acknowledged_at FROM scoped`,
		consent.CommandID,
		consent.Agreement.ID,
		consent.MerchantProfileID,
		consent.Agreement.TemplateID,
		consent.Agreement.TemplateVersion,
		consent.Agreement.DocumentSHA256,
		consent.Actor,
		consent.Tenant,
		consent.Context,
		consent.AcknowledgedAt,
	)
	if err != nil {
		return fmt.Errorf("%s: %w", op, postgres.MapError(err))
	}
	if affected != 1 {
		return cerr.Conflict(fmt.Errorf("%s: merchant agreement already acknowledged or application binding unavailable", op))
	}

	return nil
}

func (q txQueryer) GetMerchantOnboardingConsent(ctx context.Context, id model.AgreementID) (model.MerchantOnboardingConsent, error) {
	const op = "agreementrp.GetMerchantOnboardingConsent"
	const query = `SELECT c.*, COALESCE(a.acceptance_point_id,'00000000-0000-0000-0000-000000000000'::uuid) AS point_id,
		COALESCE(a.master_agreement_id,'00000000-0000-0000-0000-000000000000'::uuid) AS master_id
		FROM merchant_onboarding_consents c JOIN agreements a ON a.id=c.agreement_id WHERE c.agreement_id=$1`
	r, err := postgres.QueryOne[consentRow](ctx, q.Tx, op, query, id)
	if err != nil {
		return model.MerchantOnboardingConsent{}, err
	}

	return r.model(), nil
}

type consentRow struct {
	Command   uuid.UUID                       `db:"command_id"`
	Agreement model.AgreementID               `db:"agreement_id"`
	Merchant  model.MerchantProfileID         `db:"merchant_profile_id"`
	Point     model.MerchantAcceptancePointID `db:"point_id"`
	Master    model.AgreementID               `db:"master_id"`
	Template  model.AgreementTemplateID       `db:"template_id"`
	Version   int                             `db:"template_version"`
	Digest    string                          `db:"document_sha256"`
	Actor     model.SubjectID                 `db:"actor_subject_id"`
	Tenant    model.TenantID                  `db:"actor_tenant_id"`
	Context   model.ContextID                 `db:"actor_context_id"`
	At        time.Time                       `db:"acknowledged_at"`
}

func (r consentRow) model() model.MerchantOnboardingConsent {
	return model.MerchantOnboardingConsent{
		CommandID: r.Command, MerchantProfileID: r.Merchant, AcceptancePointID: r.Point, MasterAgreementID: r.Master,
		Agreement: model.PointOfferAgreementFreeze{ID: r.Agreement, TemplateID: r.Template, TemplateVersion: r.Version, DocumentSHA256: r.Digest},
		Actor:     r.Actor, Tenant: r.Tenant, Context: r.Context, AcknowledgedAt: r.At.UTC(),
	}
}
