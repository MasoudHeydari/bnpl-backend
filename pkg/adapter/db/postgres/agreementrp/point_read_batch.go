package agreementrp

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func (q txQueryer) FindGoverningPointAnnexHeads(
	ctx context.Context,
	profile model.MerchantProfileID,
	point model.MerchantAcceptancePointID,
	ids []model.FinancingPlanID,
) ([]model.Agreement, error) {
	codes := make([]string, 0, len(ids))
	for _, id := range ids {
		codes = append(codes, id.String())
	}
	const query = `SELECT` + agreementColumns + `FROM agreements
		WHERE merchant_profile_id=$1 AND acceptance_point_id=$2
		AND agreement_type='acceptance_point_commercial_annex'
		AND governing_since IS NOT NULL AND superseded_at IS NULL
		AND terms_snapshot #>> '{merchant_terms,0,plan_id}' = ANY($3::text[])
		ORDER BY id`
	return postgres.QueryAll[model.Agreement](ctx, q.Tx, "read governing Point Annex heads", query, profile, point, codes)
}

func (q txQueryer) GetByIDs(ctx context.Context, ids []model.AgreementID) ([]model.Agreement, error) {
	const query = `SELECT` + agreementColumns + `FROM agreements WHERE id=ANY($1::uuid[]) ORDER BY id`
	return postgres.QueryAll[model.Agreement](ctx, q.Tx, "read exact agreement documents", query, ids)
}

func (q txQueryer) LockByIDs(ctx context.Context, ids []model.AgreementID) ([]model.Agreement, error) {
	const query = `SELECT` + agreementColumns + `FROM agreements WHERE id=ANY($1::uuid[]) ORDER BY id FOR UPDATE`
	return postgres.QueryAll[model.Agreement](ctx, q.Tx, "lock exact agreement documents", query, ids)
}

func (q txQueryer) GetMerchantOnboardingConsentsByIDs(ctx context.Context, ids []model.AgreementID) ([]model.MerchantOnboardingConsent, error) {
	const query = `SELECT c.*, COALESCE(a.acceptance_point_id,'00000000-0000-0000-0000-000000000000'::uuid) AS point_id,
		COALESCE(a.master_agreement_id,'00000000-0000-0000-0000-000000000000'::uuid) AS master_id
		FROM merchant_onboarding_consents c JOIN agreements a ON a.id=c.agreement_id
		WHERE c.agreement_id=ANY($1::uuid[]) ORDER BY c.agreement_id`
	rows, err := postgres.QueryAll[consentRow](ctx, q.Tx, "read exact immutable agreement consents", query, ids)
	if err != nil {
		return nil, err
	}
	out := make([]model.MerchantOnboardingConsent, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.model())
	}
	return out, nil
}
