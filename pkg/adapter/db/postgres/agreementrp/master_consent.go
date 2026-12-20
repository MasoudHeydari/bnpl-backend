package agreementrp

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func (q txQueryer) AppendMerchantOnboardingConsent(ctx context.Context, consent model.MerchantOnboardingConsent) error {
	const op = "agreementrp.AppendMerchantOnboardingConsent"

	affected, err := q.Exec(ctx, `
		INSERT INTO merchant_onboarding_consents (
			command_id, agreement_id, merchant_profile_id, template_id, template_version,
			document_sha256, actor_subject_id, actor_tenant_id, actor_context_id, acknowledged_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		ON CONFLICT (agreement_id) DO NOTHING`,
		consent.CommandID, consent.Agreement.ID, consent.MerchantProfileID, consent.Agreement.TemplateID,
		consent.Agreement.TemplateVersion, consent.Agreement.DocumentSHA256, consent.Actor, consent.Tenant,
		consent.Context, consent.AcknowledgedAt,
	)
	if err != nil {
		return fmt.Errorf("%s: %w", op, postgres.MapError(err))
	}
	if affected != 1 {
		return cerr.Conflict(fmt.Errorf("%s: merchant agreement already acknowledged", op))
	}

	return nil
}
