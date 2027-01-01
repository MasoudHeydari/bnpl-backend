package agreementuc

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const automaticAnnexDraftOperation = "agreement.point_annex.auto_reserve.v1"

// EnsureOnboardingAnnexInput selects an exact already-approved Point plan.
// This internal step does not decide eligibility or invent financial terms.
type EnsureOnboardingAnnexInput struct {
	MerchantID       model.ExternalMerchantID
	Scope            model.PointEligibilityScope
	MasterID         model.AgreementID
	ApprovalRevision int64
	Fence            repo.OnboardingApplicationFence `json:"-"`
	// These identify the application initiating a new reservation, without
	// changing the Point-scoped identity or reused legal document fingerprint.
	ApplicationDraftID       model.MerchantOnboardingDraftID `json:"-"`
	ApplicationDraftRevision int64                           `json:"-"`
}

// EnsureOnboardingAnnex resumes or issues a real document without administrator
// impersonation. The template is selected from active published platform
// templates, and the original commercial source is validated again at issuance.
func (a *MerchantAccess) EnsureOnboardingAnnex(ctx context.Context, sources PointAnnexDraftSources, in EnsureOnboardingAnnexInput) (Output, error) {
	const op = "agreementuc.MerchantAccess.EnsureOnboardingAnnex"
	if err := authorizeMerchantWorkspace(ctx, in.MerchantID, permission.MerchantParticipationsSubmitMerchant); err != nil {
		return Output{}, err
	}
	auth, _ := permission.FromContext(ctx)
	if auth.TenantID.IsZero() || auth.ContextID.IsZero() {
		return Output{}, cerr.Forbidden(fmt.Errorf("%s: verified tenant and context are required", op))
	}
	return a.ensureOnboardingAnnex(ctx, sources, in, agreementActorFromAuth(auth))
}

// ResumeOnboardingAnnexIssuance issues only an exact selected plan Annex,
// after a committed Master consent and the same governing Master/policy fence.
func (a *MerchantAccess) ResumeOnboardingAnnexIssuance(
	ctx context.Context, sources PointAnnexDraftSources, in EnsureOnboardingAnnexInput, consent model.MerchantOnboardingConsent,
) (Output, error) {
	actor := agreementActorFromConsent(consent)
	if in.Fence == nil || consent.CommandID == uuid.Nil || !actor.valid() ||
		consent.Agreement.ID != in.MasterID || consent.MerchantProfileID != in.Scope.MerchantProfileID {
		return Output{}, cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	return a.ensureOnboardingAnnex(ctx, sources, in, actor)
}

func (a *MerchantAccess) ensureOnboardingAnnex(
	ctx context.Context, sources PointAnnexDraftSources, in EnsureOnboardingAnnexInput, auth agreementCommandActor,
) (Output, error) {
	const op = "agreementuc.MerchantAccess.ensureOnboardingAnnex"
	if in.MerchantID.IsZero() || in.Scope.MerchantProfileID.IsZero() || in.Scope.AcceptancePointID.IsZero() || in.Scope.PlanID.IsZero() || in.Scope.PlanVersionID.IsZero() || in.MasterID.IsZero() || in.ApprovalRevision < 1 {
		return Output{}, cerr.InvalidArgument(model.ErrPointTermsNotCovered)
	}
	if in.ApplicationDraftID.IsZero() != (in.ApplicationDraftRevision == 0) || in.ApplicationDraftRevision < 0 {
		return Output{}, cerr.Conflict(model.ErrOnboardingDraftChanged)
	}

	if sources.Points == nil || sources.Plans == nil || sources.Policies == nil {
		return Output{}, cerr.ServiceUnavailable(fmt.Errorf("%s: point, plan and policy sources are required", op))
	}
	profileID, found, err := a.profileID(ctx, op, in.MerchantID)
	if err != nil {
		return Output{}, err
	}
	if !found || profileID != in.Scope.MerchantProfileID {
		return Output{}, cerr.ResourceNotFound(model.ErrPointTermsNotCovered)
	}
	// Compute the identity from authoritative terms and current lineage, not
	// merely the eligibility revision. A policy update can require new consent
	// for the same plan version while other accepted plans remain usable.
	var generation onboardingAnnexGeneration
	err = a.uc.inTx(ctx, func(ctx context.Context, tx repo.Tx) error {
		var err error
		generation, err = a.lockOnboardingAnnexGeneration(ctx, tx, sources, in, profileID)
		return err
	})
	if err != nil {
		return Output{}, err
	}
	fingerprint, err := commandreceipt.Fingerprint(generation)
	if err != nil {
		return Output{}, err
	}
	commandID := uuid.NewSHA1(in.Scope.AcceptancePointID.UUID(), []byte(fmt.Sprintf("bnpl:onboarding:annex:reserve:v2:%s:%s:%s:%d:%s:%s:%s:%s", in.MasterID, in.Scope.PlanID, in.Scope.PlanVersionID, in.ApprovalRevision, auth.SubjectID, auth.TenantID, auth.ContextID, fingerprint)))
	intent := struct {
		Input       EnsureOnboardingAnnexInput
		Actor       model.SubjectID
		Tenant      model.TenantID
		Context     model.ContextID
		Fingerprint string
	}{in, auth.SubjectID, auth.TenantID, auth.ContextID, fingerprint}
	reserved, _, err := commandreceipt.RunInPool(ctx, a.pool, a.uc.commandReceipts, commandID, automaticAnnexDraftOperation, intent, func(ctx context.Context, tx repo.Tx) (ReservePointAnnexDraftOutput, error) {
		current, err := a.lockOnboardingAnnexGeneration(ctx, tx, sources, in, profileID)
		if err != nil {
			return ReservePointAnnexDraftOutput{}, err
		}
		if !reflect.DeepEqual(generation, current) {
			return ReservePointAnnexDraftOutput{}, cerr.Conflict(model.ErrPointTermsNotCovered)
		}
		q := a.uc.agreements.Tx(tx)
		agreements, err := q.List(ctx, repo.AgreementListFilter{AgreementType: model.AcceptancePointCommercialAnnexAgreementType, MerchantProfileID: &profileID})
		if err != nil {
			return ReservePointAnnexDraftOutput{}, err
		}
		var existing *model.Agreement
		var predecessorID *model.AgreementID
		if !current.HeadID.IsZero() {
			id := current.HeadID
			predecessorID = &id
		}
		for _, agreement := range agreements {
			if agreement.AcceptancePointID == nil || *agreement.AcceptancePointID != in.Scope.AcceptancePointID || agreement.SupersededAt != nil {
				continue
			}
			if agreement.GoverningSince == nil && agreement.Status != model.DraftAgreementStatus && agreement.Status != model.PendingAcceptanceAgreementStatus {
				continue
			}
			evidence, err := annexReservationEvidence(agreement)
			if err == nil && evidence.Scope.PlanID != in.Scope.PlanID {
				continue
			}
			if err != nil || evidence.MasterID != in.MasterID {
				return ReservePointAnnexDraftOutput{}, cerr.Conflict(fmt.Errorf("%s: existing Annex requires explicit legal review", op))
			}
			if agreement.GoverningSince != nil && agreement.ID != current.HeadID {
				return ReservePointAnnexDraftOutput{}, cerr.Conflict(model.ErrPointTermsNotCovered)
			}
			if evidence.Scope != in.Scope || evidence.ApprovalRevision != in.ApprovalRevision {
				// Superseded eligibility cannot authorize new consent. Keep the
				// old document and use its governing head as the replacement lineage.
				continue
			}
			if !reusableOnboardingAnnex(agreement, current, a.uc.clock.Now().UTC()) {
				continue
			}
			if existing != nil {
				return ReservePointAnnexDraftOutput{}, cerr.Conflict(model.ErrPointTermsNotCovered)
			}
			value := agreement
			existing = &value
		}
		if existing != nil {
			if existing.Status == model.DraftAgreementStatus {
				if err := a.uc.requireAutomaticAnnexReservation(ctx, tx, *existing, profileID); err != nil {
					return ReservePointAnnexDraftOutput{}, err
				}
			}
			return ReservePointAnnexDraftOutput{ID: existing.ID}, nil
		}
		templates, err := q.ListTemplates(ctx, repo.AgreementTemplateListFilter{AgreementType: model.AcceptancePointCommercialAnnexAgreementType, Status: model.ActiveAgreementTemplateStatus})
		if err != nil {
			return ReservePointAnnexDraftOutput{}, err
		}
		if len(templates) != 1 || templates[0].CurrentVersion < 1 || strings.TrimSpace(templates[0].Code) == "" {
			return ReservePointAnnexDraftOutput{}, cerr.Conflict(fmt.Errorf("%s: exactly one active Annex template is required", op))
		}
		draft, err := a.uc.reservePointAnnexDraft(
			ctx,
			tx,
			sources,
			ReservePointAnnexDraftInput{
				CommandID: commandID, Scope: in.Scope, MasterID: in.MasterID, ExpectedApproval: in.ApprovalRevision,
				TemplateCode: templates[0].Code, PredecessorID: predecessorID,
				originDraftID: in.ApplicationDraftID, originDraftRevision: in.ApplicationDraftRevision,
			},
			auth.SubjectID,
		)
		if err != nil {
			return ReservePointAnnexDraftOutput{}, err
		}
		var frozen pointAnnexDraftSnapshot
		if json.Unmarshal(draft.TermsSnapshot, &frozen) != nil || !reflect.DeepEqual(frozen, current.Terms) {
			return ReservePointAnnexDraftOutput{}, cerr.Conflict(model.ErrPointTermsNotCovered)
		}
		if err := a.uc.saveAutomaticAnnexReservation(ctx, tx, draft); err != nil {
			return ReservePointAnnexDraftOutput{}, err
		}
		return ReservePointAnnexDraftOutput{ID: draft.ID}, nil
	})
	if err != nil {
		return Output{}, err
	}
	var current model.Agreement
	err = a.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		var readErr error
		agreementsQ := a.uc.agreements.Conn(conn)
		current, readErr = agreementsQ.GetByID(ctx, reserved.ID)
		return readErr
	})
	if err != nil {
		return Output{}, err
	}
	evidence, err := annexReservationEvidence(current)
	if err != nil || evidence.Scope != in.Scope || evidence.MasterID != in.MasterID || evidence.ApprovalRevision != in.ApprovalRevision {
		return Output{}, cerr.Conflict(model.ErrPointTermsNotCovered)
	}
	if current.Status != model.DraftAgreementStatus {
		if current.Status != model.PendingAcceptanceAgreementStatus && !current.IsEffectiveAt(a.uc.clock.Now().UTC()) {
			return Output{}, cerr.Conflict(model.ErrPointTermsNotCovered)
		}
		if current.Status == model.PendingAcceptanceAgreementStatus {
			err = a.uc.inTx(ctx, func(ctx context.Context, tx repo.Tx) error {
				locked, _, _, err := a.uc.lockPointAnnexEvidence(ctx, tx, sources, current.ID, model.PendingAcceptanceAgreementStatus)
				if err != nil {
					return err
				}
				if locked.draft.DocumentSHA256 != current.DocumentSHA256 || locked.draft.TemplateID != current.TemplateID || locked.draft.TemplateVersion != current.TemplateVersion {
					return cerr.Conflict(model.ErrPointTermsNotCovered)
				}
				return a.uc.RequireGoverningOnboardingMaster(ctx, tx, profileID)
			})
			if err != nil {
				return Output{}, err
			}
		}
		if err := a.verifyReusableOnboardingAgreement(ctx, current); err != nil {
			return Output{}, err
		}
		return Output{Agreement: current, Replayed: true}, nil
	}
	issueID := uuid.NewSHA1(current.ID.UUID(), []byte(fmt.Sprintf("bnpl:onboarding:annex:issue:v1:%s:%s:%s", auth.SubjectID, auth.TenantID, auth.ContextID)))
	return a.uc.issuePointAnnex(ctx, sources, IssuePointAnnexInput{CommandID: issueID, DraftID: current.ID}, auth, &profileID, in.Fence)
}
