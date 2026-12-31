package agreementuc

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

const pointAnnexDraftOperation = "agreement.point_annex.reserve_draft.v1"

type pointAnnexDraftSnapshot struct {
	model.MerchantAgreementTerms
	ApprovalRevision int64 `json:"point_approval_revision"`
}

// PointAnnexPolicies evaluates only the exact point-scoped commercial policies
// and holds their revision fences until the transaction finishes.
type PointAnnexPolicies interface {
	policymanagementuc.PointCommercialPolicies
}

type PointAnnexDraftSources struct {
	Points   repo.MerchantAcceptancePoint
	Plans    repo.FinancingPlan
	Policies PointAnnexPolicies
}

type ReservePointAnnexDraftInput struct {
	CommandID        uuid.UUID
	Scope            model.PointEligibilityScope
	MasterID         model.AgreementID
	ExpectedApproval int64
	TemplateCode     string
	// PredecessorID explicitly replaces the governing Annex for this same plan.
	PredecessorID *model.AgreementID `json:"PredecessorID,omitempty"`
	// Internal onboarding orchestration may identify the exact initiating
	// application; the public admin request remains Point-scoped.
	originDraftID       model.MerchantOnboardingDraftID
	originDraftRevision int64
}

type ReservePointAnnexDraftOutput struct {
	ID       model.AgreementID
	Replayed bool
}

// ReservePointAnnexDraft stores non-governing terms from fenced BNPL evidence.
// Drafting neither issues a PDF nor substitutes for live legal revalidation
// and separate acceptance/activation at issuance.
func (uc *UseCase) ReservePointAnnexDraft(
	ctx context.Context,
	sources PointAnnexDraftSources,
	in ReservePointAnnexDraftInput,
) (ReservePointAnnexDraftOutput, error) {
	const op = "agreementuc.UseCase.ReservePointAnnexDraft"

	auth, ok := permission.FromContext(ctx)
	if !ok || auth.SubjectID.IsZero() {
		return ReservePointAnnexDraftOutput{}, cerr.Unauthorized(fmt.Errorf("%s: administrator identity required", op))
	}

	if auth.TenantID.IsZero() || auth.ContextID.IsZero() || !auth.HasAnyPermission(permission.AgreementsManageAny) {
		return ReservePointAnnexDraftOutput{}, cerr.Forbidden(fmt.Errorf("%s: scoped agreement management is required", op))
	}

	in.TemplateCode = strings.TrimSpace(in.TemplateCode)
	if in.CommandID == uuid.Nil || in.Scope.MerchantProfileID.IsZero() || in.Scope.AcceptancePointID.IsZero() ||
		in.Scope.PlanID.IsZero() || in.Scope.PlanVersionID.IsZero() || in.MasterID.IsZero() ||
		in.ExpectedApproval < 1 || in.TemplateCode == "" {
		return ReservePointAnnexDraftOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: exact scope, approval revision, master and template are required", op))
	}

	if sources.Points == nil || sources.Plans == nil || sources.Policies == nil {
		return ReservePointAnnexDraftOutput{}, cerr.InternalError(fmt.Errorf("%s: point, plan and policy sources are required", op))
	}

	intent := struct {
		Input   ReservePointAnnexDraftInput
		Actor   model.SubjectID
		Tenant  model.TenantID
		Context model.ContextID
	}{in, auth.SubjectID, auth.TenantID, auth.ContextID}
	out, replayed, err := commandreceipt.RunInPool(
		ctx,
		uc.pool,
		uc.commandReceipts,
		in.CommandID,
		pointAnnexDraftOperation,
		intent,
		func(ctx context.Context, tx repo.Tx) (ReservePointAnnexDraftOutput, error) {
			draft, err := uc.reservePointAnnexDraft(ctx, tx, sources, in, auth.SubjectID)
			return ReservePointAnnexDraftOutput{ID: draft.ID}, err
		},
	)
	out.Replayed = replayed
	return out, err
}

func (uc *UseCase) reservePointAnnexDraft(
	ctx context.Context,
	tx repo.Tx,
	sources PointAnnexDraftSources,
	in ReservePointAnnexDraftInput,
	actor model.SubjectID,
) (model.Agreement, error) {
	const op = "agreementuc.UseCase.reservePointAnnexDraft"

	q := uc.agreements.Tx(tx)
	profileQ := uc.merchantProfiles.Tx(tx)
	profile, err := profileQ.LockByID(ctx, in.Scope.MerchantProfileID)
	if err != nil {
		return model.Agreement{}, err
	}

	if !profile.Status.IsValid() || profile.Status.IsTerminal() ||
		profile.Status == model.SuspendedMerchantStatus || profile.Status == model.DeactivatedMerchantStatus {
		return model.Agreement{}, cerr.Conflict(model.ErrPointTermsNotCovered)
	}

	pointQ := sources.Points.Tx(tx)
	point, err := pointQ.GetByID(ctx, profile.ID, in.Scope.AcceptancePointID)
	if err != nil {
		return model.Agreement{}, err
	}

	knownMaster, err := q.GetByID(ctx, in.MasterID)
	if err != nil {
		return model.Agreement{}, err
	}

	if knownMaster.MerchantProfileID == nil || *knownMaster.MerchantProfileID != profile.ID ||
		knownMaster.AgreementType != model.MerchantMasterAgreementType {
		return model.Agreement{}, cerr.ResourceNotFound(model.ErrPointTermsNotCovered)
	}

	master, err := q.LockByID(ctx, in.MasterID)
	if err != nil {
		return model.Agreement{}, err
	}

	draft := model.Agreement{
		AgreementType: model.AcceptancePointCommercialAnnexAgreementType, PartyType: model.MerchantAgreementPartyType,
		MerchantProfileID: &profile.ID, AcceptancePointID: &point.ID, MasterAgreementID: &master.ID,
		AnnexPlanID: &in.Scope.PlanID, AnnexPlanVersionID: &in.Scope.PlanVersionID,
		Status: model.DraftAgreementStatus, ChangeKind: model.InitialAgreementChange,
	}
	if in.PredecessorID != nil {
		draft.ChangeKind = model.ReplacementAgreementChange
		draft.PredecessorID = in.PredecessorID
	}

	now := uc.clock.Now().UTC()
	if err := draft.ValidateAnnexAuthorityAt(point, master, now); err != nil {
		return model.Agreement{}, cerr.Conflict(err)
	}

	var parties model.AgreementPartySnapshot
	if json.Unmarshal(master.PartySnapshot, &parties) != nil || parties.Validate() != nil {
		return model.Agreement{}, cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	legal := parties.Counterparty.MerchantLegal
	if legal == nil || legal.MerchantID != profile.ExternalMerchantID ||
		legal.VerifiedAt.After(now) || (legal.ValidUntil != nil && !now.Before(*legal.ValidUntil)) {
		return model.Agreement{}, cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	if _, err := governingPredecessor(ctx, q, draft); err != nil {
		return model.Agreement{}, err
	}

	terms, err := pointAnnexDraftTerms(ctx, tx, sources, pointQ, in, draft, point, master, now)
	if err != nil {
		return model.Agreement{}, err
	}

	snapshot, err := json.Marshal(terms)
	if err != nil {
		return model.Agreement{}, fmt.Errorf("%s: encode terms: %w", op, err)
	}

	template, err := q.GetTemplateByCode(ctx, in.TemplateCode)
	if err != nil {
		return model.Agreement{}, err
	}

	template, err = q.LockTemplateByID(ctx, template.ID)
	if err != nil {
		return model.Agreement{}, err
	}

	if template.Status != model.ActiveAgreementTemplateStatus || template.CurrentVersion < 1 || template.AgreementType != draft.AgreementType {
		return model.Agreement{}, cerr.Conflict(fmt.Errorf("%s: an active point Annex template is required", op))
	}

	version, err := q.GetTemplateVersion(ctx, template.ID, template.CurrentVersion)
	if err != nil {
		return model.Agreement{}, err
	}

	if !version.IsPublished() {
		return model.Agreement{}, cerr.Conflict(fmt.Errorf("%s: Annex template is not published", op))
	}

	now = uc.clock.Now().UTC()
	if err := draft.ValidateAnnexAuthorityAt(point, master, now); err != nil {
		return model.Agreement{}, cerr.Conflict(err)
	}

	if legal.ValidUntil != nil && !now.Before(*legal.ValidUntil) {
		return model.Agreement{}, cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	var originID *model.MerchantOnboardingDraftID
	var originRevision *int64
	if !in.originDraftID.IsZero() {
		originID = &in.originDraftID
		originRevision = &in.originDraftRevision
	}

	return q.Create(ctx, repo.CreateAgreementParams{
		OnboardingOriginDraftID: originID, OnboardingOriginDraftRevision: originRevision,
		AgreementType: draft.AgreementType, PartyType: draft.PartyType, Status: draft.Status, ChangeKind: draft.ChangeKind, PredecessorID: draft.PredecessorID,
		AcceptancePointID: draft.AcceptancePointID, MasterAgreementID: draft.MasterAgreementID, MerchantProfileID: draft.MerchantProfileID,
		AnnexPlanID: draft.AnnexPlanID, AnnexPlanVersionID: draft.AnnexPlanVersionID,
		TemplateID: template.ID, TemplateVersion: version.Version,
		PartySnapshot: master.PartySnapshot, TermsSnapshot: snapshot, RequiredAcceptanceCount: 1, CreatedBy: actor, CreatedAt: now,
		GuaranteedLimitCurrency: terms.Currency,
	})
}

func pointAnnexDraftTerms(
	ctx context.Context,
	tx repo.Tx,
	sources PointAnnexDraftSources,
	points repo.MerchantAcceptancePointQueryer,
	in ReservePointAnnexDraftInput,
	draft model.Agreement,
	point model.MerchantAcceptancePoint,
	master model.Agreement,
	now time.Time,
) (pointAnnexDraftSnapshot, error) {

	readers := pointAnnexPlanReaders(tx, sources)
	readers.eligibility = points.LatestEligibility
	return pointAnnexDraftTermsWithReaders(ctx, tx, sources, in, draft, point, master, now, readers)
}

func pointAnnexDraftTermsWithReaders(
	ctx context.Context,
	tx repo.Tx,
	sources PointAnnexDraftSources,
	in ReservePointAnnexDraftInput,
	draft model.Agreement,
	point model.MerchantAcceptancePoint,
	master model.Agreement,
	now time.Time,
	readers pointCommercialEvidenceReaders,
) (pointAnnexDraftSnapshot, error) {
	grant, err := readers.eligibility(ctx, in.Scope)
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return pointAnnexDraftSnapshot{}, cerr.Conflict(model.ErrPointTermsNotCovered)
	}

	if err != nil {
		return pointAnnexDraftSnapshot{}, err
	}

	if grant.Scope != in.Scope || !grant.Status.IsApproved() || grant.Revision != in.ExpectedApproval {
		return pointAnnexDraftSnapshot{}, cerr.Conflict(model.ErrPointTermsNotCovered)
	}

	plan, err := readers.plan(ctx, in.Scope.PlanID)
	if err != nil {
		return pointAnnexDraftSnapshot{}, err
	}

	version, err := readers.version(ctx, in.Scope.PlanID, in.Scope.PlanVersionID)
	if err != nil {
		return pointAnnexDraftSnapshot{}, err
	}

	if plan.Status != model.ActiveFinancingPlanStatus || plan.CurrentVersion != version.Version || !version.IsPublished() {
		return pointAnnexDraftSnapshot{}, cerr.Conflict(model.ErrPointTermsNotCovered)
	}

	current, _, err := sources.Policies.CurrentPointFinancialTerms(ctx, tx, point, plan.Code)
	if err != nil {
		return pointAnnexDraftSnapshot{}, err
	}

	check := model.PointCommercialCheck{
		Point: point, Master: master, Plan: version, CreditKind: plan.CreditKind, Current: current, At: now,
		PlanGrant: model.PointPlanEligibility{
			MerchantProfileID: point.MerchantProfileID, AcceptancePointID: point.ID, PlanVersionID: grant.Scope.PlanVersionID, Status: grant.Status,
		},
		ChannelGrant: model.PointChannelEligibility{
			MerchantProfileID: point.MerchantProfileID, AcceptancePointID: point.ID, Channel: model.PaymentLinkPurchaseChannel, Status: grant.Status,
		},
	}
	terms, err := draft.FreezePointAnnexTerms(check, plan)
	if err != nil {
		return pointAnnexDraftSnapshot{}, cerr.Conflict(err)
	}

	return pointAnnexDraftSnapshot{MerchantAgreementTerms: terms, ApprovalRevision: grant.Revision}, nil
}
