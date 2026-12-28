package merchantparticipationuc

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	selectDraftChannelOperation = "merchant.onboarding.select_draft_channel.v1"
	sealInitialDraftOperation   = "merchant.onboarding.seal_initial_draft.v1"
)

// OnboardingReference provides authoritative Merchant and sales channel facts.
type OnboardingReference interface {
	GetMerchant(context.Context, model.ExternalMerchantID) (merchant.MerchantRef, error)
	GetSalesChannel(context.Context, model.ExternalMerchantID, model.ExternalSalesChannelID) (merchant.SalesChannelReference, error)
}

// OnboardingDrafts handles private progress before Merchant participation submission.
type OnboardingDrafts struct {
	pool      repo.Pool
	drafts    repo.MerchantOnboardingDraft
	profiles  repo.MerchantOnboardingProfileWriter
	receipts  repo.CommandReceipts
	clock     clock.Clock
	reference OnboardingReference
}

// NewOnboardingDrafts creates the internal draft service.
func NewOnboardingDrafts(
	pool repo.Pool,
	drafts repo.MerchantOnboardingDraft,
	profiles repo.MerchantOnboardingProfileWriter,
	receipts repo.CommandReceipts,
	clk clock.Clock,
	reference OnboardingReference,
) (*OnboardingDrafts, error) {
	const op = "merchantparticipationuc.NewOnboardingDrafts"

	if pool == nil || drafts == nil || profiles == nil || receipts == nil || clk == nil || reference == nil {
		return nil, fmt.Errorf("%s: pool, draft and profile repositories, receipts, clock and Merchant reference are required", op)
	}

	return &OnboardingDrafts{pool: pool, drafts: drafts, profiles: profiles, receipts: receipts, clock: clk, reference: reference}, nil
}

// Open creates or resumes private progress. The original command replays its
// outcome; a fresh command resumes the latest saved progress unless the caller
// explicitly requests a new application after a seal.
func (u *OnboardingDrafts) Open(ctx context.Context, auth permission.AuthContext, commandID uuid.UUID, startNew bool) (model.MerchantOnboardingDraft, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.Open"

	owner, err := merchantFromAuth(ctx, op, auth, permission.MerchantParticipationsSubmitMerchant)
	if err != nil {
		return model.MerchantOnboardingDraft{}, err
	}

	intent := onboardingDraftIntent{
		Merchant: owner, Subject: auth.SubjectID, Tenant: auth.TenantID, Context: auth.ContextID, StartNew: startNew,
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
			if err != nil && !cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return model.MerchantOnboardingDraft{}, err
			}

			if err == nil && (!startNew || current.SealedAt == nil) {
				return current, nil
			}

			candidate, err := model.NewMerchantOnboardingDraft(model.MerchantOnboardingDraftID(uuid.New()), owner, auth.SubjectID, u.clock.Now())
			if err != nil {
				return model.MerchantOnboardingDraft{}, err
			}

			current, err = draftsQ.Insert(ctx, candidate)
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				// A concurrent open won the editable Merchant slot.
				return draftsQ.GetByMerchant(ctx, owner)
			}

			return current, err
		},
	)
	return draft, err
}

// Read returns only the draft owned by the caller's verified Merchant workspace.
func (u *OnboardingDrafts) Read(ctx context.Context, auth permission.AuthContext, id model.MerchantOnboardingDraftID) (draft model.MerchantOnboardingDraft, err error) {
	const op = "merchantparticipationuc.OnboardingDrafts.Read"

	owner, err := merchantFromAuth(ctx, op, auth, permission.MerchantParticipationsSubmitMerchant)
	if err != nil {
		return draft, err
	}

	err = u.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		draftsQ := u.drafts.Conn(conn)
		if id.IsZero() {
			draft, err = draftsQ.GetByMerchant(ctx, owner)
		} else {
			draft, err = draftsQ.GetByID(ctx, owner, id)
		}

		return err
	})
	return draft, err
}

// SelectOnboardingDraftChannel carries only selection intent. The use case
// reads the observed channel from Merchant.
type SelectOnboardingDraftChannel struct {
	Auth             permission.AuthContext
	CommandID        uuid.UUID
	DraftID          model.MerchantOnboardingDraftID
	ExpectedRevision int64
	ChannelID        model.ExternalSalesChannelID
}

type onboardingDraftIntent struct {
	Merchant model.ExternalMerchantID
	Subject  model.SubjectID
	Tenant   model.TenantID
	Context  model.ContextID
	Draft    model.MerchantOnboardingDraftID
	Revision int64
	Channel  model.ExternalSalesChannelID
	StartNew bool
}

// SelectChannel records the observed channel in a draft without creating an
// Acceptance Point, sending a participation request or granting eligibility.
func (u *OnboardingDrafts) SelectChannel(ctx context.Context, in SelectOnboardingDraftChannel) (model.MerchantOnboardingDraft, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.SelectChannel"

	owner, err := merchantFromAuth(ctx, op, in.Auth, permission.MerchantParticipationsSubmitMerchant)
	if err != nil {
		return model.MerchantOnboardingDraft{}, err
	}

	if in.CommandID == uuid.Nil || in.DraftID.IsZero() || in.ExpectedRevision < 1 || in.ChannelID.IsZero() {
		return model.MerchantOnboardingDraft{}, cerr.InvalidArgument(model.ErrInvalidOnboardingDraft)
	}

	intent := onboardingDraftIntent{
		Merchant: owner, Subject: in.Auth.SubjectID, Tenant: in.Auth.TenantID, Context: in.Auth.ContextID,
		Draft: in.DraftID, Revision: in.ExpectedRevision, Channel: in.ChannelID,
	}
	prior, found, err := commandreceipt.Read[model.MerchantOnboardingDraft](
		ctx, u.pool, u.receipts, in.CommandID, selectDraftChannelOperation, intent,
	)
	if err != nil || found {
		return prior, err
	}

	if _, err := u.requireUnsealedRevision(ctx, in.Auth, in.DraftID, in.ExpectedRevision); err != nil {
		return model.MerchantOnboardingDraft{}, err
	}

	observation, err := u.observeChannel(ctx, owner, in.ChannelID)
	if err != nil {
		return model.MerchantOnboardingDraft{}, err
	}

	draft, _, err := commandreceipt.RunInPool(
		ctx,
		u.pool,
		u.receipts,
		in.CommandID,
		selectDraftChannelOperation,
		intent,
		func(ctx context.Context, tx repo.Tx) (model.MerchantOnboardingDraft, error) {
			draftsQ := u.drafts.Tx(tx)
			return draftsQ.SelectChannel(ctx, repo.MerchantOnboardingDraftSelection{
				DraftID: in.DraftID, Owner: owner, ExpectedRevision: in.ExpectedRevision,
				ChannelID: in.ChannelID, Observation: observation, Actor: in.Auth.SubjectID, At: u.clock.Now(),
			})
		},
	)
	return draft, err
}

// SealOnboardingDraft identifies the exact saved revision to submit.
type SealOnboardingDraft struct {
	Auth             permission.AuthContext
	CommandID        uuid.UUID
	DraftID          model.MerchantOnboardingDraftID
	ExpectedRevision int64
}

// SealInitial freezes the exact submission and ensures a pending BNPL profile
// in the same transaction. An exact sealed revision can be resumed with a
// fresh command without refreshing or changing the sealed evidence. It never
// enters the Outlet review lane or implies participation or credit approval.
func (u *OnboardingDrafts) SealInitial(ctx context.Context, in SealOnboardingDraft) (model.MerchantOnboardingDraft, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.SealInitial"
	owner, err := wizardMerchantFromAuth(ctx, op, in.Auth, permission.MerchantParticipationsSubmitMerchant)
	if err != nil {
		return model.MerchantOnboardingDraft{}, err
	}

	if in.CommandID == uuid.Nil || in.DraftID.IsZero() || in.ExpectedRevision < 1 {
		return model.MerchantOnboardingDraft{}, cerr.InvalidArgument(model.ErrInvalidOnboardingDraft)
	}

	intent := onboardingDraftIntent{
		Merchant: owner, Subject: in.Auth.SubjectID, Tenant: in.Auth.TenantID, Context: in.Auth.ContextID,
		Draft: in.DraftID, Revision: in.ExpectedRevision,
	}
	prior, found, err := commandreceipt.Read[model.MerchantOnboardingDraft](
		ctx, u.pool, u.receipts, in.CommandID, sealInitialDraftOperation, intent,
	)
	if err != nil || found {
		return prior, err
	}

	prefetched, err := u.Read(ctx, in.Auth, in.DraftID)
	if err != nil {
		return model.MerchantOnboardingDraft{}, err
	}

	if prefetched.ID != in.DraftID || prefetched.Revision != in.ExpectedRevision {
		return model.MerchantOnboardingDraft{}, cerr.Conflict(model.ErrOnboardingDraftChanged)
	}

	var snapshot model.MerchantOnboardingSubmissionSnapshot
	displayName := owner.String()
	if prefetched.SealedAt == nil {
		if prefetched.Selection == nil {
			return model.MerchantOnboardingDraft{}, cerr.Conflict(model.ErrInvalidOnboardingDraft)
		}

		registration, tradeName, err := u.observeRegistration(ctx, owner)
		if err != nil {
			return model.MerchantOnboardingDraft{}, err
		}

		if tradeName != "" {
			displayName = tradeName
		}

		channel, err := u.observeChannel(ctx, owner, prefetched.Selection.ID)
		if err != nil {
			return model.MerchantOnboardingDraft{}, err
		}

		snapshot, err = prefetched.PrepareInitialSubmission(in.ExpectedRevision, registration, channel)
		if err != nil {
			return model.MerchantOnboardingDraft{}, cerr.Conflict(err)
		}
	}

	draft, _, err := commandreceipt.RunInPool(
		ctx,
		u.pool,
		u.receipts,
		in.CommandID,
		sealInitialDraftOperation,
		intent,
		func(ctx context.Context, tx repo.Tx) (model.MerchantOnboardingDraft, error) {
			draftsQ := u.drafts.Tx(tx)
			current, err := draftsQ.GetByID(ctx, owner, in.DraftID)
			if err != nil {
				return model.MerchantOnboardingDraft{}, err
			}

			if current.ID != in.DraftID || current.Revision != in.ExpectedRevision {
				return model.MerchantOnboardingDraft{}, cerr.Conflict(model.ErrOnboardingDraftChanged)
			}

			now := u.clock.Now()
			if current.SealedAt == nil {
				if prefetched.SealedAt != nil || current.Selection == nil ||
					*current.Selection != *prefetched.Selection {
					return model.MerchantOnboardingDraft{}, cerr.Conflict(model.ErrOnboardingDraftChanged)
				}

				current, err = draftsQ.Seal(ctx, snapshot, in.Auth.SubjectID, now)
				if cerr.IsCode(err, cerr.CodeConflict) {
					// The draft may have been sealed by a concurrent command.
					current, err = draftsQ.GetByID(ctx, owner, in.DraftID)
				}

				if err != nil {
					return model.MerchantOnboardingDraft{}, err
				}
			}

			if current.ID != in.DraftID || current.Revision != in.ExpectedRevision ||
				current.SealedAt == nil || current.Submission == nil || current.Submission.Merchant != owner {
				return model.MerchantOnboardingDraft{}, cerr.Conflict(model.ErrOnboardingDraftChanged)
			}

			err = u.profiles.EnsurePendingOnboardingProfile(ctx, tx, owner, displayName, now)
			if err != nil {
				return model.MerchantOnboardingDraft{}, fmt.Errorf("%s: ensure pending merchant profile: %w", op, err)
			}

			return current, nil
		},
	)
	return draft, err
}

// requireUnsealedRevision rejects stale intent before remote I/O. Repository
// writes still check the revision in the command transaction.
func (u *OnboardingDrafts) requireUnsealedRevision(
	ctx context.Context, auth permission.AuthContext, id model.MerchantOnboardingDraftID, revision int64,
) (model.MerchantOnboardingDraft, error) {
	draft, err := u.Read(ctx, auth, id)
	if err != nil {
		return model.MerchantOnboardingDraft{}, err
	}

	if draft.ID != id || draft.Revision != revision || draft.SealedAt != nil {
		return model.MerchantOnboardingDraft{}, cerr.Conflict(model.ErrOnboardingDraftChanged)
	}

	return draft, nil
}

func (u *OnboardingDrafts) observeChannel(
	ctx context.Context, owner model.ExternalMerchantID, id model.ExternalSalesChannelID,
) (model.SalesChannelSnapshot, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.observeChannel"

	ref, err := u.reference.GetSalesChannel(ctx, owner, id)
	if err != nil {
		return model.SalesChannelSnapshot{}, commercialReferenceError(err)
	}

	if ref.MerchantID != owner || ref.ID != id || ref.ObservedAt.After(u.clock.Now()) {
		return model.SalesChannelSnapshot{}, commercialReferenceError(fmt.Errorf("%s: mismatched channel facts: %w", op, merchant.ErrProtocolFailure))
	}

	snapshot, err := ref.BindingSnapshot()
	if err != nil {
		return model.SalesChannelSnapshot{}, commercialReferenceError(err)
	}

	if err := snapshot.ValidateBinding(owner, id); err != nil {
		return model.SalesChannelSnapshot{}, cerr.Conflict(err)
	}

	return snapshot, nil
}

func (u *OnboardingDrafts) observeRegistration(ctx context.Context, owner model.ExternalMerchantID) (model.InitialMerchantRegistrationFacts, string, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.observeRegistration"

	ref, err := u.reference.GetMerchant(ctx, owner)
	if err != nil {
		return model.InitialMerchantRegistrationFacts{}, "", commercialReferenceError(err)
	}

	if ref.MerchantID != owner || ref.AggregateVersion <= 0 || ref.ObservedAt.IsZero() ||
		ref.ObservedAt.After(u.clock.Now()) || !ref.CommercialStatus.IsValid() {
		return model.InitialMerchantRegistrationFacts{}, "", commercialReferenceError(fmt.Errorf("%s: invalid registration facts: %w", op, merchant.ErrProtocolFailure))
	}

	if ref.CommercialStatus != merchant.OperationalStatusActive {
		return model.InitialMerchantRegistrationFacts{}, "", cerr.Conflict(model.ErrOnboardingRegistrationIneligible)
	}

	facts := model.InitialMerchantRegistrationFacts{
		Owner: owner, MerchantVersion: ref.AggregateVersion, ObservedAt: ref.ObservedAt,
		HasPhysicalOutlet: ref.HasPhysicalOutlet,
	}
	if ref.MerchantType != nil && (*ref.MerchantType == merchant.IndividualMerchantType || *ref.MerchantType == merchant.LegalEntityMerchantType) {
		individual := *ref.MerchantType == merchant.IndividualMerchantType
		facts.Individual = &individual
	}

	if ref.BaseRegistration != nil && (*ref.BaseRegistration == merchant.CompletedBaseRegistration || *ref.BaseRegistration == merchant.NotCompletedBaseRegistration) {
		registered := *ref.BaseRegistration == merchant.CompletedBaseRegistration
		facts.BaseRegistered = &registered
	}

	return facts, strings.TrimSpace(ref.TradeName), nil
}
