//go:build development && integration

package invariants

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantonboardingdraftrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

func TestMerchantOnboardingDraftResumeScopeAndRevision(t *testing.T) {
	f := newSecurityFixture(t)
	f.init(t)
	require.NoError(t, VerifyRuntime(f.ctx, f.runtime))
	now := time.Unix(1780000000, 0).UTC()
	uc, err := merchantparticipationuc.NewOnboardingDrafts(
		f.runtime,
		merchantonboardingdraftrp.New(),
		commandreceiptrp.New(),
		adapterclock.NewFixed(now, time.UTC),
	)
	require.NoError(t, err)

	auth := permission.AuthContext{
		SubjectID: model.SubjectID(uuid.New()), TenantID: model.TenantID(uuid.New()), ContextID: model.ContextID(uuid.New()),
		Permissions: []string{permission.MerchantParticipationsSubmitMerchant.Code},
	}
	owner := model.ExternalMerchantID(uuid.New())
	another := model.ExternalMerchantID(uuid.New())
	all := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
	ctx := permission.WithMerchantWorkspace(f.ctx, permission.MerchantWorkspace{MerchantID: owner, Scope: all})
	other := permission.WithMerchantWorkspace(f.ctx, permission.MerchantWorkspace{MerchantID: another, Scope: all})

	openCommand := uuid.New()
	draft, err := uc.Open(ctx, auth, openCommand)
	require.NoError(t, err)
	require.Equal(t, owner, draft.ExternalMerchant)
	require.Equal(t, int64(1), draft.Revision)
	require.Nil(t, draft.Selection)

	resumed, err := uc.Open(ctx, auth, uuid.New())
	require.NoError(t, err)
	require.Equal(t, draft.ID, resumed.ID)

	_, err = uc.Open(other, auth, openCommand)
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict), "%v", err)

	_, err = uc.Read(other, auth)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

	_, err = uc.Read(f.ctx, auth)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)

	choose := merchantparticipationuc.SelectOnboardingDraftChannel{
		Auth: auth, CommandID: uuid.New(), DraftID: draft.ID, ExpectedRevision: draft.Revision, ChannelID: "test-social",
		Observation: model.SalesChannelSnapshot{
			ID: "test-social", ExternalMerchantID: owner, Kind: model.SocialMediaSalesChannel, Status: model.ActiveSalesChannel,
			ReferenceVersion: "1", DestinationRevision: "same-account", ObservedAt: now,
		},
	}
	selected, err := uc.SelectChannel(ctx, choose)
	require.NoError(t, err)
	require.Equal(t, int64(2), selected.Revision)
	require.Equal(t, &choose.Observation, selected.Selection)

	replay, err := uc.SelectChannel(ctx, choose)
	require.NoError(t, err)
	require.Equal(t, selected, replay)

	changed := choose
	changed.ChannelID = "another-channel"
	_, err = uc.SelectChannel(ctx, changed)
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict), "%v", err)

	stale := choose
	stale.CommandID = uuid.New()
	_, err = uc.SelectChannel(ctx, stale)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	wrongOwner := choose
	wrongOwner.CommandID = uuid.New()
	wrongOwner.ExpectedRevision = 2
	wrongOwner.Observation.ExternalMerchantID = another
	_, err = uc.SelectChannel(ctx, wrongOwner)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	persisted, err := uc.Read(ctx, auth)
	require.NoError(t, err)
	require.Equal(t, selected, persisted)

	_, err = f.runtime.Pool.Exec(f.ctx, "UPDATE merchant_onboarding_drafts SET external_merchant_id=$1 WHERE id=$2", another, draft.ID)
	requireConstraint(t, err, "42501", "")

	yes, no := true, false
	seal := merchantparticipationuc.SealOnboardingDraft{
		Auth: auth, CommandID: uuid.New(), DraftID: draft.ID, ExpectedRevision: 2,
		Registration: model.InitialMerchantRegistrationFacts{
			Owner: owner, Individual: &yes, BaseRegistered: &yes,
			HasPhysicalOutlet: nil, MerchantVersion: 3, ObservedAt: now,
		},
		CurrentChannel: choose.Observation,
	}
	_, err = uc.SealInitial(ctx, seal)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	seal.Registration.HasPhysicalOutlet = &no
	sealed, err := uc.SealInitial(ctx, seal)
	require.NoError(t, err)
	require.NotNil(t, sealed.SealedAt)
	require.NotNil(t, sealed.Submission)
	require.Equal(t, int64(2), sealed.Submission.Revision)
	require.Equal(t, int64(3), sealed.Submission.MerchantVersion)

	seal.Registration.HasPhysicalOutlet = nil
	replayedSeal, err := uc.SealInitial(ctx, seal)
	require.NoError(t, err)
	require.Equal(t, sealed, replayedSeal)

	stale.CommandID = uuid.New()
	stale.ExpectedRevision = 2
	_, err = uc.SelectChannel(ctx, stale)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	_, err = f.runtime.Pool.Exec(f.ctx, "UPDATE merchant_onboarding_drafts SET revision=revision+1 WHERE id=$1", draft.ID)
	requireConstraint(t, err, "23514", "")
}
