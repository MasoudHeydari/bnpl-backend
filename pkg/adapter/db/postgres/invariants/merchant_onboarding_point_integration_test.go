//go:build development && integration

package invariants

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantonboardingdraftrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

func TestBindOnboardingPointRequiresExactSealAndStaysPending(t *testing.T) {
	f := newSecurityFixture(t)
	f.init(t)
	profile := insertAcceptancePointProfile(t, f)
	owner := profile.ExternalMerchantID
	now := time.Unix(1780000000, 0).UTC()
	individual, registered, outlet := model.IndividualMerchantType, model.CompletedBaseRegistration, false
	ref := &onboardingDraftReference{
		merchant: merchant.MerchantRef{
			MerchantID: owner, CommercialStatus: merchant.OperationalStatusActive, AggregateVersion: 1, ObservedAt: now,
			MerchantType: &individual, BaseRegistration: &registered, HasPhysicalOutlet: &outlet,
		},
		channel: merchant.SalesChannelReference{
			MerchantID: owner, ID: "test-social", Kind: model.SocialMediaSalesChannel, Status: model.ActiveSalesChannel,
			Version: 1, ObservedAt: now, Social: &merchant.SocialDestination{PlatformCode: "network", PlatformLabel: "شبکه آزمایشی", AccountHandle: "shop"},
		},
	}
	uc, err := merchantparticipationuc.NewOnboardingDrafts(
		f.runtime,
		merchantonboardingdraftrp.New(),
		merchantprofilerp.New(),
		commandreceiptrp.New(),
		decisionrp.New(),
		adapterclock.NewFixed(now, time.UTC),
		ref,
	)
	require.NoError(t, err)

	actor := permission.AuthContext{
		SubjectID: model.SubjectID(uuid.New()), TenantID: model.TenantID(uuid.New()), ContextID: model.ContextID(uuid.New()),
		Permissions: []string{permission.MerchantParticipationsSubmitMerchant.Code},
	}
	ctx := permission.WithMerchantWorkspace(f.ctx, permission.MerchantWorkspace{
		MerchantID: owner, Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
	})
	draft, err := uc.Open(ctx, actor, uuid.New(), false)
	require.NoError(t, err)
	selected, err := uc.SelectChannel(ctx, merchantparticipationuc.SelectOnboardingDraftChannel{
		Auth: actor, CommandID: uuid.New(), DraftID: draft.ID, ExpectedRevision: draft.Revision, ChannelID: ref.channel.ID,
	})
	require.NoError(t, err)

	input := merchantparticipationuc.BindOnboardingPointInput{
		CommandID: uuid.New(), MerchantID: owner, DraftID: selected.ID, DraftRevision: selected.Revision,
	}
	profiles, points := merchantprofilerp.New(), merchantacceptancepointrp.New()
	merchantCtx := permission.WithAuthContext(ctx, actor)
	_, err = uc.BindSealedPoint(merchantCtx, profiles, points, input)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)

	admin := actor
	admin.SubjectID = model.SubjectID(uuid.New())
	admin.Permissions = []string{permission.MerchantParticipationsManageAny.Code}
	adminCtx := permission.WithAuthContext(f.ctx, admin)
	_, err = uc.BindSealedPoint(adminCtx, profiles, points, input)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	_, err = uc.SealInitial(ctx, merchantparticipationuc.SealOnboardingDraft{
		Auth: actor, CommandID: uuid.New(), DraftID: selected.ID, ExpectedRevision: selected.Revision,
	})
	require.NoError(t, err)

	ref.channel.Social.AccountHandle = "replacement"
	_, err = uc.BindSealedPoint(adminCtx, profiles, points, input)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	ref.channel.Social.AccountHandle = "shop"
	// A display revision can advance without invalidating the exact destination binding.
	ref.channel.Version++
	point, err := uc.BindSealedPoint(adminCtx, profiles, points, input)
	require.NoError(t, err)
	require.Equal(t, profile.ID, point.MerchantProfileID)
	require.Equal(t, model.PendingReadinessAcceptancePointStatus, point.Status)
	require.Equal(t, "2", point.SalesChannel.ReferenceVersion)

	ref.failure = merchant.ErrBlocked
	replay, err := uc.BindSealedPoint(adminCtx, profiles, points, input)
	require.NoError(t, err)
	require.Equal(t, point, replay)

	another := input
	another.MerchantID = model.ExternalMerchantID(uuid.New())
	_, err = uc.BindSealedPoint(adminCtx, profiles, points, another)
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict), "%v", err)

	// Another application can bind another point without sharing the first
	// point's lifecycle. Use the existing commands and external fact fixture.
	ref.failure = nil
	ref.channel.ID = "second-point"
	ref.channel.Social.AccountHandle = "second-account"
	next, err := uc.Open(ctx, actor, uuid.New(), true)
	require.NoError(t, err)
	next, err = uc.SelectChannel(ctx, merchantparticipationuc.SelectOnboardingDraftChannel{
		Auth: actor, CommandID: uuid.New(), DraftID: next.ID, ExpectedRevision: next.Revision, ChannelID: ref.channel.ID,
	})
	require.NoError(t, err)
	next, err = uc.SealInitial(ctx, merchantparticipationuc.SealOnboardingDraft{
		Auth: actor, CommandID: uuid.New(), DraftID: next.ID, ExpectedRevision: next.Revision,
	})
	require.NoError(t, err)
	sibling, err := uc.BindSealedPoint(adminCtx, profiles, points, merchantparticipationuc.BindOnboardingPointInput{
		CommandID: uuid.New(), MerchantID: owner, DraftID: next.ID, DraftRevision: next.Revision,
	})
	require.NoError(t, err)
	require.NotEqual(t, point.ID, sibling.ID)

	pause := merchantparticipationuc.PointLifecycleInput{
		CommandID: uuid.New(), PointID: point.ID, ExpectedRevision: 0,
		To: model.SuspendedAcceptancePointStatus, Reason: "voluntary pause", Auth: actor,
	}
	forged := pause
	forged.AdminMerchant = owner
	_, err = uc.TransitionPoint(merchantCtx, profiles, points, forged)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)

	suspended, err := uc.TransitionPoint(merchantCtx, profiles, points, pause)
	require.NoError(t, err)
	require.Equal(t, model.SuspendedAcceptancePointStatus, suspended.To)
	require.EqualValues(t, 1, suspended.Revision)
	require.Equal(t, actor.SubjectID, suspended.Actor)
	require.Equal(t, pause.Reason, suspended.Reason)
	pausedAgain, err := uc.TransitionPoint(merchantCtx, profiles, points, pause)
	require.NoError(t, err)
	require.Equal(t, suspended, pausedAgain)
	changed := pause
	changed.Reason = "another reason"
	_, err = uc.TransitionPoint(merchantCtx, profiles, points, changed)
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict), "%v", err)
	changed.CommandID = uuid.New()
	_, err = uc.TransitionPoint(merchantCtx, profiles, points, changed)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	resume := merchantparticipationuc.PointLifecycleInput{
		CommandID: uuid.New(), PointID: point.ID, ExpectedRevision: suspended.Revision,
		To: model.PendingReadinessAcceptancePointStatus, Reason: "resume after pause", Auth: actor,
	}
	resumed, err := uc.TransitionPoint(merchantCtx, profiles, points, resume)
	require.NoError(t, err)
	require.Equal(t, model.PendingReadinessAcceptancePointStatus, resumed.To)
	require.EqualValues(t, 2, resumed.Revision)

	adminHold := pause
	adminHold.Auth, adminHold.AdminMerchant = admin, owner
	adminHold.Reason, adminHold.CommandID, adminHold.ExpectedRevision = "review required", uuid.New(), resumed.Revision
	held, err := uc.TransitionPoint(adminCtx, profiles, points, adminHold)
	require.NoError(t, err)
	require.EqualValues(t, 3, held.Revision)
	resume.CommandID, resume.ExpectedRevision = uuid.New(), held.Revision
	_, err = uc.TransitionPoint(merchantCtx, profiles, points, resume)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)
	resume.Auth, resume.AdminMerchant = admin, owner
	resume.CommandID = uuid.New()
	adminResumed, err := uc.TransitionPoint(adminCtx, profiles, points, resume)
	require.NoError(t, err)
	require.EqualValues(t, 4, adminResumed.Revision)
	require.Equal(t, model.PendingReadinessAcceptancePointStatus, adminResumed.To)

	// Explicit administrative approval of a resume must never synthesize an
	// active event; the ordinary activation still needs legal and FC evidence.
	resume.To = model.ActiveAcceptancePointStatus
	resume.CommandID, resume.ExpectedRevision = uuid.New(), adminResumed.Revision
	_, err = uc.TransitionPoint(adminCtx, profiles, points, resume)
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument), "%v", err)
	var siblingEvents int
	err = f.runtime.Pool.QueryRow(f.ctx, `SELECT count(*) FROM merchant_acceptance_point_lifecycle WHERE acceptance_point_id=$1`, sibling.ID).Scan(&siblingEvents)
	require.NoError(t, err)
	require.Zero(t, siblingEvents)
}
