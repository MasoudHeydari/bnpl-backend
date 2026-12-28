package agreementuc

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	masterActivationOperation          = "agreement.merchant_master.activate.v1"
	masterAutomaticActivationOperation = "agreement.merchant_master.auto_activate.v1"
)

// ActivateMerchantMasterInput binds an independent admin decision to the
// exact receipt of the verified individual contracting party.
type ActivateMerchantMasterInput struct {
	CommandID        uuid.UUID
	AgreementID      model.AgreementID
	ConsentCommandID uuid.UUID
}

// ActivateMerchantMaster governs only the exact initial Master in a
// nonproduction environment. It never approves an Annex, entitles a point
// or authorizes a purchase.
func (uc *UseCase) ActivateMerchantMaster(ctx context.Context, in ActivateMerchantMasterInput) (Output, error) {
	const op = "agreementuc.UseCase.ActivateMerchantMaster"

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

	return uc.activateMerchantMaster(ctx, in, auth, nil, model.AdminDecisionActorType, nil)
}

// activateMerchantMaster shares the exact consent, document, legal evidence,
// party lock, and audit write between the operator and automated policy paths.
// A system decision is not a human approval and cannot be supplied by HTTP.
func (uc *UseCase) activateMerchantMaster(
	ctx context.Context,
	in ActivateMerchantMasterInput,
	auth permission.AuthContext,
	scope *model.MerchantProfileID,
	actorType model.DecisionActorType,
	fence repo.OnboardingApplicationFence,
) (Output, error) {
	const op = "agreementuc.UseCase.activateMerchantMaster"

	operation := masterActivationOperation
	if actorType == model.SystemDecisionActorType && scope != nil && !scope.IsZero() {
		operation = masterAutomaticActivationOperation
	} else if actorType != model.AdminDecisionActorType || scope != nil {
		return Output{}, cerr.InternalError(fmt.Errorf("%s: invalid activation authority", op))
	}

	if in.CommandID == uuid.Nil || in.AgreementID.IsZero() || in.ConsentCommandID == uuid.Nil ||
		in.CommandID == in.ConsentCommandID {
		return Output{}, cerr.InvalidArgument(fmt.Errorf("%s: distinct command and consent receipt IDs are required", op))
	}

	intent := struct {
		Input   ActivateMerchantMasterInput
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
		var lookupErr error
		issued, lookupErr = q.GetByID(ctx, in.AgreementID)
		return lookupErr
	})
	if err != nil {
		return Output{}, err
	}

	if issued.AgreementType != model.MerchantMasterAgreementType || issued.MerchantProfileID == nil ||
		!merchantPointConsentScope(issued, *issued.MerchantProfileID) ||
		(scope != nil && (*issued.MerchantProfileID != *scope || issued.GenerationCommandID == nil ||
			*issued.GenerationCommandID != automaticMasterCommandID(*scope))) {
		return Output{}, cerr.ResourceNotFound(model.ErrPointTermsConsentRequired)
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
		ctx, GenerateInput{AgreementType: model.MerchantMasterAgreementType, MerchantProfileID: issued.MerchantProfileID}, frozen,
	)
	if err != nil {
		return Output{}, err
	}

	out, replay, err := commandreceipt.RunInPool(
		ctx, uc.pool, uc.commandReceipts, in.CommandID, operation, intent,
		func(ctx context.Context, tx repo.Tx) (Output, error) {
			if err := uc.generationSource.RequireCurrentMerchantIssuance(ctx, tx, *issued.MerchantProfileID, frozen, merchantVersion); err != nil {
				return Output{}, err
			}
			if fence != nil {
				if err := fence(ctx, tx); err != nil {
					return Output{}, err
				}
			}

			q := uc.agreements.Tx(tx)
			master, err := q.LockByID(ctx, issued.ID)
			if err != nil {
				return Output{}, err
			}

			saved, err := uc.commandReceipts.Get(ctx, tx, in.ConsentCommandID)
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return Output{}, cerr.Conflict(model.ErrPointTermsConsentRequired)
			}

			if err != nil {
				return Output{}, err
			}

			now := uc.clock.Now().UTC()
			if err := validateMasterActivationReceipt(master, issued, saved, auth.SubjectID, actorType, now); err != nil {
				return Output{}, err
			}

			key, fingerprint, err := uc.identity(command{
				action: operation, targetID: master.ID.UUID(), commandID: in.CommandID,
				parts: []string{auth.SubjectID.String(), in.ConsentCommandID.String()},
			})
			if err != nil {
				return Output{}, err
			}

			decisions := uc.decisions.Tx(tx)
			decision, err := recordDecision(ctx, decisions, decisionSpec{
				decisionType: model.EligibilityDecisionType, targetID: master.ID, outcome: model.ApprovedDecisionOutcome,
				reasonCodes: []string{model.AgreementActivatedDecisionReason}, actorID: auth.SubjectID.UUID(), actorType: actorType,
				prior: master.LastDecisionID, key: key, fingerprint: fingerprint, now: now,
			})
			if err != nil {
				return Output{}, err
			}

			if actorType == model.SystemDecisionActorType {
				err = uc.saveAutomaticMasterAuthorization(
					ctx,
					tx,
					master,
					in,
					decision,
					auth,
					merchantVersion,
				)
				if err != nil {
					return Output{}, err
				}
			}

			activated, err := uc.activateAcceptedAgreement(ctx, tx, master, decision.ID, now)
			if err != nil {
				return Output{}, err
			}

			return Output{Agreement: activated, Decision: &decision}, nil
		},
	)
	out.Replayed = replay
	return out, err
}

func validateMasterActivationReceipt(
	master model.Agreement,
	issued model.Agreement,
	saved repo.CommandReceipt,
	approver model.SubjectID,
	actorType model.DecisionActorType,
	at time.Time,
) error {
	var consent model.MerchantMasterConsent
	if saved.Operation != masterConsentOperation || json.Unmarshal(saved.Result, &consent) != nil ||
		saved.ID != consent.CommandID || master.Status != model.PendingAcceptanceAgreementStatus ||
		master.AgreementType != model.MerchantMasterAgreementType || master.MerchantProfileID == nil || issued.MerchantProfileID == nil ||
		!merchantPointConsentScope(master, *issued.MerchantProfileID) ||
		master.ID != issued.ID || master.TemplateID != issued.TemplateID || master.TemplateVersion != issued.TemplateVersion ||
		master.DocumentSHA256 != issued.DocumentSHA256 ||
		*master.MerchantProfileID != consent.MerchantProfileID || consent.Agreement.ID != master.ID ||
		consent.Agreement.TemplateID != master.TemplateID || consent.Agreement.TemplateVersion != master.TemplateVersion ||
		consent.Agreement.DocumentSHA256 != master.DocumentSHA256 ||
		consent.Tenant.IsZero() || consent.Context.IsZero() || consent.AcknowledgedAt.IsZero() ||
		consent.AcknowledgedAt.After(at) || consent.AcknowledgedAt.Before(master.CreatedAt) {
		return cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	if actorType == model.AdminDecisionActorType && consent.Actor == approver {
		return cerr.Forbidden(fmt.Errorf("the contracting party cannot approve their own acknowledgment"))
	}

	// Automated policy decisions have a separately recorded system actor
	// type. The initiator is audit metadata, never a human approver.
	if !actorType.IsValid() {
		return cerr.InternalError(model.ErrPointTermsConsentRequired)
	}

	_, err := master.PreparePointTermsConsent(model.PointTermsAcknowledgment{
		Accepted: true, AgreementID: master.ID, TemplateID: master.TemplateID,
		TemplateVersion: master.TemplateVersion, DocumentSHA256: master.DocumentSHA256,
	}, *master.MerchantProfileID, consent.Actor, at, nil, nil)
	if err != nil {
		return pointConsentError(err)
	}

	return nil
}
