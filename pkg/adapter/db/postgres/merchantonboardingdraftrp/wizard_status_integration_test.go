//go:build development && integration

package merchantonboardingdraftrp

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpaymentlinkrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/test/support/pointfixture"
)

func TestWizardSnapshotAsRuntimeRole(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	dsn := os.Getenv("COLLECTIONS_RUNTIME_TEST_URL")
	require.NotEmpty(t, dsn, "use the isolated integration database")
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	cfg.ConnConfig.RuntimeParams["search_path"] = "bnpl,pg_catalog"
	pool, err := postgres.NewPool(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })

	owner := model.ExternalMerchantID(uuid.New())
	foreign := model.ExternalMerchantID(uuid.New())
	now := time.Now().UTC().Truncate(time.Microsecond)
	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		out, err := ReadWizardSnapshot(ctx, conn, owner, now, model.MerchantOnboardingDraftID{})
		require.NoError(t, err)
		require.Nil(t, out.Draft)
		require.Nil(t, out.Profile)
		require.Nil(t, out.Master)
		require.Empty(t, out.Points)
		return nil
	})
	require.NoError(t, err)

	rollback := errors.New("rollback wizard fixtures")
	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			db := postgres.MustTx(tx)
			ownPoint := seedWizardPoint(t, ctx, tx, owner, now)
			foreignPoint := seedWizardPoint(t, ctx, tx, foreign, now)
			otherPoint := ownPoint
			otherPoint.ID = model.MerchantAcceptancePointID(uuid.New())
			otherPoint.SalesChannel.ID = "other-channel"
			pointsQ := merchantacceptancepointrp.New().Tx(tx)
			_, err := pointsQ.Insert(ctx, otherPoint)
			require.NoError(t, err)

			baseLinksQ := merchantpaymentlinkrp.New().Tx(tx)
			linksQ := baseLinksQ.(repo.MerchantPointPaymentLinkTxQueryer)
			for _, fixture := range []struct {
				point model.MerchantAcceptancePoint
				count int
			}{
				{point: ownPoint, count: 1},
				{point: otherPoint, count: 2},
				{point: foreignPoint, count: 3},
			} {
				scope := model.MerchantPointPaymentLinkScope{
					MerchantProfileID: fixture.point.MerchantProfileID, ExternalMerchantID: fixture.point.SalesChannel.ExternalMerchantID,
					AcceptancePointID: fixture.point.ID,
				}
				for range fixture.count {
					_, err := linksQ.CreatePointRoot(
						ctx,
						scope,
						model.MerchantPaymentLinkID(uuid.New()),
						uuid.NewString(),
						now,
					)
					require.NoError(t, err)
				}
			}

			own, err := readWizardSnapshot(ctx, db, owner, now, model.MerchantOnboardingDraftID{})
			require.NoError(t, err)
			require.NotNil(t, own.Draft)
			require.True(t, own.Draft.Sealed)
			require.EqualValues(t, 2, own.Draft.Revision)
			require.Equal(t, ownPoint.MerchantProfileID, own.Profile.ID)
			require.Equal(t, model.PendingReviewMerchantStatus, own.Profile.Status)
			require.Len(t, own.Points, 2)
			for _, point := range own.Points {
				require.Empty(t, point.Annexes)
				require.False(t, point.EverActivated)
				require.Nil(t, point.Destination)
				require.Zero(t, point.PaymentLinks.PublishedCount)
				require.Zero(t, point.PaymentLinks.UsablePublishedCount)
				if point.ID == ownPoint.ID {
					require.True(t, point.Selected)
					require.EqualValues(t, 1, point.PaymentLinks.PreparedCount)
				} else {
					require.Equal(t, otherPoint.ID, point.ID)
					require.False(t, point.Selected)
					require.EqualValues(t, 2, point.PaymentLinks.PreparedCount)
				}
			}

			other, err := readWizardSnapshot(ctx, db, foreign, now, model.MerchantOnboardingDraftID{})
			require.NoError(t, err)
			require.Len(t, other.Points, 1)
			require.Equal(t, foreignPoint.ID, other.Points[0].ID)
			require.EqualValues(t, 3, other.Points[0].PaymentLinks.PreparedCount)
			require.Zero(t, other.Points[0].PaymentLinks.PublishedCount)
			require.NotEqual(t, own.Draft.ID, other.Draft.ID)
			scoped, err := listWizardCandidates(ctx, db, repo.OnboardingWizardListFilter{MerchantID: &owner}, pagination.KeysetRequest{Limit: 10}, now)
			require.NoError(t, err)
			require.Len(t, scoped, 1)
			require.Equal(t, own.Draft.ID, scoped[0].DraftID)
			require.Equal(t, own, scoped[0].Snapshot)
			page, err := listWizardCandidates(ctx, db, repo.OnboardingWizardListFilter{}, pagination.KeysetRequest{Limit: 1}, now)
			require.NoError(t, err)
			require.Len(t, page, 2)
			require.NotEqual(t, page[0].DraftID, page[1].DraftID)
			next, err := listWizardCandidates(ctx, db, repo.OnboardingWizardListFilter{}, pagination.KeysetRequest{Limit: 1, AfterID: page[0].DraftID.String(), AfterCreatedAt: page[0].CreatedAt.UTC().Format(time.RFC3339Nano)}, now)
			require.NoError(t, err)
			require.NotEmpty(t, next)
			require.Equal(t, page[1].DraftID, next[0].DraftID)
			unsealed := false
			empty, err := listWizardCandidates(ctx, db, repo.OnboardingWizardListFilter{MerchantID: &owner, Sealed: &unsealed}, pagination.KeysetRequest{Limit: 10}, now)
			require.NoError(t, err)
			require.Empty(t, empty)
			// Durable exception evidence is owned by the exact application.
			event := model.OnboardingApplicationReview{DraftID: own.Draft.ID, MerchantID: owner, Revision: 1, Stage: "master_issuance_pending", Status: model.RetryableOnboardingReviewStatus, ReasonCode: "EXTERNAL_SERVICE_UNAVAILABLE", ActorType: model.SystemDecisionActorType, Actor: model.SubjectID(uuid.New()), Tenant: model.TenantID(uuid.New()), Context: model.ContextID(uuid.New()), CommandID: uuid.New(), OccurredAt: now.Add(time.Second)}
			draftQ := New().Tx(tx)
			require.NoError(t, draftQ.AppendReview(ctx, event))
			latest, err := draftQ.LatestReview(ctx, owner, own.Draft.ID)
			require.NoError(t, err)
			require.Equal(t, event, latest)
			reviewed, err := readWizardSnapshot(ctx, db, owner, now.Add(time.Second), own.Draft.ID)
			require.NoError(t, err)
			require.Equal(t, &event, reviewed.Review)
			_, err = draftQ.LatestReview(ctx, foreign, own.Draft.ID)
			require.Error(t, err)
			fail := func(stmt func() error) {
				t.Helper()
				_, err := db.Exec(ctx, "SAVEPOINT denied_review")
				require.NoError(t, err)
				require.Error(t, stmt())
				_, err = db.Exec(ctx, "ROLLBACK TO SAVEPOINT denied_review")
				require.NoError(t, err)
				_, err = db.Exec(ctx, "RELEASE SAVEPOINT denied_review")
				require.NoError(t, err)
			}
			forged := event
			forged.Revision = 2
			forged.CommandID = uuid.New()
			forged.MerchantID = foreign
			fail(func() error { return draftQ.AppendReview(ctx, forged) })
			forged = event
			forged.Revision = 3
			forged.CommandID = uuid.New()
			fail(func() error { return draftQ.AppendReview(ctx, forged) })
			fail(func() error {
				_, err := db.Exec(ctx, "UPDATE merchant_onboarding_reviews SET reason='rewritten' WHERE draft_id=$1", event.DraftID)
				return err
			})
			approved := event
			approved.Revision = 2
			approved.CommandID = uuid.New()
			approved.Status = model.ApprovedRetryOnboardingReviewStatus
			approved.ActorType = model.AdminDecisionActorType
			approved.ReasonCode = "RETRY_APPROVED"
			approved.Reason = "dependency restored"
			approved.OccurredAt = event.OccurredAt.Add(time.Second)
			approved, err = pointfixture.WithApplicationDecision(ctx, tx, approved)
			require.NoError(t, err)
			require.NoError(t, draftQ.AppendReview(ctx, approved))
			resolved := event
			resolved.Revision = 3
			resolved.Status = model.ResolvedOnboardingReviewStatus
			resolved.CommandID = uuid.New()
			resolved.ReasonCode = "STAGE_COMPLETED"
			resolved.OccurredAt = approved.OccurredAt.Add(time.Second)
			require.NoError(t, draftQ.AppendReview(ctx, resolved))
			failure := event
			failure.Revision = 4
			failure.CommandID = uuid.New()
			failure.Stage = "eligibility_pending"
			failure.Status = model.RequiredOnboardingReviewStatus
			failure.OccurredAt = resolved.OccurredAt.Add(time.Second)
			failure, err = pointfixture.WithApplicationDecision(ctx, tx, failure)
			require.NoError(t, err)
			require.NoError(t, draftQ.AppendReview(ctx, failure))
			rejected := approved
			rejected.Revision = 5
			rejected.CommandID = uuid.New()
			rejected.Stage = failure.Stage
			rejected.Status = model.RejectedOnboardingReviewStatus
			rejected.ReasonCode = "APPLICATION_REJECTED"
			rejected.OccurredAt = failure.OccurredAt.Add(time.Second)
			rejected, err = pointfixture.WithApplicationDecision(ctx, tx, rejected)
			require.NoError(t, err)
			require.NoError(t, draftQ.AppendReview(ctx, rejected))
			forged = failure
			forged.Revision = 6
			forged.CommandID = uuid.New()
			forged.OccurredAt = rejected.OccurredAt.Add(time.Second)
			fail(func() error { return draftQ.AppendReview(ctx, forged) })
			other, err = readWizardSnapshot(ctx, db, foreign, now, other.Draft.ID)
			require.NoError(t, err)
			require.Nil(t, other.Review)
			history, err := draftQ.ListReviews(ctx, owner, own.Draft.ID, 0, 3)
			require.NoError(t, err)
			require.Equal(t, []model.OnboardingApplicationReview{rejected, failure, resolved}, history)
			history, err = draftQ.ListReviews(ctx, owner, own.Draft.ID, resolved.Revision, 3)
			require.NoError(t, err)
			require.Equal(t, []model.OnboardingApplicationReview{approved, event}, history)

			return rollback
		})
	})
	require.ErrorIs(t, err, rollback)
}

func seedWizardPoint(
	t *testing.T,
	ctx context.Context,
	tx repo.Tx,
	owner model.ExternalMerchantID,
	now time.Time,
) model.MerchantAcceptancePoint {
	t.Helper()

	actor := model.SubjectID(uuid.New())
	draft, err := model.NewMerchantOnboardingDraft(model.MerchantOnboardingDraftID(uuid.New()), owner, actor, now)
	require.NoError(t, err)
	draftsQ := New().Tx(tx)
	_, err = draftsQ.Insert(ctx, draft)
	require.NoError(t, err)

	channel := model.SalesChannelSnapshot{
		ID: "test-wizard-channel", ExternalMerchantID: owner, Kind: model.SocialMediaSalesChannel,
		Status: model.ActiveSalesChannel, ReferenceVersion: "1", DestinationRevision: "same", ObservedAt: now,
	}
	draft, err = draftsQ.SelectChannel(ctx, repo.MerchantOnboardingDraftSelection{
		DraftID: draft.ID, Owner: owner, ExpectedRevision: draft.Revision, ChannelID: channel.ID,
		Observation: channel, Actor: actor, At: now,
	})
	require.NoError(t, err)

	_, err = draftsQ.Seal(ctx, model.MerchantOnboardingSubmissionSnapshot{
		Schema: model.MerchantOnboardingSubmissionSchema, DraftID: draft.ID, Revision: draft.Revision,
		Merchant: owner, MerchantVersion: 1, MerchantObservedAt: now, Channel: channel,
	}, actor, now)
	require.NoError(t, err)

	profilesQ := merchantprofilerp.New().Tx(tx)
	profile, err := profilesQ.Create(
		ctx,
		owner,
		"Synthetic merchant",
		model.PendingReviewMerchantStatus,
		[]model.FundingModel{},
		[]model.SettlementModel{},
		[]model.Currency{},
		model.HighRiskTier,
		0,
		"",
		0,
		model.IRJurisdiction,
		now,
		now,
	)
	require.NoError(t, err)

	point, err := model.NewMerchantAcceptancePoint(model.MerchantAcceptancePointID(uuid.New()), profile, channel.ID, channel)
	require.NoError(t, err)
	pointsQ := merchantacceptancepointrp.New().Tx(tx)
	point, err = pointsQ.Insert(ctx, point)
	require.NoError(t, err)
	return point
}
