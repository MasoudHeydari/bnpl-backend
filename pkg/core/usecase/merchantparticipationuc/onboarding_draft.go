package merchantparticipationuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// OnboardingDrafts handles private progress before Merchant participation submission.
type OnboardingDrafts struct {
	pool     repo.Pool
	drafts   repo.MerchantOnboardingDraft
	receipts repo.CommandReceipts
	clock    clock.Clock
}

// NewOnboardingDrafts creates the internal draft service.
func NewOnboardingDrafts(
	pool repo.Pool,
	drafts repo.MerchantOnboardingDraft,
	receipts repo.CommandReceipts,
	clk clock.Clock,
) (*OnboardingDrafts, error) {
	const op = "merchantparticipationuc.NewOnboardingDrafts"

	if pool == nil || drafts == nil || receipts == nil || clk == nil {
		return nil, fmt.Errorf("%s: pool, draft repository, receipts and clock are required", op)
	}

	return &OnboardingDrafts{pool: pool, drafts: drafts, receipts: receipts, clock: clk}, nil
}

// Open creates or resumes private progress. The original command replays its
// outcome; a fresh command can read the latest saved progress.
func (u *OnboardingDrafts) Open(ctx context.Context, auth permission.AuthContext, commandID uuid.UUID) (model.MerchantOnboardingDraft, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.Open"

	owner, err := merchantFromAuth(ctx, op, auth, permission.MerchantParticipationsSubmitMerchant)
	if err != nil {
		return model.MerchantOnboardingDraft{}, err
	}

	intent := onboardingDraftIntent{
		Merchant: owner, Subject: auth.SubjectID, Tenant: auth.TenantID, Context: auth.ContextID,
	}
	draft, _, err := commandreceipt.RunInPool(
		ctx,
		u.pool,
		u.receipts,
		commandID,
		"merchant.onboarding.open_draft.v1",
		intent,
		func(ctx context.Context, tx repo.Tx) (model.MerchantOnboardingDraft, error) {
			draftsQ := u.drafts.Tx(tx)
			current, err := draftsQ.GetByMerchant(ctx, owner)
			if err == nil || !cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return current, err
			}

			candidate, err := model.NewMerchantOnboardingDraft(model.MerchantOnboardingDraftID(uuid.New()), owner, auth.SubjectID, u.clock.Now())
			if err != nil {
				return model.MerchantOnboardingDraft{}, err
			}

			current, err = draftsQ.Insert(ctx, candidate)
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				// A concurrent open won the unique Merchant slot.
				return draftsQ.GetByMerchant(ctx, owner)
			}

			return current, err
		},
	)
	return draft, err
}

// Read returns only the draft owned by the caller's verified Merchant workspace.
func (u *OnboardingDrafts) Read(ctx context.Context, auth permission.AuthContext) (draft model.MerchantOnboardingDraft, err error) {
	const op = "merchantparticipationuc.OnboardingDrafts.Read"

	owner, err := merchantFromAuth(ctx, op, auth, permission.MerchantParticipationsSubmitMerchant)
	if err != nil {
		return draft, err
	}

	err = u.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		draftsQ := u.drafts.Conn(conn)
		draft, err = draftsQ.GetByMerchant(ctx, owner)
		return err
	})
	return draft, err
}

// SelectOnboardingDraftChannel is internal. Observation must be obtained from
// Merchant before opening a transaction, never decoded from a public request.
type SelectOnboardingDraftChannel struct {
	Auth             permission.AuthContext
	CommandID        uuid.UUID
	DraftID          model.MerchantOnboardingDraftID
	ExpectedRevision int64
	ChannelID        model.ExternalSalesChannelID
	Observation      model.SalesChannelSnapshot
}

type onboardingDraftIntent struct {
	Merchant model.ExternalMerchantID
	Subject  model.SubjectID
	Tenant   model.TenantID
	Context  model.ContextID
	Draft    model.MerchantOnboardingDraftID
	Revision int64
	Channel  model.ExternalSalesChannelID
}

// SelectChannel records the observed channel in a draft without creating an
// Acceptance Point, sending a participation request or granting eligibility.
func (u *OnboardingDrafts) SelectChannel(ctx context.Context, in SelectOnboardingDraftChannel) (model.MerchantOnboardingDraft, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.SelectChannel"

	owner, err := merchantFromAuth(ctx, op, in.Auth, permission.MerchantParticipationsSubmitMerchant)
	if err != nil {
		return model.MerchantOnboardingDraft{}, err
	}

	if in.DraftID.IsZero() || in.ExpectedRevision < 1 || in.ChannelID.IsZero() {
		return model.MerchantOnboardingDraft{}, cerr.InvalidArgument(model.ErrInvalidOnboardingDraft)
	}

	intent := onboardingDraftIntent{
		Merchant: owner, Subject: in.Auth.SubjectID, Tenant: in.Auth.TenantID, Context: in.Auth.ContextID,
		Draft: in.DraftID, Revision: in.ExpectedRevision, Channel: in.ChannelID,
	}
	draft, _, err := commandreceipt.RunInPool(
		ctx,
		u.pool,
		u.receipts,
		in.CommandID,
		"merchant.onboarding.select_draft_channel.v1",
		intent,
		func(ctx context.Context, tx repo.Tx) (model.MerchantOnboardingDraft, error) {
			err := in.Observation.ValidateBinding(owner, in.ChannelID)
			if err != nil {
				return model.MerchantOnboardingDraft{}, cerr.Conflict(err)
			}

			draftsQ := u.drafts.Tx(tx)
			return draftsQ.SelectChannel(ctx, repo.MerchantOnboardingDraftSelection{
				DraftID: in.DraftID, Owner: owner, ExpectedRevision: in.ExpectedRevision,
				ChannelID: in.ChannelID, Observation: in.Observation, Actor: in.Auth.SubjectID, At: u.clock.Now(),
			})
		},
	)
	return draft, err
}

// SealOnboardingDraft carries independently fetched Merchant and channel facts.
// It is an internal command, not a public request DTO.
type SealOnboardingDraft struct {
	Auth             permission.AuthContext
	CommandID        uuid.UUID
	DraftID          model.MerchantOnboardingDraftID
	ExpectedRevision int64
	Registration     model.InitialMerchantRegistrationFacts
	CurrentChannel   model.SalesChannelSnapshot
}

// SealInitial freezes the exact versioned submission evidence. It does not
// enter the legacy Outlet review lane or imply participation/credit approval.
func (u *OnboardingDrafts) SealInitial(ctx context.Context, in SealOnboardingDraft) (model.MerchantOnboardingDraft, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.SealInitial"
	owner, err := merchantFromAuth(ctx, op, in.Auth, permission.MerchantParticipationsSubmitMerchant)
	if err != nil {
		return model.MerchantOnboardingDraft{}, err
	}

	if in.DraftID.IsZero() || in.ExpectedRevision < 1 {
		return model.MerchantOnboardingDraft{}, cerr.InvalidArgument(model.ErrInvalidOnboardingDraft)
	}

	intent := onboardingDraftIntent{
		Merchant: owner, Subject: in.Auth.SubjectID, Tenant: in.Auth.TenantID, Context: in.Auth.ContextID,
		Draft: in.DraftID, Revision: in.ExpectedRevision,
	}
	draft, _, err := commandreceipt.RunInPool(
		ctx,
		u.pool,
		u.receipts,
		in.CommandID,
		"merchant.onboarding.seal_initial_draft.v1",
		intent,
		func(ctx context.Context, tx repo.Tx) (model.MerchantOnboardingDraft, error) {
			draftsQ := u.drafts.Tx(tx)
			current, err := draftsQ.GetByMerchant(ctx, owner)
			if err != nil {
				return model.MerchantOnboardingDraft{}, err
			}

			if current.ID != in.DraftID || current.SealedAt != nil {
				return model.MerchantOnboardingDraft{}, cerr.Conflict(model.ErrOnboardingDraftChanged)
			}

			snapshot, err := current.PrepareInitialSubmission(in.ExpectedRevision, in.Registration, in.CurrentChannel)
			if err != nil {
				return model.MerchantOnboardingDraft{}, cerr.Conflict(err)
			}

			return draftsQ.Seal(ctx, snapshot, in.Auth.SubjectID, u.clock.Now())
		},
	)
	return draft, err
}
