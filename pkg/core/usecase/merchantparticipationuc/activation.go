package merchantparticipationuc

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// WithActivationRepositories wires the legal agreement and scoped profile writer.
func (uc *UseCase) WithActivationRepositories(agreements repo.Agreement, writer repo.MerchantParticipationStatusWriter) error {
	if agreements == nil || writer == nil {
		return fmt.Errorf("merchant activation requires an agreement and participation writer")
	}

	uc.agreements, uc.statusWriter = agreements, writer
	return nil
}

// ActivationInput is a trusted operator command for an approved participation.
type ActivationInput struct {
	Auth      permission.AuthContext
	CommandID uuid.UUID
	RequestID model.MerchantParticipationRequestID
	// OutletID is required when the approved request did not list outlets; if
	// supplied otherwise it must belong to the approved outlet selection.
	OutletID    model.ExternalOutletID
	ReasonCodes []string
}

// Activate enables the BNPL participation gate alone. It never grants any
// financing product, channel, funding model or merchant-declared terms.
func (uc *UseCase) Activate(ctx context.Context, input ActivationInput) (ReviewOutput, error) {
	return uc.changeParticipationStatus(ctx, input, model.ActiveMerchantStatus)
}

// Suspend disables new participation, without altering existing obligations,
// accepted agreements, or eligibility history.
func (uc *UseCase) Suspend(ctx context.Context, input ActivationInput) (ReviewOutput, error) {
	if !input.OutletID.IsZero() {
		return ReviewOutput{}, cerr.InvalidArgument(fmt.Errorf("suspension does not accept an outlet"))
	}

	return uc.changeParticipationStatus(ctx, input, model.SuspendedMerchantStatus)
}

func (uc *UseCase) changeParticipationStatus(ctx context.Context, input ActivationInput, next model.MerchantStatus) (ReviewOutput, error) {
	actor, err := reviewerFromAuth("merchantparticipationuc.changeParticipationStatus", input.Auth)
	if err != nil {
		return ReviewOutput{}, err
	}

	if input.CommandID == uuid.Nil || input.RequestID.IsZero() {
		return ReviewOutput{}, cerr.InvalidArgument(fmt.Errorf("command id and participation request id are required"))
	}

	if err := model.ValidateDecisionReasonCodes(input.ReasonCodes); err != nil {
		return ReviewOutput{}, cerr.InvalidArgument(err)
	}

	if uc.statusWriter == nil || uc.agreements == nil {
		return ReviewOutput{}, cerr.ServiceUnavailable(fmt.Errorf("merchant participation lifecycle is not configured"))
	}

	reasons := append([]string(nil), input.ReasonCodes...)
	slices.Sort(reasons)
	intent := struct {
		Actor   model.SubjectID
		Tenant  model.TenantID
		Context model.ContextID
		Request model.MerchantParticipationRequestID
		Outlet  model.ExternalOutletID
		To      model.MerchantStatus
		Reasons []string
	}{actor, input.Auth.TenantID, input.Auth.ContextID, input.RequestID, input.OutletID, next, reasons}
	const operation = "merchant_participation.status.v1"

	old, found, err := commandreceipt.Read[ReviewOutput](
		ctx,
		uc.pool,
		uc.commandReceipts,
		input.CommandID,
		operation,
		intent,
	)
	if err != nil {
		return ReviewOutput{}, err
	}

	if found {
		old.Replayed = true
		return old, nil
	}

	var reference *referenceSnapshot
	if next == model.ActiveMerchantStatus {
		snapshot, prepErr := uc.prepareActivationReference(ctx, input)
		if prepErr != nil {
			return ReviewOutput{}, prepErr
		}

		reference = &snapshot
	}

	digest, err := commandreceipt.Fingerprint(intent)
	if err != nil {
		return ReviewOutput{}, err
	}

	out, replayed, err := commandreceipt.RunInPool(
		ctx,
		uc.pool,
		uc.commandReceipts,
		input.CommandID,
		operation,
		intent,
		func(ctx context.Context, tx repo.Tx) (ReviewOutput, error) {
			requestsQ := uc.requests.Tx(tx)
			request, err := requestsQ.LockByID(ctx, input.RequestID)
			if err != nil {
				return ReviewOutput{}, err
			}

			if request.Status != model.ApprovedMerchantParticipationRequestStatus || request.MerchantProfileID == nil {
				return ReviewOutput{}, cerr.Conflict(fmt.Errorf("participation must be approved and linked to a merchant profile"))
			}

			merchantProfileQ := uc.merchantProfile.Tx(tx)
			profile, err := merchantProfileQ.LockByID(ctx, *request.MerchantProfileID)
			if err != nil {
				return ReviewOutput{}, err
			}

			if profile.ExternalMerchantID != request.ExternalMerchantID {
				return ReviewOutput{}, cerr.Conflict(fmt.Errorf("approved participation belongs to a different merchant"))
			}

			if err := profile.Status.ValidateTransitionTo(next); err != nil {
				return ReviewOutput{}, cerr.Conflict(err)
			}

			now := uc.clock.Now().UTC()
			rule := "MERCHANT_PARTICIPATION_SUSPENDED"
			outcome := model.RestrictedDecisionOutcome
			evidence := map[string]any{"participation_request_id": request.ID, "prior_status": profile.Status, "next_status": next, "operator_subject_id": actor}
			if reference != nil {
				if reference.ExternalMerchantID != profile.ExternalMerchantID || len(reference.Outlets) == 0 {
					return ReviewOutput{}, cerr.Conflict(fmt.Errorf("activation requires a current selling outlet for the approved merchant"))
				}

				agreement, err := uc.requireCooperation(ctx, tx, profile.ID)
				if err != nil {
					return ReviewOutput{}, err
				}

				versionsQ := uc.versions.Tx(tx)
				if err := reference.requireCurrent(ctx, versionsQ); err != nil {
					return ReviewOutput{}, err
				}

				rule = "MERCHANT_PARTICIPATION_ACTIVATED"
				outcome = model.UnrestrictedDecisionOutcome
				evidence["commercial_reference"] = reference
				evidence["agreement_id"] = agreement.ID
				evidence["template_version"] = agreement.TemplateVersion
				evidence["document_sha256"] = agreement.DocumentSHA256
				evidence["governing_since"] = agreement.GoverningSince
			}

			actorID := actor.UUID()
			decisionsQ := uc.decisions.Tx(tx)
			decision, err := decisionsQ.Create(
				ctx,
				model.RestrictionDecisionType,
				model.MerchantProfileDecisionTargetType,
				profile.ID.UUID(),
				outcome,
				append([]string{rule}, reasons...),
				decisionPolicyID,
				"v2",
				profile.Jurisdiction,
				model.AdminDecisionActorType,
				&actorID,
				nil,
				nil,
				nil,
				now,
				now,
				operation+":"+input.CommandID.String(),
				"sha256:"+digest,
			)
			if err != nil {
				return ReviewOutput{}, err
			}

			raw, err := json.Marshal(evidence)
			if err != nil {
				return ReviewOutput{}, err
			}

			evidenceQ := uc.evidence.Tx(tx)
			if err := evidenceQ.InsertDecisionReason(ctx, model.DecisionReason{
				DecisionID: decision.ID, Sequence: 1, Code: rule, RuleCode: "merchant_participation_status", RuleVersion: "v2", Outcome: "passed", Evidence: raw, CreatedAt: now,
			}); err != nil {
				return ReviewOutput{}, err
			}

			updated, err := uc.statusWriter.ChangeParticipationStatus(
				ctx,
				tx,
				profile.ID,
				next,
				now,
			)
			if err != nil {
				return ReviewOutput{}, err
			}

			return ReviewOutput{Request: request, Decision: &decision, MerchantProfile: &updated}, nil
		},
	)
	out.Replayed = replayed
	return out, err
}

func (uc *UseCase) prepareActivationReference(ctx context.Context, input ActivationInput) (referenceSnapshot, error) {
	var request model.MerchantParticipationRequest
	err := uc.pool.Conn(ctx, func(ctx context.Context, c repo.Conn) error {
		var err error
		requestsQ2 := uc.requests.Conn(c)
		request, err = requestsQ2.GetByID(ctx, input.RequestID)
		return err
	})
	if err != nil {
		return referenceSnapshot{}, err
	}

	if request.Status != model.ApprovedMerchantParticipationRequestStatus || request.MerchantProfileID == nil {
		return referenceSnapshot{}, cerr.Conflict(fmt.Errorf("participation must be approved and linked to a merchant profile"))
	}

	payload := canonicalPayload(request.Payload)
	if len(payload.RequestedExternalOutletIDs) == 0 {
		if input.OutletID.IsZero() {
			return referenceSnapshot{}, cerr.InvalidArgument(fmt.Errorf("an outlet is required when the approved request did not list one"))
		}

		payload.RequestedExternalOutletIDs = []model.ExternalOutletID{input.OutletID}
	} else if !input.OutletID.IsZero() {
		if !slices.Contains(payload.RequestedExternalOutletIDs, input.OutletID) {
			return referenceSnapshot{}, cerr.Conflict(fmt.Errorf("selected outlet is not in approved participation"))
		}

		payload.RequestedExternalOutletIDs = []model.ExternalOutletID{input.OutletID}
	}

	return uc.fetchReferenceSnapshot(ctx, request.ExternalMerchantID, payload)
}

// requireCooperation is called with the same merchant fence used by agreement
// acceptance/replacement and checkout; it cannot race a local revocation.
func (uc *UseCase) requireCooperation(ctx context.Context, tx repo.Tx, profile model.MerchantProfileID) (model.Agreement, error) {
	q := uc.agreements.Tx(tx)
	head, err := q.FindGoverningHead(ctx, model.Agreement{MerchantProfileID: &profile, AgreementType: model.MerchantCooperationAgreementType})
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return model.Agreement{}, cerr.Conflict(fmt.Errorf("an accepted, governing merchant cooperation agreement is required"))
	}

	if err != nil {
		return model.Agreement{}, err
	}

	if !head.IsEffectiveAt(uc.clock.Now().UTC()) || head.GoverningSince == nil || strings.TrimSpace(head.DocumentStorageKey) == "" {
		return model.Agreement{}, cerr.Conflict(fmt.Errorf("the governing merchant cooperation agreement is not effective"))
	}

	acceptances, err := q.ListAcceptances(ctx, head.ID)
	if err != nil {
		return model.Agreement{}, err
	}

	if !head.HasRequiredAcceptances(acceptances) {
		return model.Agreement{}, cerr.Conflict(fmt.Errorf("the governing agreement lacks distinct document acceptances"))
	}

	return head, nil
}
