//go:build development && integration

package invariants

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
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
	individual, registered, outlet := merchant.IndividualMerchantType, merchant.CompletedBaseRegistration, false
	ref := &onboardingDraftReference{
		merchant: merchant.MerchantRef{
			MerchantID: owner, CommercialStatus: merchant.OperationalStatusActive, AggregateVersion: 1, ObservedAt: now,
			MerchantType: &individual, BaseRegistration: &registered, HasPhysicalOutlet: &outlet,
		},
		channel: merchant.SalesChannelReference{
			MerchantID: owner, ID: "test-social", Kind: model.SocialMediaSalesChannel, Status: model.ActiveSalesChannel,
			Version: 1, ObservedAt: now, Social: &merchant.SocialDestination{PlatformCode: "network", AccountHandle: "shop"},
		},
	}
	uc, err := merchantparticipationuc.NewOnboardingDrafts(
		f.runtime,
		merchantonboardingdraftrp.New(),
		merchantprofilerp.New(),
		commandreceiptrp.New(),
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
}
