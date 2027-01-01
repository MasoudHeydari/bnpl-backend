//go:build development && integration

package merchanteligibilityuc_test

import (
	"context"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/agreementrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financingplanrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/managedpolicyrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantfinancingeligibilityrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpurchasechanneleligibilityrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantreferenceversionrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	sha256fingerprint "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/fingerprint/sha256"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financingplanuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchanteligibilityuc"
)

func TestPostgreSQLFinancingEligibilityPinsVersionAndPreservesCommercialHistory(t *testing.T) {
	dsn := os.Getenv("COLLECTIONS_RUNTIME_TEST_URL")
	require.NotEmpty(t, dsn, "requires a disposable PostgreSQL runtime fixture")
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	ip := net.ParseIP(cfg.ConnConfig.Host)
	require.True(t, cfg.ConnConfig.Host == "localhost" || ip != nil && ip.IsLoopback())
	require.Equal(t, "bnpl", cfg.ConnConfig.User)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	pool, err := postgres.NewPool(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	now := time.Date(
		2026,
		12,
		8,
		12,
		0,
		0,
		0,
		time.UTC,
	)
	clock := adapterclock.NewFixed(now, time.UTC)
	planRepo := financingplanrp.New()
	eligibilityRepo := merchantfinancingeligibilityrp.New()
	plans, err := financingplanuc.New(pool, planRepo, clock, commandreceiptrp.New())
	require.NoError(t, err)
	uc, err := merchanteligibilityuc.New(
		pool,
		merchantprofilerp.New(),
		planRepo,
		eligibilityRepo,
		merchantpurchasechanneleligibilityrp.New(),
		decisionrp.New(),
		sha256fingerprint.New(),
		clock,
		agreementrp.New(),
		commandreceiptrp.New(),
		managedpolicyrp.New(),
		merchantreferenceversionrp.New(),
	)
	require.NoError(t, err)
	merchant, profile, admin := model.ExternalMerchantID(uuid.New()), model.MerchantProfileID(uuid.New()), model.SubjectID(uuid.New())
	_, err = pool.Exec(ctx, `INSERT INTO merchant_profiles(id,external_merchant_id,display_name,status,risk_tier,max_tenure_months,jurisdiction)
VALUES ($1,$2,'Phase 3 Financing Fixture','pending_review','high',0,'IR')`, profile, merchant)
	require.NoError(t, err)

	code := "phase3_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	plan, err := plans.CreatePlan(ctx, financingplanuc.CreatePlanInput{CommandID: uuid.New(), Actor: admin, Code: code, Name: "Phase 3 version fixture",
		CreditKind: model.PayInInstallmentsCreditKind, Catalog: model.FinancingPlanCatalogRule{Visible: true, Requestable: true}})
	require.NoError(t, err)
	makeVersion := func(count int) model.FinancingPlanVersion {
		t.Helper()
		draft, err := plans.CreateVersion(ctx, financingplanuc.CreateVersionInput{CommandID: uuid.New(), Actor: admin, PlanID: plan.ID,
			InstallmentCount: count, InitialPaymentRequired: true})
		require.NoError(t, err)
		ready, err := plans.PublishVersion(ctx, financingplanuc.PublishVersionInput{CommandID: uuid.New(), Actor: admin, PlanID: plan.ID, VersionID: draft.ID})
		require.NoError(t, err)
		return ready
	}
	activate := func(version model.FinancingPlanVersionID) {
		t.Helper()
		_, err := plans.ActivatePlan(ctx, financingplanuc.ActivatePlanInput{CommandID: uuid.New(), Actor: admin, PlanID: plan.ID, VersionID: version})
		require.NoError(t, err)
	}
	v1, v2 := makeVersion(4), makeVersion(5)
	activate(v1.ID)

	// A separate first-time workspace observes the same published plan without
	// creating an enrollment or inheriting the existing merchant's identity.
	prospect := model.ExternalMerchantID(uuid.New())
	prospectCtx := withMerchantWorkspace(ctx, prospect)
	discovered, err := uc.ListCatalog(prospectCtx, merchanteligibilityuc.ListCatalogInput{Auth: merchantAuth()})
	require.NoError(t, err)
	var found bool
	for _, entry := range discovered {
		if entry.Plan.ID != plan.ID {
			continue
		}

		found = true
		require.Equal(t, v1.ID, entry.VersionID)
		require.True(t, entry.SelectableForInitialParticipation)
		require.False(t, entry.Rule.Requestable)
		require.False(t, entry.Approved)
		require.False(t, entry.Enabled)
		require.Nil(t, entry.Eligibility)
	}

	require.True(t, found)
	channels, err := uc.ListChannelCatalog(prospectCtx, merchanteligibilityuc.ListChannelsInput{Auth: merchantAuth()})
	require.NoError(t, err)
	require.Len(t, channels, 3)

	var prospectProfiles int
	err = pool.QueryRow(ctx, "SELECT count(*) FROM merchant_profiles WHERE external_merchant_id = $1", prospect).Scan(&prospectProfiles)
	require.NoError(t, err)
	require.Zero(t, prospectProfiles)

	ctx = withMerchantWorkspace(ctx, merchant)
	request := merchanteligibilityuc.RequestFinancingInput{Auth: merchantAuth(), PlanCode: code, VersionID: v1.ID, CommandID: uuid.New()}
	requested, err := uc.RequestFinancing(ctx, request)
	require.NoError(t, err)
	approve := merchanteligibilityuc.DecideFinancingInput{Auth: permission.AuthContext{SubjectID: admin}, MerchantProfileID: profile,
		FinancingPlanID: plan.ID, VersionID: v1.ID, Action: merchanteligibilityuc.ApproveAction, CommandID: uuid.New()}
	approved, err := uc.DecideFinancing(ctx, approve)
	require.NoError(t, err)
	require.True(t, approved.Eligibility.AllowsVersion(profile, plan.ID, v1.ID))
	var evidenceVersion string
	require.NoError(t, pool.QueryRow(ctx, `SELECT evidence->>'financing_plan_version_id' FROM decision_reasons WHERE decision_id=$1`,
		approved.Decision.ID).Scan(&evidenceVersion))
	require.Equal(t, v1.ID.String(), evidenceVersion)

	// A material plan revision cannot inherit the prior merchant approval.
	activate(v2.ID)
	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		q := eligibilityRepo.Conn(conn)
		_, err := q.GetByMerchantAndPlanVersion(ctx, profile, plan.ID, v2.ID)
		require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
		old, err := q.GetByMerchantAndPlanVersion(ctx, profile, plan.ID, v1.ID)
		require.NoError(t, err)
		require.Equal(t, approved.Eligibility.ID, old.ID)
		return nil
	})
	require.NoError(t, err)

	originalRequest, err := uc.RequestFinancing(ctx, request)
	require.NoError(t, err)
	require.True(t, originalRequest.Replayed)
	require.Equal(t, requested.Eligibility, originalRequest.Eligibility)
	originalApproval, err := uc.DecideFinancing(ctx, approve)
	require.NoError(t, err)
	require.True(t, originalApproval.Replayed)
	require.Equal(t, approved.Eligibility, originalApproval.Eligibility)

	request.VersionID, request.CommandID = v2.ID, uuid.New()
	current, err := uc.RequestFinancing(ctx, request)
	require.NoError(t, err)
	require.NotEqual(t, requested.Eligibility.ID, current.Eligibility.ID)
	approve.VersionID, approve.CommandID = v2.ID, uuid.New()
	next, err := uc.DecideFinancing(ctx, approve)
	require.NoError(t, err)
	require.True(t, next.Eligibility.AllowsVersion(profile, plan.ID, v2.ID))
	require.False(t, next.Eligibility.AllowsVersion(profile, plan.ID, v1.ID))

	entries, err := uc.ListCatalog(ctx, merchanteligibilityuc.ListCatalogInput{Auth: request.Auth})
	require.NoError(t, err)
	hit := false
	for _, entry := range entries {
		if entry.Plan.ID == plan.ID {
			hit = true
			require.True(t, entry.Rule.Visible)
			require.True(t, entry.Approved)
			require.False(t, entry.Enabled, "approval does not activate a pending merchant or replace its agreement and channel")
			require.Equal(t, v2.ID, entry.VersionID)
		}
	}

	require.True(t, hit)

	monthly, err := plans.CreatePlan(ctx, financingplanuc.CreatePlanInput{CommandID: uuid.New(), Actor: admin, Code: code + "_m",
		Name: "Phase 3 monthly staff fixture", CreditKind: model.PayNextMonthCreditKind,
		Catalog: model.FinancingPlanCatalogRule{Visible: true, Requestable: false}})
	require.NoError(t, err)
	monthlyDraft, err := plans.CreateVersion(ctx, financingplanuc.CreateVersionInput{CommandID: uuid.New(), Actor: admin,
		PlanID: monthly.ID, InstallmentCount: 1})
	require.NoError(t, err)
	monthlyVersion, err := plans.PublishVersion(ctx, financingplanuc.PublishVersionInput{CommandID: uuid.New(), Actor: admin,
		PlanID: monthly.ID, VersionID: monthlyDraft.ID})
	require.NoError(t, err)
	_, err = plans.ActivatePlan(ctx, financingplanuc.ActivatePlanInput{CommandID: uuid.New(), Actor: admin, PlanID: monthly.ID, VersionID: monthlyVersion.ID})
	require.NoError(t, err)
	_, err = uc.RequestFinancing(ctx, merchanteligibilityuc.RequestFinancingInput{Auth: request.Auth, PlanCode: monthly.Code,
		VersionID: monthlyVersion.ID, CommandID: uuid.New()})
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	approve.FinancingPlanID, approve.VersionID, approve.CommandID = monthly.ID, monthlyVersion.ID, uuid.New()
	staffApproved, err := uc.DecideFinancing(ctx, approve)
	require.NoError(t, err)
	require.True(t, staffApproved.Eligibility.AllowsVersion(profile, monthly.ID, monthlyVersion.ID))
	staffReplay, err := uc.DecideFinancing(ctx, approve)
	require.NoError(t, err)
	require.True(t, staffReplay.Replayed)
	require.Equal(t, staffApproved.Eligibility, staffReplay.Eligibility)
}
