package merchantparticipationuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	bindOnboardingPointOperation          = "merchant.onboarding.bind_point.v1"
	automaticBindOnboardingPointOperation = "merchant.onboarding.auto_bind_point.v1"
)

// BindOnboardingPointInput identifies a sealed draft and its owner. The
// selected channel and destination come only from Merchant and the stored seal.
type BindOnboardingPointInput struct {
	CommandID     uuid.UUID
	MerchantID    model.ExternalMerchantID
	DraftID       model.MerchantOnboardingDraftID
	DraftRevision int64
}

// BindSealedPoint records a pending point on an existing BNPL Merchant profile.
// It does not create an Outlet, approve a plan, activate the point or authorize
// a sale. The Merchant fence orders it with other point lifecycle writes.
func (u *OnboardingDrafts) BindSealedPoint(
	ctx context.Context,
	profiles repo.MerchantProfile,
	points repo.MerchantAcceptancePoint,
	in BindOnboardingPointInput,
) (model.MerchantAcceptancePoint, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.BindSealedPoint"

	auth, ok := permission.FromContext(ctx)
	if !ok || auth.SubjectID.IsZero() {
		return model.MerchantAcceptancePoint{}, cerr.Unauthorized(fmt.Errorf("%s: authenticated administrator is required", op))
	}

	if auth.TenantID.IsZero() || auth.ContextID.IsZero() ||
		!auth.HasAnyPermission(permission.MerchantParticipationsManageAny) {
		return model.MerchantAcceptancePoint{}, cerr.Forbidden(fmt.Errorf("%s: authorized administrator scope is required", op))
	}

	return u.bindSealedPoint(ctx, profiles, points, in, onboardingCommandActor{SubjectID: auth.SubjectID, Tenant: auth.TenantID, Context: auth.ContextID}, nil, nil)
}

// bindSealedPoint shares the same provider observation, immutable seal, and
// Merchant fence. An automatic binding additionally requires governing Master
// evidence inside that fence and may reuse an existing exact binding.
func (u *OnboardingDrafts) bindSealedPoint(
	ctx context.Context,
	profiles repo.MerchantProfile,
	points repo.MerchantAcceptancePoint,
	in BindOnboardingPointInput,
	auth onboardingCommandActor,
	requireMaster func(context.Context, repo.Tx, model.MerchantProfileID) error,
	fence repo.OnboardingApplicationFence,
) (model.MerchantAcceptancePoint, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.bindSealedPoint"
	operation := bindOnboardingPointOperation
	if requireMaster != nil {
		operation = automaticBindOnboardingPointOperation
	}

	if in.CommandID == uuid.Nil || in.MerchantID.IsZero() || in.DraftID.IsZero() || in.DraftRevision < 1 {
		return model.MerchantAcceptancePoint{}, cerr.InvalidArgument(model.ErrInvalidOnboardingDraft)
	}

	if profiles == nil || points == nil {
		return model.MerchantAcceptancePoint{}, fmt.Errorf("%s: Merchant profiles and points are required", op)
	}

	intent := struct {
		Input   BindOnboardingPointInput
		Subject model.SubjectID
		Tenant  model.TenantID
		Context model.ContextID
	}{in, auth.SubjectID, auth.Tenant, auth.Context}
	prior, found, err := commandreceipt.Read[model.MerchantAcceptancePoint](
		ctx, u.pool, u.receipts, in.CommandID, operation, intent,
	)
	if err != nil || found {
		return prior, err
	}

	var seal model.MerchantOnboardingSubmissionSnapshot
	err = u.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		q := u.drafts.Conn(conn)
		draft, err := q.GetByID(ctx, in.MerchantID, in.DraftID)
		if err != nil {
			return err
		}

		seal, err = onboardingPointSeal(draft, in)
		return err
	})
	if err != nil {
		return model.MerchantAcceptancePoint{}, err
	}

	channel, err := u.observeChannel(ctx, in.MerchantID, seal.Channel.ID)
	if err != nil {
		return model.MerchantAcceptancePoint{}, err
	}

	if channel.ObservedAt.Before(seal.Channel.ObservedAt) ||
		channel.Kind != seal.Channel.Kind || channel.DestinationRevision != seal.Channel.DestinationRevision {
		return model.MerchantAcceptancePoint{}, cerr.Conflict(model.ErrOnboardingDraftChanged)
	}

	point, _, err := commandreceipt.RunInPool(
		ctx,
		u.pool,
		u.receipts,
		in.CommandID,
		operation,
		intent,
		func(ctx context.Context, tx repo.Tx) (model.MerchantAcceptancePoint, error) {
			profilesQ := profiles.Tx(tx)
			profile, err := profilesQ.LockByMerchantID(ctx, in.MerchantID)
			if err != nil {
				return model.MerchantAcceptancePoint{}, err
			}

			if !profile.Status.IsValid() || profile.Status.IsTerminal() ||
				profile.Status == model.SuspendedMerchantStatus || profile.Status == model.DeactivatedMerchantStatus {
				return model.MerchantAcceptancePoint{}, cerr.Conflict(fmt.Errorf("%s: Merchant profile is not available for onboarding", op))
			}

			draftsQ := u.drafts.Tx(tx)
			draft, err := draftsQ.GetByID(ctx, in.MerchantID, in.DraftID)
			if err != nil {
				return model.MerchantAcceptancePoint{}, err
			}

			current, err := onboardingPointSeal(draft, in)
			if err != nil {
				return model.MerchantAcceptancePoint{}, err
			}

			if current != seal {
				return model.MerchantAcceptancePoint{}, cerr.Conflict(model.ErrOnboardingDraftChanged)
			}

			if fence != nil {
				if err := fence(ctx, tx); err != nil {
					return model.MerchantAcceptancePoint{}, err
				}
			}
			pointsQ := points.Tx(tx)
			if requireMaster != nil {
				if err := requireMaster(ctx, tx, profile.ID); err != nil {
					return model.MerchantAcceptancePoint{}, err
				}
				existing, err := pointsQ.GetByChannel(ctx, profile.ID, channel.ID, channel.DestinationRevision)
				if err == nil {
					if existing.ChannelSuspended {
						return model.MerchantAcceptancePoint{}, cerr.Conflict(model.ErrAdministrativePointSuspension)
					}

					if err := existing.ValidateCurrentSalesChannel(channel); err != nil {
						return model.MerchantAcceptancePoint{}, cerr.Conflict(err)
					}
					return existing, nil
				}
				if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
					return model.MerchantAcceptancePoint{}, err
				}
			}

			candidate, err := model.NewMerchantAcceptancePoint(model.MerchantAcceptancePointID(uuid.New()), profile, channel.ID, channel)
			if err != nil {
				return model.MerchantAcceptancePoint{}, cerr.Conflict(err)
			}

			return pointsQ.Insert(ctx, candidate)
		},
	)
	return point, err
}

func onboardingPointSeal(draft model.MerchantOnboardingDraft, in BindOnboardingPointInput) (model.MerchantOnboardingSubmissionSnapshot, error) {
	seal := draft.Submission
	if draft.ID != in.DraftID || draft.ExternalMerchant != in.MerchantID || draft.Revision != in.DraftRevision ||
		draft.SealedAt == nil || draft.SealedAt.IsZero() || draft.Selection == nil || seal == nil ||
		seal.Schema != model.MerchantOnboardingSubmissionSchema || seal.DraftID != draft.ID ||
		seal.Merchant != draft.ExternalMerchant || seal.Revision != draft.Revision ||
		seal.MerchantVersion <= 0 || seal.MerchantObservedAt.IsZero() ||
		seal.MerchantObservedAt.After(*draft.SealedAt) || seal.Channel.ObservedAt.After(*draft.SealedAt) ||
		seal.Channel.ValidateBinding(in.MerchantID, draft.Selection.ID) != nil ||
		seal.Channel.Kind != draft.Selection.Kind || seal.Channel.DestinationRevision != draft.Selection.DestinationRevision {
		return model.MerchantOnboardingSubmissionSnapshot{}, cerr.Conflict(model.ErrOnboardingDraftChanged)
	}

	return *seal, nil
}
