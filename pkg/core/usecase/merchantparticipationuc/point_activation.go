package merchantparticipationuc

import (
	"context"
	"errors"
	"fmt"
	"slices"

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
	CommandID          uuid.UUID
	PointID            model.MerchantAcceptancePointID
	ExpectedRevision   int64
	Auth               permission.AuthContext
	ApplicationFence   repo.OnboardingApplicationFence
	ApplicationDraftID model.MerchantOnboardingDraftID
	SelectedPlans      []model.PointActivationPlanSelection
}

type AutoActivatePointOutput struct {
	PointID  model.MerchantAcceptancePointID     `json:"point_id"`
	Status   model.MerchantAcceptancePointStatus `json:"status"`
	Revision int64                               `json:"revision"`
}

type AutoActivatePointSources struct {
	Profiles          repo.MerchantProfile
	Points            repo.MerchantAcceptancePoint
	ReadSelectedPlans func(context.Context, repo.Tx, model.MerchantPointPaymentLinkScope, model.MerchantOnboardingDraftID) ([]model.PointActivationPlanSelection, error)
	LockEvidence      func(context.Context, repo.Tx, model.MerchantPointPaymentLinkScope, model.PointActivationPlanSelection) (agreementuc.PointActivationEvidence, error)
	RefreshLegal      func(context.Context, model.MerchantPointPaymentLinkScope, agreementuc.PointActivationEvidence) (agreementuc.PointActivationLegalObservation, error)
	RequireLegal      func(context.Context, repo.Tx, model.MerchantPointPaymentLinkScope, agreementuc.PointActivationEvidence, agreementuc.PointActivationLegalObservation) error
	ObserveProviders  func(context.Context, model.MerchantPointPaymentLinkScope, model.MerchantAcceptancePoint) (merchantadmission.PointActivationObservation, error)
	ReadMasterConsent func(context.Context, repo.Tx, model.AgreementID) (model.MerchantOnboardingConsent, error)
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

	return u.activatePoint(ctx, sources, in, owner, onboardingCommandActor{
		SubjectID: in.Auth.SubjectID, Tenant: in.Auth.TenantID, Context: in.Auth.ContextID,
	}, nil)
}

// onboardingCommandActor is audit provenance only. It carries no permissions.
type onboardingCommandActor struct {
	SubjectID model.SubjectID
	Tenant    model.TenantID
	Context   model.ContextID
}

// ResumeAcceptedPoint is internal continuation of the exact application.
// The actor is sourced from a committed Master consent, checked again under
// the same transaction fences as the selected Point's complete legal bundle.
func (u *OnboardingDrafts) ResumeAcceptedPoint(
	ctx context.Context,
	sources AutoActivatePointSources,
	in AutoActivatePointInput,
	owner model.ExternalMerchantID,
	consent model.MerchantOnboardingConsent,
) (AutoActivatePointOutput, error) {
	if owner.IsZero() || in.ApplicationFence == nil || in.ApplicationDraftID.IsZero() || sources.ReadMasterConsent == nil ||
		consent.CommandID == uuid.Nil || consent.Actor.IsZero() || consent.Tenant.IsZero() || consent.Context.IsZero() ||
		consent.MerchantProfileID.IsZero() || !consent.AcceptancePointID.IsZero() || !consent.MasterAgreementID.IsZero() {
		return AutoActivatePointOutput{}, cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	return u.activatePoint(ctx, sources, in, owner, onboardingCommandActor{
		SubjectID: consent.Actor, Tenant: consent.Tenant, Context: consent.Context,
	}, &consent)
}

func (u *OnboardingDrafts) activatePoint(
	ctx context.Context,
	sources AutoActivatePointSources,
	in AutoActivatePointInput,
	owner model.ExternalMerchantID,
	actor onboardingCommandActor,
	consent *model.MerchantOnboardingConsent,
) (AutoActivatePointOutput, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.activatePoint"

	if in.CommandID == uuid.Nil || in.PointID.IsZero() || in.ExpectedRevision < 0 {
		return AutoActivatePointOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: command, point and current lifecycle revision are required", op))
	}

	if (in.ApplicationFence == nil) != in.ApplicationDraftID.IsZero() {
		return AutoActivatePointOutput{}, cerr.Conflict(model.ErrOnboardingDraftChanged)
	}

	if sources.Profiles == nil || sources.Points == nil || sources.LockEvidence == nil || sources.ReadSelectedPlans == nil ||
		sources.RefreshLegal == nil || sources.RequireLegal == nil || sources.ObserveProviders == nil {
		return AutoActivatePointOutput{}, cerr.ServiceUnavailable(fmt.Errorf("%s: incomplete point activation components", op))
	}

	var (
		selections []model.PointActivationPlanSelection
		err        error
	)
	if len(in.SelectedPlans) > 0 {
		selections, err = model.CanonicalPointActivationPlans(in.SelectedPlans)
		if err != nil {
			return AutoActivatePointOutput{}, cerr.InvalidArgument(err)
		}
	}

	intent := struct {
		Merchant           model.ExternalMerchantID
		PointID            model.MerchantAcceptancePointID
		ExpectedRevision   int64
		Subject            model.SubjectID
		Tenant             model.TenantID
		Context            model.ContextID
		Plans              []model.PointActivationPlanSelection
		ApplicationDraftID model.MerchantOnboardingDraftID
	}{owner, in.PointID, in.ExpectedRevision, actor.SubjectID, actor.Tenant, actor.Context, selections, in.ApplicationDraftID}
	prior, found, err := commandreceipt.Read[AutoActivatePointOutput](
		ctx, u.pool, u.receipts, in.CommandID, autoActivatePointOperation, intent,
	)
	if err != nil || found {
		return prior, err
	}

	var scope model.MerchantPointPaymentLinkScope
	var local []agreementuc.PointActivationEvidence
	var actual []model.PointActivationPlanSelection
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
			local, actual, err = u.lockAutomaticPointBundle(ctx, tx, sources, scope, in, selections)
			if err != nil {
				return err
			}

			return verifyPointContinuationConsent(ctx, tx, sources, scope, local, consent)
		})
	})
	if err != nil {
		return AutoActivatePointOutput{}, fmt.Errorf("%s: inspect local readiness: %w", op, err)
	}

	observed, err := sources.ObserveProviders(ctx, scope, local[0].Point)
	if err != nil {
		return AutoActivatePointOutput{}, fmt.Errorf("%s: inspect provider readiness: %w", op, err)
	}

	legal := make([]agreementuc.PointActivationLegalObservation, len(local))
	merchantVersion, merchantObservedAt := observed.MerchantRevision()
	for index, plan := range local {
		legal[index], err = sources.RefreshLegal(ctx, scope, plan)
		if err != nil {
			return AutoActivatePointOutput{}, fmt.Errorf("%s: verify provider legal evidence: %w", op, err)
		}

		if merchantVersion <= 0 || merchantVersion != legal[index].MerchantVersion() ||
			observed.ContractingSubject().IsZero() || observed.ContractingSubject() != legal[index].ContractingSubject() {
			return AutoActivatePointOutput{}, cerr.Conflict(fmt.Errorf("%s: merchant versions or contracting party changed between checks", op))
		}
	}

	out, _, err := commandreceipt.RunInPool(
		ctx,
		u.pool,
		u.receipts,
		in.CommandID,
		autoActivatePointOperation,
		intent,
		func(ctx context.Context, tx repo.Tx) (AutoActivatePointOutput, error) {
			current, _, err := u.lockAutomaticPointBundle(ctx, tx, sources, scope, in, actual)
			if err != nil {
				return AutoActivatePointOutput{}, err
			}

			if err := verifyPointContinuationConsent(ctx, tx, sources, scope, current, consent); err != nil {
				return AutoActivatePointOutput{}, err
			}

			if in.ApplicationFence != nil {
				if err := in.ApplicationFence(ctx, tx); err != nil {
					return AutoActivatePointOutput{}, err
				}
			}
			proofs := make([]model.PointActivationPlanEvidence, 0, len(current))
			for index, plan := range current {
				baseline := local[index]
				if plan.Point.ChannelSuspensionGeneration != baseline.Point.ChannelSuspensionGeneration || plan.Master != baseline.Master || plan.Annex != baseline.Annex || plan.Legal != baseline.Legal ||
					plan.PlanVersionID != baseline.PlanVersionID || plan.ApprovalRevision != baseline.ApprovalRevision ||
					plan.AcceptedPurchaseLimits != baseline.AcceptedPurchaseLimits || plan.CurrentPurchaseLimits != baseline.CurrentPurchaseLimits ||
					plan.CommissionPolicy != baseline.CommissionPolicy || plan.SettlementPolicy != baseline.SettlementPolicy {
					return AutoActivatePointOutput{}, cerr.Conflict(fmt.Errorf("%s: approved commercial terms changed", op))
				}

				if err := sources.RequireLegal(ctx, tx, scope, plan, legal[index]); err != nil {
					return AutoActivatePointOutput{}, err
				}

				proofs = append(proofs, model.PointActivationPlanEvidence{
					PointActivationPlanSelection: actual[index],
					Annex:                        plan.Annex, AnnexConsentCommandID: plan.Legal.AnnexConsentCommandID,
					ApprovalRevision:       plan.ApprovalRevision,
					AcceptedPurchaseLimits: plan.AcceptedPurchaseLimits, CurrentPurchaseLimits: plan.CurrentPurchaseLimits,
					CommissionPolicy: plan.CommissionPolicy, SettlementPolicy: plan.SettlementPolicy,
				})
			}

			selected := current[0]
			now := u.clock.Now().UTC()
			if err := observed.ValidateFor(scope, selected.Point, now); err != nil {
				return AutoActivatePointOutput{}, err
			}

			event, err := selected.Point.NewActivation(model.PointActivationEvidence{
				Plans: proofs, Master: selected.Master,
				ChannelSuspensionGeneration: selected.Point.ChannelSuspensionGeneration,
				MasterConsentCommandID:      selected.Legal.MasterConsentCommandID,

				Channel: observed.Channel(), SettlementDestination: observed.Destination(),
				MerchantReferenceVersion: merchantVersion, MerchantObservedAt: merchantObservedAt,
			}, actor.SubjectID, in.CommandID, now)
			if err != nil {
				return AutoActivatePointOutput{}, cerr.Conflict(err)
			}

			err = u.recordPointDecision(
				ctx,
				tx,
				&event,
				model.SystemDecisionActorType,
				actor,
				"",
				"",
				nil,
			)
			if err != nil {
				return AutoActivatePointOutput{}, err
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

// verifyPointContinuationConsent checks the exact durable Master receipt;
// manual HTTP activation already uses the real authenticated actor instead.
func verifyPointContinuationConsent(
	ctx context.Context,
	tx repo.Tx,
	sources AutoActivatePointSources,
	scope model.MerchantPointPaymentLinkScope,
	bundle []agreementuc.PointActivationEvidence,
	expected *model.MerchantOnboardingConsent,
) error {
	if expected == nil {
		return nil
	}

	if len(bundle) == 0 || scope.MerchantProfileID != expected.MerchantProfileID ||
		bundle[0].Master != expected.Agreement || bundle[0].Legal.MasterConsentCommandID != expected.CommandID {
		return cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	current, err := sources.ReadMasterConsent(ctx, tx, expected.Agreement.ID)
	if err != nil {
		return err
	}

	if current.CommandID != expected.CommandID || current.Agreement != expected.Agreement ||
		current.MerchantProfileID != scope.MerchantProfileID || !current.AcceptancePointID.IsZero() ||
		!current.MasterAgreementID.IsZero() || current.Actor != expected.Actor || current.Tenant != expected.Tenant ||
		current.Context != expected.Context || !current.AcknowledgedAt.Equal(expected.AcknowledgedAt) {
		return cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	return nil
}

func (u *OnboardingDrafts) lockAutomaticPointBundle(
	ctx context.Context,
	tx repo.Tx,
	sources AutoActivatePointSources,
	scope model.MerchantPointPaymentLinkScope,
	in AutoActivatePointInput,
	selections []model.PointActivationPlanSelection,
) ([]agreementuc.PointActivationEvidence, []model.PointActivationPlanSelection, error) {
	profilesQ := sources.Profiles.Tx(tx)
	profile, err := profilesQ.LockByID(ctx, scope.MerchantProfileID)
	if err != nil {
		return nil, nil, err
	}

	if profile.ExternalMerchantID != scope.ExternalMerchantID {
		return nil, nil, cerr.ResourceNotFound(model.ErrInvalidAcceptancePointTransition)
	}

	pointsQ := sources.Points.Tx(tx)
	point, err := pointsQ.GetByID(ctx, scope.MerchantProfileID, scope.AcceptancePointID)
	if err != nil {
		return nil, nil, err
	}

	draftsQ := u.drafts.Tx(tx)
	var draft model.MerchantOnboardingDraft
	if in.ApplicationDraftID.IsZero() {
		draft, err = draftsQ.GetSealedByChannel(ctx, scope.ExternalMerchantID, point.SalesChannel.ID, point.SalesChannel.DestinationRevision)
	} else {
		draft, err = draftsQ.GetByID(ctx, scope.ExternalMerchantID, in.ApplicationDraftID)
	}
	if err != nil {
		return nil, nil, err
	}

	current, err := sources.ReadSelectedPlans(ctx, tx, scope, draft.ID)
	if err != nil {
		return nil, nil, err
	}

	current, err = model.CanonicalPointActivationPlans(current)
	if err != nil || (len(selections) != 0 && !slices.Equal(selections, current)) {
		return nil, nil, cerr.Conflict(model.ErrPointTermsNotCovered)
	}

	out := make([]agreementuc.PointActivationEvidence, 0, len(current))
	for _, selection := range current {
		current, err := u.lockAutomaticPointEvidence(
			ctx,
			tx,
			sources,
			scope,
			in.ExpectedRevision,
			in.ApplicationFence == nil,
			draft,
			selection,
		)
		if err != nil {
			return nil, nil, err
		}

		if current.PlanVersionID != selection.PlanVersionID ||
			(len(out) > 0 && (out[0].Master != current.Master ||
				out[0].Legal.MasterConsentCommandID != current.Legal.MasterConsentCommandID)) {
			return nil, nil, cerr.Conflict(agreementuc.ErrPointCheckoutLegalEvidenceRequired)
		}

		out = append(out, current)
	}

	return out, current, nil
}

func (u *OnboardingDrafts) lockAutomaticPointEvidence(
	ctx context.Context,
	tx repo.Tx,
	sources AutoActivatePointSources,
	scope model.MerchantPointPaymentLinkScope,
	expectedRevision int64,
	checkBoundReview bool,
	draft model.MerchantOnboardingDraft,
	selection model.PointActivationPlanSelection,
) (agreementuc.PointActivationEvidence, error) {
	pointsQ := sources.Points.Tx(tx)
	if _, err := pointsQ.GetByID(ctx, scope.MerchantProfileID, scope.AcceptancePointID); err != nil {
		return agreementuc.PointActivationEvidence{}, err
	}

	local, err := sources.LockEvidence(ctx, tx, scope, selection)
	if err != nil {
		if errors.Is(err, agreementuc.ErrPointCheckoutLegalEvidenceRequired) || errors.Is(err, model.ErrPointTermsNotCovered) {
			return agreementuc.PointActivationEvidence{}, cerr.Conflict(err)
		}

		return agreementuc.PointActivationEvidence{}, err
	}

	if local.Point.LifecycleRevision != expectedRevision {
		return agreementuc.PointActivationEvidence{}, cerr.Conflict(model.ErrInvalidAcceptancePointTransition)
	}

	attached := draft.Submission
	point := local.Point
	if draft.ExternalMerchant != scope.ExternalMerchantID || draft.SealedAt == nil || attached == nil ||
		draft.ID != attached.DraftID || draft.Revision != attached.Revision || attached.Merchant != draft.ExternalMerchant ||
		attached.Channel.ID != point.SalesChannel.ID || attached.Channel.Kind != point.SalesChannel.Kind ||
		attached.Channel.DestinationRevision != point.SalesChannel.DestinationRevision {
		return agreementuc.PointActivationEvidence{}, cerr.Conflict(model.ErrOnboardingDraftChanged)
	}

	// The existing direct Point activation API has no application ID. Its
	// channel lookup requires one unambiguous seal, never the latest seal.
	// An orchestrated request supplies its explicit application fence instead.
	if checkBoundReview {
		draftsQ := u.drafts.Tx(tx)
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
