package merchantparticipationuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

const autoActivatePointOperation = "merchant.onboarding.auto_activate_point.v1"

// AutoActivatePointInput is scoped by the caller's verified Merchant workspace,
// not a merchant ID in a request body. Revision zero is an untransitioned point.
type AutoActivatePointInput struct {
	CommandID        uuid.UUID
	PointID          model.MerchantAcceptancePointID
	ExpectedRevision int64
	Auth             permission.AuthContext
	ApplicationFence repo.OnboardingApplicationFence
}

type AutoActivatePointOutput struct {
	PointID  model.MerchantAcceptancePointID     `json:"point_id"`
	Status   model.MerchantAcceptancePointStatus `json:"status"`
	Revision int64                               `json:"revision"`
}

type AutoActivatePointSources struct {
	Profiles         repo.MerchantProfile
	Points           repo.MerchantAcceptancePoint
	LockEvidence     func(context.Context, repo.Tx, model.MerchantPointPaymentLinkScope) (agreementuc.PointActivationEvidence, error)
	RefreshLegal     func(context.Context, model.MerchantPointPaymentLinkScope, agreementuc.PointActivationEvidence) (agreementuc.PointActivationLegalObservation, error)
	RequireLegal     func(context.Context, repo.Tx, model.MerchantPointPaymentLinkScope, agreementuc.PointActivationEvidence, agreementuc.PointActivationLegalObservation) error
	ObserveProviders func(context.Context, model.MerchantPointPaymentLinkScope, model.MerchantAcceptancePoint) (merchantadmission.PointActivationObservation, error)
}

// AutoActivatePoint records only an exact Point transition after all independent
// legal and commercial approvals. It never writes the Merchant profile, opens
// an Outlet, issues a link or performs a financial operation.
func (u *OnboardingDrafts) AutoActivatePoint(
	ctx context.Context,
	sources AutoActivatePointSources,
	in AutoActivatePointInput,
) (AutoActivatePointOutput, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.AutoActivatePoint"

	owner, err := wizardMerchantFromAuth(ctx, op, in.Auth, permission.MerchantParticipationsSubmitMerchant)
	if err != nil {
		return AutoActivatePointOutput{}, err
	}

	if in.Auth.TenantID.IsZero() || in.Auth.ContextID.IsZero() {
		return AutoActivatePointOutput{}, cerr.Forbidden(fmt.Errorf("%s: scoped merchant authentication is required", op))
	}

	if in.CommandID == uuid.Nil || in.PointID.IsZero() || in.ExpectedRevision < 0 {
		return AutoActivatePointOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: command, point and current lifecycle revision are required", op))
	}

	if sources.Profiles == nil || sources.Points == nil || sources.LockEvidence == nil ||
		sources.RefreshLegal == nil || sources.RequireLegal == nil || sources.ObserveProviders == nil {
		return AutoActivatePointOutput{}, cerr.ServiceUnavailable(fmt.Errorf("%s: incomplete point activation components", op))
	}

	intent := struct {
		Merchant         model.ExternalMerchantID
		PointID          model.MerchantAcceptancePointID
		ExpectedRevision int64
		Subject          model.SubjectID
		Tenant           model.TenantID
		Context          model.ContextID
	}{owner, in.PointID, in.ExpectedRevision, in.Auth.SubjectID, in.Auth.TenantID, in.Auth.ContextID}
	prior, found, err := commandreceipt.Read[AutoActivatePointOutput](
		ctx, u.pool, u.receipts, in.CommandID, autoActivatePointOperation, intent,
	)
	if err != nil || found {
		return prior, err
	}

	var scope model.MerchantPointPaymentLinkScope
	var local agreementuc.PointActivationEvidence
	err = u.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			profilesQ := sources.Profiles.Tx(tx)
			profile, err := profilesQ.LockByMerchantID(ctx, owner)
			if err != nil {
				return err
			}

			scope = model.MerchantPointPaymentLinkScope{
				MerchantProfileID: profile.ID, ExternalMerchantID: owner, AcceptancePointID: in.PointID,
			}
			local, err = u.lockAutomaticPointEvidence(ctx, tx, sources, scope, in.ExpectedRevision, in.ApplicationFence == nil)
			return err
		})
	})
	if err != nil {
		return AutoActivatePointOutput{}, fmt.Errorf("%s: inspect local readiness: %w", op, err)
	}

	observed, err := sources.ObserveProviders(ctx, scope, local.Point)
	if err != nil {
		return AutoActivatePointOutput{}, fmt.Errorf("%s: inspect provider readiness: %w", op, err)
	}

	legal, err := sources.RefreshLegal(ctx, scope, local)
	if err != nil {
		return AutoActivatePointOutput{}, fmt.Errorf("%s: verify provider legal evidence: %w", op, err)
	}

	merchantVersion, merchantObservedAt := observed.MerchantRevision()
	if merchantVersion <= 0 || merchantVersion != legal.MerchantVersion() ||
		observed.ContractingSubject().IsZero() || observed.ContractingSubject() != legal.ContractingSubject() {
		return AutoActivatePointOutput{}, cerr.Conflict(fmt.Errorf("%s: merchant versions or contracting party changed between checks", op))
	}

	out, _, err := commandreceipt.RunInPool(
		ctx,
		u.pool,
		u.receipts,
		in.CommandID,
		autoActivatePointOperation,
		intent,
		func(ctx context.Context, tx repo.Tx) (AutoActivatePointOutput, error) {
			current, err := u.lockAutomaticPointEvidence(ctx, tx, sources, scope, in.ExpectedRevision, in.ApplicationFence == nil)
			if err != nil {
				return AutoActivatePointOutput{}, err
			}

			if in.ApplicationFence != nil {
				if err := in.ApplicationFence(ctx, tx); err != nil {
					return AutoActivatePointOutput{}, err
				}
			}
			if current.PlanVersionID != local.PlanVersionID || current.ApprovalRevision != local.ApprovalRevision ||
				current.CommissionPolicy != local.CommissionPolicy || current.SettlementPolicy != local.SettlementPolicy {
				return AutoActivatePointOutput{}, cerr.Conflict(fmt.Errorf("%s: approved commercial terms changed", op))
			}

			if err := sources.RequireLegal(ctx, tx, scope, current, legal); err != nil {
				return AutoActivatePointOutput{}, err
			}

			now := u.clock.Now().UTC()
			if err := observed.ValidateFor(scope, current.Point, now); err != nil {
				return AutoActivatePointOutput{}, err
			}

			event, err := current.Point.NewActivation(model.PointActivationEvidence{
				Master: current.Master, Annex: current.Annex,
				MasterConsentCommandID: current.Legal.MasterConsentCommandID, AnnexConsentCommandID: current.Legal.AnnexConsentCommandID,
				PlanVersionID: current.PlanVersionID, ApprovalRevision: current.ApprovalRevision,
				Channel: observed.Channel(), SettlementDestination: observed.Destination(),
				MerchantReferenceVersion: merchantVersion, MerchantObservedAt: merchantObservedAt,
				CommissionPolicy: current.CommissionPolicy, SettlementPolicy: current.SettlementPolicy,
			}, in.Auth.SubjectID, in.CommandID, now)
			if err != nil {
				return AutoActivatePointOutput{}, cerr.Conflict(err)
			}

			pointsQ := sources.Points.Tx(tx)
			if err := pointsQ.RecordTransition(ctx, event); err != nil {
				return AutoActivatePointOutput{}, err
			}

			return AutoActivatePointOutput{PointID: event.PointID, Status: event.To, Revision: event.Revision}, nil
		},
	)

	return out, err
}

func (u *OnboardingDrafts) lockAutomaticPointEvidence(
	ctx context.Context,
	tx repo.Tx,
	sources AutoActivatePointSources,
	scope model.MerchantPointPaymentLinkScope,
	expectedRevision int64,
	checkBoundReview bool,
) (agreementuc.PointActivationEvidence, error) {
	pointsQ := sources.Points.Tx(tx)
	if _, err := pointsQ.GetByID(ctx, scope.MerchantProfileID, scope.AcceptancePointID); err != nil {
		return agreementuc.PointActivationEvidence{}, err
	}

	local, err := sources.LockEvidence(ctx, tx, scope)
	if err != nil {
		if errors.Is(err, agreementuc.ErrPointCheckoutLegalEvidenceRequired) || errors.Is(err, model.ErrPointTermsNotCovered) {
			return agreementuc.PointActivationEvidence{}, cerr.Conflict(err)
		}

		return agreementuc.PointActivationEvidence{}, err
	}

	if local.Point.LifecycleRevision != expectedRevision {
		return agreementuc.PointActivationEvidence{}, cerr.Conflict(model.ErrInvalidAcceptancePointTransition)
	}

	draftsQ := u.drafts.Tx(tx)
	draft, err := draftsQ.GetSealedByChannel(
		ctx,
		scope.ExternalMerchantID,
		local.Point.SalesChannel.ID,
		local.Point.SalesChannel.DestinationRevision,
	)
	if err != nil {
		return agreementuc.PointActivationEvidence{}, err
	}

	attached := draft.Submission
	point := local.Point
	if draft.ExternalMerchant != scope.ExternalMerchantID || draft.SealedAt == nil || attached == nil ||
		draft.ID != attached.DraftID || draft.Revision != attached.Revision || attached.Merchant != draft.ExternalMerchant ||
		attached.Channel.ID != point.SalesChannel.ID || attached.Channel.Kind != point.SalesChannel.Kind ||
		attached.Channel.DestinationRevision != point.SalesChannel.DestinationRevision {
		return agreementuc.PointActivationEvidence{}, cerr.Conflict(model.ErrOnboardingDraftChanged)
	}

	// The existing direct Point activation API has no application ID. Use the
	// exact current sealed channel binding as its review scope. An orchestrated
	// request supplies its explicit application fence instead.
	if checkBoundReview {
		review, err := draftsQ.LatestReview(ctx, scope.ExternalMerchantID, draft.ID)
		if err != nil && !cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return agreementuc.PointActivationEvidence{}, err
		}
		if err == nil && review.Status.BlocksAdvance() {
			return agreementuc.PointActivationEvidence{}, cerr.Conflict(model.ErrInvalidOnboardingReview)
		}
	}
	return local, nil
}
