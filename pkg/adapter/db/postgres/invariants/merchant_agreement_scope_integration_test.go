//go:build development && integration

package invariants

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/agreementrp"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/stretchr/testify/require"
)

func TestMerchantOnboardingAgreementDraftIsolation(t *testing.T) {
	f := newSecurityFixture(t)
	f.init(t)
	require.NoError(t, VerifyRuntime(f.ctx, f.runtime))

	owner := insertAcceptancePointProfile(t, f)
	otherOwner := insertAcceptancePointProfile(t, f)
	pointA := insertAgreementScopePoint(t, f, owner)
	pointB := insertAgreementScopePoint(t, f, owner)
	otherPoint := insertAgreementScopePoint(t, f, otherOwner)
	masterTemplate := insertOnboardingAgreementTemplate(t, f, model.MerchantMasterAgreementType)
	annexTemplate := insertOnboardingAgreementTemplate(t, f, model.AcceptancePointCommercialAnnexAgreementType)

	create := func(params repo.CreateAgreementParams) (agreement model.Agreement, err error) {
		err = f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				agreementsQ := agreementrp.New().Tx(tx)
				agreement, err = agreementsQ.Create(ctx, params)
				return err
			})
		})
		return agreement, err
	}

	params := repo.CreateAgreementParams{
		AgreementType:           model.MerchantMasterAgreementType,
		TemplateID:              masterTemplate,
		TemplateVersion:         1,
		PartyType:               model.MerchantAgreementPartyType,
		MerchantProfileID:       &owner.ID,
		Status:                  model.DraftAgreementStatus,
		GuaranteedLimitCurrency: model.IRRCurrency,
		RequiredAcceptanceCount: 1,
		CreatedBy:               model.SubjectID(uuid.New()),
		CreatedAt:               time.Now().UTC(),
	}
	master, err := create(params)
	require.NoError(t, err)

	params.MerchantProfileID = &otherOwner.ID
	otherMaster, err := create(params)
	require.NoError(t, err)

	params.MerchantProfileID = &owner.ID
	params.AgreementType = model.AcceptancePointCommercialAnnexAgreementType
	params.TemplateID = annexTemplate
	params.AcceptancePointID = &pointA
	params.MasterAgreementID = &master.ID
	annexA, err := create(params)
	require.NoError(t, err)
	require.Equal(t, &pointA, annexA.AcceptancePointID)
	require.Equal(t, &master.ID, annexA.MasterAgreementID)

	planA, versionA := model.FinancingPlanID{1}, model.FinancingPlanVersionID{1}
	planB, versionB := model.FinancingPlanID{2}, model.FinancingPlanVersionID{2}
	params.AnnexPlanID, params.AnnexPlanVersionID = &planA, &versionA
	params.TermsSnapshot = []byte(fmt.Sprintf(`{"merchant_terms":[{"plan_id":"%s","plan_version_id":"%s"}]}`, planA, versionA))
	samePointA, err := create(params)
	require.NoError(t, err)
	require.Equal(t, &planA, samePointA.AnnexPlanID)
	require.Equal(t, &versionA, samePointA.AnnexPlanVersionID)
	params.AnnexPlanID, params.AnnexPlanVersionID = &planB, &versionB
	_, err = create(params)
	require.ErrorIs(t, err, model.ErrPointTermsNotCovered, "declared plan must equal frozen terms")
	params.TermsSnapshot = []byte(fmt.Sprintf(`{"merchant_terms":[{"plan_id":"%s","plan_version_id":"%s"}]}`, planB, versionB))
	samePointB, err := create(params)
	require.NoError(t, err)
	require.Equal(t, &pointA, samePointB.AcceptancePointID)
	require.Equal(t, &planB, samePointB.AnnexPlanID)
	require.Equal(t, &versionB, samePointB.AnnexPlanVersionID)
	require.NotEqual(t, samePointA.ID, samePointB.ID)

	var indexDefinition string
	err = f.admin.QueryRow(f.ctx, "SELECT pg_get_indexdef('bnpl.uq_agreements_governing_point_annex'::regclass)").Scan(&indexDefinition)
	require.NoError(t, err)
	require.Contains(t, indexDefinition, "{merchant_terms,0,plan_id}")

	params.AnnexPlanID, params.AnnexPlanVersionID = nil, nil
	params.TermsSnapshot = nil
	params.AcceptancePointID = &pointB
	annexB, err := create(params)
	require.NoError(t, err)
	require.Equal(t, &pointB, annexB.AcceptancePointID)
	require.NotEqual(t, annexA.ID, annexB.ID)

	params.AcceptancePointID = &otherPoint
	_, err = create(params)
	requireConstraint(t, err, "23503", "fk_agreements_acceptance_point_owner")

	params.AcceptancePointID = &pointB
	params.MasterAgreementID = &otherMaster.ID
	_, err = create(params)
	requireConstraint(t, err, "23503", "fk_agreements_merchant_master_scope")

	params.MasterAgreementID = &annexA.ID
	_, err = create(params)
	requireConstraint(t, err, "23503", "fk_agreements_merchant_master_scope")

	_, err = f.runtime.Pool.Exec(f.ctx, "UPDATE agreements SET acceptance_point_id = $1 WHERE id = $2", pointB, annexA.ID)
	requireConstraint(t, err, "42501", "")

	_, err = f.runtime.Pool.Exec(
		f.ctx,
		`UPDATE agreements SET status = 'pending_acceptance', document_storage_key = 'test-only',
		document_sha256 = repeat('0', 64), document_content_type='application/pdf' WHERE id = $1`,
		annexA.ID,
	)
	requireConstraint(t, err, "23514", "point_annex_issuance_evidence")
}

func insertAgreementScopePoint(t *testing.T, f *securityFixture, owner model.MerchantProfile) model.MerchantAcceptancePointID {
	t.Helper()

	id := model.MerchantAcceptancePointID(uuid.New())
	_, err := f.admin.Exec(
		f.ctx,
		`INSERT INTO bnpl.merchant_acceptance_points (
			id, merchant_profile_id, external_merchant_id, external_sales_channel_id,
			sales_channel_kind, sales_channel_status, reference_version, destination_revision, observed_at
		) VALUES ($1,$2,$3,$4,'social_media','active','source','destination',now())`,
		id,
		owner.ID,
		owner.ExternalMerchantID,
		uuid.NewString(),
	)
	require.NoError(t, err)

	return id
}

func insertOnboardingAgreementTemplate(t *testing.T, f *securityFixture, kind model.AgreementType) model.AgreementTemplateID {
	t.Helper()

	id := model.AgreementTemplateID(uuid.New())
	actor := uuid.New()
	_, err := f.admin.Exec(
		f.ctx,
		`INSERT INTO bnpl.agreement_templates (id,code,agreement_type,name,status,current_version,created_by)
		  VALUES ($1,$2,$3,'test','active',1,$4)`,
		id,
		uuid.NewString(),
		kind,
		actor,
	)
	require.NoError(t, err)

	_, err = f.admin.Exec(
		f.ctx,
		`INSERT INTO bnpl.agreement_template_versions (template_id,version,html_body,published_at,published_by,created_by)
		  VALUES ($1,1,'test',now(),$2,$2)`,
		id,
		actor,
	)
	require.NoError(t, err)

	return id
}
