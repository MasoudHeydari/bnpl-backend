//go:build development && integration

package invariants

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantonboardingdraftrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

func TestMerchantOnboardingDraftResumeScopeAndRevision(t *testing.T) {
	f := newSecurityFixture(t)
	f.init(t)
	require.NoError(t, VerifyRuntime(f.ctx, f.runtime))
	now := time.Unix(1780000000, 0).UTC()
	owner := model.ExternalMerchantID(uuid.New())
	individual, registered := model.IndividualMerchantType, model.CompletedBaseRegistration
	reference := &onboardingDraftReference{
		merchant: merchant.MerchantRef{
			MerchantID: owner, CommercialStatus: merchant.OperationalStatusActive, AggregateVersion: 3, ObservedAt: now, TradeName: "Pending social merchant",
			MerchantType: &individual, BaseRegistration: &registered,
		},
		channel: merchant.SalesChannelReference{
			ID: "test-social", MerchantID: owner, Kind: model.SocialMediaSalesChannel,
			Status: model.ActiveSalesChannel, Version: 1, ObservedAt: now,
			Social: &merchant.SocialDestination{PlatformCode: "test-network", PlatformLabel: "شبکه آزمایشی", AccountHandle: "same-account"},
		},
	}
	uc, err := merchantparticipationuc.NewOnboardingDrafts(
		f.runtime,
		merchantonboardingdraftrp.New(),
		merchantprofilerp.New(),
		commandreceiptrp.New(),
		decisionrp.New(),
		adapterclock.NewFixed(now, time.UTC),
		reference,
	)
	require.NoError(t, err)

	auth := permission.AuthContext{
		SubjectID: model.SubjectID(uuid.New()), TenantID: model.TenantID(uuid.New()), ContextID: model.ContextID(uuid.New()),
		Permissions: []string{permission.MerchantParticipationsSubmitMerchant.Code},
	}
	another := model.ExternalMerchantID(uuid.New())
	all := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
	ctx := permission.WithMerchantWorkspace(f.ctx, permission.MerchantWorkspace{MerchantID: owner, Scope: all})
	other := permission.WithMerchantWorkspace(f.ctx, permission.MerchantWorkspace{MerchantID: another, Scope: all})

	openCommand := uuid.New()
	draft, err := uc.Open(ctx, auth, openCommand, false)
	require.NoError(t, err)
	require.Equal(t, owner, draft.ExternalMerchant)
	require.Equal(t, int64(1), draft.Revision)
	require.Nil(t, draft.Selection)

	resumed, err := uc.Open(ctx, auth, uuid.New(), false)
	require.NoError(t, err)
	require.Equal(t, draft.ID, resumed.ID)

	_, err = uc.Open(other, auth, openCommand, false)
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict), "%v", err)

	_, err = uc.Read(other, auth, model.MerchantOnboardingDraftID{})
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

	_, err = uc.Read(f.ctx, auth, model.MerchantOnboardingDraftID{})
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)

	choose := merchantparticipationuc.SelectOnboardingDraftChannel{
		Auth: auth, CommandID: uuid.New(), DraftID: draft.ID, ExpectedRevision: draft.Revision, ChannelID: "test-social",
	}
	selected, err := uc.SelectChannel(ctx, choose)
	require.NoError(t, err)
	require.Equal(t, int64(2), selected.Revision)
	observation, err := reference.channel.BindingSnapshot()
	require.NoError(t, err)
	require.Equal(t, &observation, selected.Selection)
	require.Equal(t, 1, reference.channelReads)

	reference.failure = merchant.ErrBlocked
	replay, err := uc.SelectChannel(ctx, choose)
	require.NoError(t, err)
	require.Equal(t, selected, replay)
	require.Equal(t, 1, reference.channelReads)
	reference.failure = nil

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
	reference.channel.MerchantID = another
	_, err = uc.SelectChannel(ctx, wrongOwner)
	require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable), "%v", err)
	reference.channel.MerchantID = owner

	persisted, err := uc.Read(ctx, auth, model.MerchantOnboardingDraftID{})
	require.NoError(t, err)
	require.Equal(t, selected, persisted)

	_, err = f.runtime.Pool.Exec(f.ctx, "UPDATE merchant_onboarding_drafts SET external_merchant_id=$1 WHERE id=$2", another, draft.ID)
	requireConstraint(t, err, "42501", "")

	// Missing merchant type is still indeterminate; outlet presence is not a gate.
	reference.merchant.MerchantType = nil
	seal := merchantparticipationuc.SealOnboardingDraft{
		Auth: auth, CommandID: uuid.New(), DraftID: draft.ID, ExpectedRevision: 2,
	}
	_, err = uc.SealInitial(ctx, seal)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	var profiles int
	err = f.runtime.Pool.QueryRow(f.ctx, "SELECT count(*) FROM merchant_profiles WHERE external_merchant_id=$1", owner).Scan(&profiles)
	require.NoError(t, err)
	require.Zero(t, profiles, "an ineligible seal does not create a profile")

	reference.merchant.MerchantType = &individual
	sealed, err := uc.SealInitial(ctx, seal)
	require.NoError(t, err)
	require.NotNil(t, sealed.SealedAt)
	require.NotNil(t, sealed.Submission)
	require.Equal(t, int64(2), sealed.Submission.Revision)
	require.Equal(t, int64(3), sealed.Submission.MerchantVersion)

	merchantReads, channelReads := reference.merchantReads, reference.channelReads
	reference.failure = merchant.ErrBlocked
	replayedSeal, err := uc.SealInitial(ctx, seal)
	require.NoError(t, err)
	require.Equal(t, sealed, replayedSeal)
	require.Equal(t, merchantReads, reference.merchantReads)
	require.Equal(t, channelReads, reference.channelReads)

	// Multiple independent retries of the exact sealed revision converge,
	// without rereading Merchant, modifying the seal or duplicating a profile.
	var retries errgroup.Group
	for range 8 {
		retries.Go(func() error {
			retry := seal
			retry.CommandID = uuid.New()
			resumed, err := uc.SealInitial(ctx, retry)
			if err != nil {
				return err
			}

			if resumed.ID != sealed.ID || resumed.SealedAt == nil || !resumed.SealedAt.Equal(*sealed.SealedAt) {
				return model.ErrOnboardingDraftChanged
			}

			return nil
		})
	}
	require.NoError(t, retries.Wait())
	require.Equal(t, merchantReads, reference.merchantReads)
	require.Equal(t, channelReads, reference.channelReads)

	var displayName string
	var profileStatus model.MerchantStatus
	var maxAmount uint64
	err = f.runtime.Pool.QueryRow(f.ctx, `
		SELECT display_name,status,max_amount_minor FROM merchant_profiles WHERE external_merchant_id=$1`, owner,
	).Scan(&displayName, &profileStatus, &maxAmount)
	require.NoError(t, err)
	require.Equal(t, "Pending social merchant", displayName)
	require.Equal(t, model.PendingReviewMerchantStatus, profileStatus)
	require.Zero(t, maxAmount)
	err = f.runtime.Pool.QueryRow(f.ctx, "SELECT count(*) FROM merchant_profiles WHERE external_merchant_id=$1", owner).Scan(&profiles)
	require.NoError(t, err)
	require.Equal(t, 1, profiles)

	stale.CommandID = uuid.New()
	stale.ExpectedRevision = 2
	_, err = uc.SelectChannel(ctx, stale)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	_, err = f.runtime.Pool.Exec(f.ctx, "UPDATE merchant_onboarding_drafts SET revision=revision+1 WHERE id=$1", draft.ID)
	requireConstraint(t, err, "23514", "")

	// Refreshing ordinary progress after sealing cannot unexpectedly allocate a
	// new application. Explicit new intent opens the next editable slot.
	latest, err := uc.Open(ctx, auth, uuid.New(), false)
	require.NoError(t, err)
	require.Equal(t, sealed.ID, latest.ID)
	created := make(chan model.MerchantOnboardingDraft, 8)
	var opens errgroup.Group
	for range cap(created) {
		opens.Go(func() error {
			next, err := uc.Open(ctx, auth, uuid.New(), true)
			if err != nil {
				return err
			}

			created <- next
			return nil
		})
	}

	require.NoError(t, opens.Wait())
	close(created)
	next := <-created
	require.NotEqual(t, sealed.ID, next.ID)
	require.Nil(t, next.SealedAt)
	for candidate := range created {
		require.Equal(t, next.ID, candidate.ID)
	}

	// Old evidence is still addressable and replay uses its exact ID even
	// after another application opens. Other merchants cannot address it.
	old, err := uc.Read(ctx, auth, sealed.ID)
	require.NoError(t, err)
	require.Equal(t, sealed, old)
	_, err = uc.Read(other, auth, sealed.ID)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
	oldReplay := seal
	oldReplay.CommandID = uuid.New()
	old, err = uc.SealInitial(ctx, oldReplay)
	require.NoError(t, err)
	require.Equal(t, sealed, old)

	reference.failure = nil
	reference.channel.ID = "second-social"
	reference.channel.Social.AccountHandle = "second-account"
	second, err := uc.SelectChannel(ctx, merchantparticipationuc.SelectOnboardingDraftChannel{
		Auth: auth, CommandID: uuid.New(), DraftID: next.ID, ExpectedRevision: next.Revision, ChannelID: reference.channel.ID,
	})
	require.NoError(t, err)
	second, err = uc.SealInitial(ctx, merchantparticipationuc.SealOnboardingDraft{
		Auth: auth, CommandID: uuid.New(), DraftID: second.ID, ExpectedRevision: second.Revision,
	})
	require.NoError(t, err)
	require.Equal(t, model.ExternalSalesChannelID("second-social"), second.Submission.Channel.ID)
	require.NotEqual(t, sealed.Submission.Channel.DestinationRevision, second.Submission.Channel.DestinationRevision)
	var applications int
	err = f.runtime.Pool.QueryRow(f.ctx, `SELECT count(*) FROM merchant_onboarding_drafts WHERE external_merchant_id=$1 AND sealed_at IS NOT NULL`, owner).Scan(&applications)
	require.NoError(t, err)
	require.Equal(t, 2, applications)
	err = f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		q := merchantonboardingdraftrp.New().Conn(conn)
		for _, want := range []model.MerchantOnboardingDraft{sealed, second} {
			got, err := q.GetSealedByChannel(ctx, owner, want.Submission.Channel.ID, want.Submission.Channel.DestinationRevision)
			require.NoError(t, err)
			require.Equal(t, want, got)
			status, err := merchantonboardingdraftrp.ReadWizardSnapshot(ctx, conn, owner, now, want.ID)
			require.NoError(t, err)
			require.NotNil(t, status.Draft)
			require.Equal(t, want.ID, status.Draft.ID)
			require.Equal(t, want.Submission.Channel.ID, status.Draft.Channel)
		}

		_, err := q.GetSealedByChannel(ctx, owner, sealed.Submission.Channel.ID, second.Submission.Channel.DestinationRevision)
		require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
		return nil
	})
	require.NoError(t, err)
	err = f.runtime.Pool.QueryRow(f.ctx, `SELECT count(*) FROM merchant_profiles WHERE external_merchant_id=$1`, owner).Scan(&profiles)
	require.NoError(t, err)
	require.Equal(t, 1, profiles)
}

type onboardingDraftReference struct {
	merchant      merchant.MerchantRef
	channel       merchant.SalesChannelReference
	failure       error
	merchantReads int
	channelReads  int
}

func (r *onboardingDraftReference) GetMerchant(_ context.Context, _ model.ExternalMerchantID) (merchant.MerchantRef, error) {
	r.merchantReads++
	return r.merchant, r.failure
}

func (r *onboardingDraftReference) GetSalesChannel(_ context.Context, _ model.ExternalMerchantID, _ model.ExternalSalesChannelID) (merchant.SalesChannelReference, error) {
	r.channelReads++
	return r.channel, r.failure
}

func (r *onboardingDraftReference) ListSalesChannels(_ context.Context, _ model.ExternalMerchantID, _ uint32, _ string) (merchant.ListSalesChannelsResult, error) {
	return merchant.ListSalesChannelsResult{Channels: []merchant.SalesChannelReference{r.channel}, ObservedAt: r.channel.ObservedAt}, r.failure
}

// TestMerchantOnboardingSealIndependentOfTypeAndOutlet exercises the real
// transaction, write privilege, command receipt and profile repository.
func TestMerchantOnboardingSealIndependentOfTypeAndOutlet(t *testing.T) {
	f := newSecurityFixture(t)
	f.init(t)
	now := time.Unix(1780000000, 0).UTC()
	registered := model.CompletedBaseRegistration
	yes, no := true, false
	for _, c := range []struct {
		name   string
		kind   model.MerchantType
		outlet *bool
	}{
		{"individual_without_outlet", model.IndividualMerchantType, &no},
		{"individual_with_outlet", model.IndividualMerchantType, &yes},
		{"company_without_outlet", model.LegalEntityMerchantType, &no},
		{"company_with_outlet", model.LegalEntityMerchantType, &yes},
		{"company_unknown_outlet", model.LegalEntityMerchantType, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			owner := model.ExternalMerchantID(uuid.New())
			ref := &onboardingDraftReference{
				merchant: merchant.MerchantRef{
					MerchantID: owner, MerchantType: &c.kind, BaseRegistration: &registered,
					HasPhysicalOutlet: c.outlet, CommercialStatus: merchant.OperationalStatusActive,
					AggregateVersion: 1, ObservedAt: now, TradeName: "Test merchant",
				},
				channel: merchant.SalesChannelReference{
					MerchantID: owner, ID: "selected-social", Kind: model.SocialMediaSalesChannel,
					Status: model.ActiveSalesChannel, Version: 1, ObservedAt: now,
					Social: &merchant.SocialDestination{PlatformCode: "network", AccountHandle: "test", PlatformLabel: "شبکه آزمایشی"},
				},
			}
			uc, err := merchantparticipationuc.NewOnboardingDrafts(
				f.runtime, merchantonboardingdraftrp.New(), merchantprofilerp.New(), commandreceiptrp.New(), decisionrp.New(),
				adapterclock.NewFixed(now, time.UTC), ref,
			)
			require.NoError(t, err)
			auth := permission.AuthContext{SubjectID: model.SubjectID(uuid.New()), TenantID: model.TenantID(uuid.New()), ContextID: model.ContextID(uuid.New()), Permissions: []string{permission.MerchantParticipationsSubmitMerchant.Code}}
			ctx := permission.WithMerchantWorkspace(f.ctx, permission.MerchantWorkspace{MerchantID: owner, Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets}})
			draft, err := uc.Open(ctx, auth, uuid.New(), false)
			require.NoError(t, err)
			selected, err := uc.SelectChannel(ctx, merchantparticipationuc.SelectOnboardingDraftChannel{
				Auth: auth, CommandID: uuid.New(), DraftID: draft.ID, ExpectedRevision: draft.Revision, ChannelID: ref.channel.ID,
			})
			require.NoError(t, err)
			input := merchantparticipationuc.SealOnboardingDraft{Auth: auth, CommandID: uuid.New(), DraftID: draft.ID, ExpectedRevision: selected.Revision}
			sealed, err := uc.SealInitial(ctx, input)
			require.NoError(t, err)
			require.NotNil(t, sealed.Submission)
			require.NotNil(t, sealed.SealedAt)
			replay, err := uc.SealInitial(ctx, input)
			require.NoError(t, err)
			require.Equal(t, sealed, replay)
			var profileCount, pointCount int
			require.NoError(t, f.runtime.Pool.QueryRow(f.ctx, "SELECT count(*) FROM merchant_profiles WHERE external_merchant_id=$1", owner).Scan(&profileCount))
			require.Equal(t, 1, profileCount)
			require.NoError(t, f.runtime.Pool.QueryRow(f.ctx, "SELECT count(*) FROM merchant_acceptance_points WHERE external_merchant_id=$1", owner).Scan(&pointCount))
			require.Zero(t, pointCount, "Seal cannot activate or create a point")
		})
	}
}
