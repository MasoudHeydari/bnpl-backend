package agreementuc

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	pointAnnexActivationOperation          = "agreement.point_annex.activate.v1"
	automaticPointAnnexActivationOperation = "agreement.point_annex.auto_activate.v1"
)

type ActivatePointAnnexInput struct {
	CommandID        uuid.UUID
	AgreementID      model.AgreementID
	ConsentCommandID uuid.UUID
}

// ActivatePointAnnex authorizes only the agreement after exact independent
// acceptance. Point activation and sale readiness are separate decisions.
func (uc *UseCase) ActivatePointAnnex(
	ctx context.Context, sources PointAnnexDraftSources, in ActivatePointAnnexInput,
) (Output, error) {
	const op = "agreementuc.UseCase.ActivatePointAnnex"
	if uc.environment != model.DevelopmentRuntimeEnvironment && uc.environment != model.TestRuntimeEnvironment {
		return Output{}, cerr.ResourceNotFound(fmt.Errorf("%s: not enabled", op))
	}

	auth, ok := permission.FromContext(ctx)
	if !ok || auth.SubjectID.IsZero() {
		return Output{}, cerr.Unauthorized(fmt.Errorf("%s: administrator identity required", op))
	}

	if auth.TenantID.IsZero() || auth.ContextID.IsZero() || !auth.HasAnyPermission(permission.AgreementsManageAny) {
		return Output{}, cerr.Forbidden(fmt.Errorf("%s: scoped agreement management is required", op))
	}

	return uc.activatePointAnnexWithAuthority(ctx, sources, in, auth, nil, nil)
}

// activatePointAnnexWithAuthority uses exactly the same consent, legal and
// current commercial checks for both independently authorized paths. System
// activation is only allowed for a reservation created by the onboarding policy.
func (uc *UseCase) activatePointAnnexWithAuthority(ctx context.Context, sources PointAnnexDraftSources, in ActivatePointAnnexInput, auth permission.AuthContext, scope *model.MerchantProfileID, fence repo.OnboardingApplicationFence) (Output, error) {
	const op = "agreementuc.UseCase.activatePointAnnexWithAuthority"
	operation := pointAnnexActivationOperation
	actorType := model.AdminDecisionActorType
	if scope != nil {
		if scope.IsZero() {
			return Output{}, cerr.InvalidArgument(model.ErrPointTermsNotCovered)
		}
		operation = automaticPointAnnexActivationOperation
		actorType = model.SystemDecisionActorType
	}

	if in.CommandID == uuid.Nil || in.AgreementID.IsZero() || in.ConsentCommandID == uuid.Nil || in.CommandID == in.ConsentCommandID {
		return Output{}, cerr.InvalidArgument(fmt.Errorf("%s: exact agreement and distinct command and consent IDs required", op))
	}

	if sources.Points == nil || sources.Plans == nil || sources.Policies == nil {
		return Output{}, cerr.InternalError(fmt.Errorf("%s: point, plan and policy sources are required", op))
	}

	intent := struct {
		Input   ActivatePointAnnexInput
		Actor   model.SubjectID
		Tenant  model.TenantID
		Context model.ContextID
	}{in, auth.SubjectID, auth.TenantID, auth.ContextID}
	out, found, err := commandreceipt.Read[Output](ctx, uc.pool, uc.commandReceipts, in.CommandID, operation, intent)
	if err != nil || found {
		out.Replayed = found
		return out, err
	}

	var issued model.Agreement
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		q := uc.agreements.Conn(conn)
		var readErr error
		issued, readErr = q.GetByID(ctx, in.AgreementID)
		return readErr
	})
	if err != nil {
		return Output{}, err
	}

	if !pointAnnexWithStatus(issued, model.PendingAcceptanceAgreementStatus) || (scope != nil && *issued.MerchantProfileID != *scope) {
		return Output{}, cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	var frozen model.AgreementPartySnapshot
	if json.Unmarshal(issued.PartySnapshot, &frozen) != nil || frozen.Validate() != nil ||
		frozen.Counterparty.MerchantLegal == nil || frozen.Counterparty.MerchantLegal.Kind != "individual" {
		return Output{}, cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	if _, err := uc.readIssuedDocument(ctx, op, issued); err != nil {
		return Output{}, err
	}

	merchantVersion, err := uc.generationSource.RevalidateMerchantLegalEvidence(
		ctx, GenerateInput{AgreementType: issued.AgreementType, MerchantProfileID: issued.MerchantProfileID}, frozen,
	)
	if err != nil {
		return Output{}, err
	}

	out, replayed, err := commandreceipt.RunInPool(
		ctx,
		uc.pool,
		uc.commandReceipts,
		in.CommandID,
		operation,
		intent,
		func(ctx context.Context, tx repo.Tx) (Output, error) {
			if err := uc.generationSource.RequireCurrentMerchantIssuance(
				ctx, tx, *issued.MerchantProfileID, frozen, merchantVersion,
			); err != nil {
				return Output{}, err
			}

			current, point, master, err := uc.lockPointAnnexEvidence(
				ctx,
				tx,
				sources,
				issued.ID,
				model.PendingAcceptanceAgreementStatus,
			)
			if err != nil {
				return Output{}, err
			}

			if fence != nil {
				if err := fence(ctx, tx); err != nil {
					return Output{}, err
				}
			}
			annex := current.draft
			if scope != nil {
				if err := uc.requireAutomaticAnnexReservation(ctx, tx, annex, *scope); err != nil {
					return Output{}, err
				}
				if err := uc.RequireGoverningOnboardingMaster(ctx, tx, *scope); err != nil {
					return Output{}, err
				}
			}
			receipt, err := uc.commandReceipts.Get(ctx, tx, in.ConsentCommandID)
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return Output{}, cerr.Conflict(model.ErrPointTermsConsentRequired)
			}

			if err != nil {
				return Output{}, err
			}

			var consent model.MerchantOnboardingConsent
			now := uc.clock.Now().UTC()
			if receipt.Operation != pointAnnexConsentOperation || json.Unmarshal(receipt.Result, &consent) != nil ||
				receipt.ID != consent.CommandID || consent.Agreement.ID != annex.ID ||
				consent.MerchantProfileID != point.MerchantProfileID || consent.AcceptancePointID != point.ID ||
				consent.MasterAgreementID != master.ID || consent.Tenant.IsZero() || consent.Context.IsZero() ||
				consent.AcknowledgedAt.Before(annex.CreatedAt) || consent.AcknowledgedAt.After(now) ||
				annex.DocumentSHA256 != issued.DocumentSHA256 || annex.TemplateID != issued.TemplateID ||
				annex.TemplateVersion != issued.TemplateVersion {
				return Output{}, cerr.Conflict(model.ErrPointTermsConsentRequired)
			}

			if actorType == model.AdminDecisionActorType && consent.Actor == auth.SubjectID {
				return Output{}, cerr.Forbidden(fmt.Errorf("%s: the contracting party cannot approve their own consent", op))
			}

			ack := model.PointTermsAcknowledgment{
				Accepted: true, AgreementID: consent.Agreement.ID, TemplateID: consent.Agreement.TemplateID,
				TemplateVersion: consent.Agreement.TemplateVersion, DocumentSHA256: consent.Agreement.DocumentSHA256,
			}
			if _, err := annex.PreparePointTermsConsent(ack, point.MerchantProfileID, consent.Actor, now, &point, &master); err != nil {
				return Output{}, pointConsentError(err)
			}

			return uc.recordPointAnnexActivation(ctx, tx, annex, in, auth, operation, actorType, merchantVersion)
		},
	)
	out.Replayed = replayed
	return out, err
}

func (uc *UseCase) recordPointAnnexActivation(
	ctx context.Context, tx repo.Tx, annex model.Agreement, in ActivatePointAnnexInput, auth permission.AuthContext, operation string, actorType model.DecisionActorType, merchantVersion int64,
) (Output, error) {
	key, fingerprint, err := uc.identity(command{
		action: operation, targetID: annex.ID.UUID(), commandID: in.CommandID,
		parts: []string{auth.SubjectID.String(), in.ConsentCommandID.String()},
	})
	if err != nil {
		return Output{}, err
	}

	now := uc.clock.Now().UTC()
	decisionsQ := uc.decisions.Tx(tx)
	decision, err := recordDecision(ctx, decisionsQ, decisionSpec{
		decisionType: model.EligibilityDecisionType, targetID: annex.ID, outcome: model.ApprovedDecisionOutcome,
		reasonCodes: []string{model.AgreementActivatedDecisionReason}, actorID: auth.SubjectID.UUID(), actorType: actorType,
		prior: annex.LastDecisionID, key: key, fingerprint: fingerprint, now: now,
	})
	if err != nil {
		return Output{}, err
	}

	if actorType == model.SystemDecisionActorType {
		if err := uc.saveAutomaticAnnexAuthorization(ctx, tx, annex, in, decision, auth, merchantVersion); err != nil {
			return Output{}, err
		}
	}

	activated, err := uc.activateAcceptedAgreement(ctx, tx, annex, decision.ID, now)
	if err != nil {
		return Output{}, err
	}

	return Output{Agreement: activated, Decision: &decision}, nil
}
