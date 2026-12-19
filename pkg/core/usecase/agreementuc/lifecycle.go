package agreementuc

import (
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// LifecycleInput identifies an agreement lifecycle command.
type LifecycleInput struct {
	// CommandID is the caller-supplied idempotency token.
	CommandID uuid.UUID

	// AgreementID identifies the agreement.
	AgreementID model.AgreementID

	// Actor is the authenticated administrator (or system subject).
	Actor     model.SubjectID
	TenantID  model.TenantID
	ContextID model.ContextID

	// ReasonCodes are optional extra upper-snake-case reason codes recorded on
	// the Decision next to the stable lifecycle code.
	ReasonCodes []string
}

// lifecycleTransition describes a Decision-backed agreement status change.
type lifecycleTransition struct {
	op         string
	action     string
	from       []model.AgreementStatus
	to         model.AgreementStatus
	reasonCode string

	// requireWindowEnded demands that the validity window has ended.
	requireWindowEnded bool
	requireAcceptance  bool
}

// Expire ends an active or suspended agreement whose validity window has
// ended. It fails with a conflict while the window is still open.
func (uc *UseCase) Expire(ctx context.Context, input LifecycleInput) (Output, error) {
	return uc.applyLifecycle(ctx, input, lifecycleTransition{
		op:     "agreementuc.UseCase.Expire",
		action: "expire",
		from: []model.AgreementStatus{
			model.ActiveAgreementStatus,
			model.SuspendedAgreementStatus,
		},
		to:                 model.ExpiredAgreementStatus,
		reasonCode:         model.AgreementExpiredDecisionReason,
		requireWindowEnded: true,
	})
}

// Terminate ends a draft, pending, active, or suspended agreement. Termination
// is final; the stored document and acceptances stay readable.
func (uc *UseCase) Terminate(ctx context.Context, input LifecycleInput) (Output, error) {
	return uc.applyLifecycle(ctx, input, lifecycleTransition{
		op:     "agreementuc.UseCase.Terminate",
		action: "terminate",
		from: []model.AgreementStatus{
			model.DraftAgreementStatus,
			model.PendingAcceptanceAgreementStatus,
			model.ActiveAgreementStatus,
			model.SuspendedAgreementStatus,
		},
		to:         model.TerminatedAgreementStatus,
		reasonCode: model.AgreementTerminatedDecisionReason,
	})
}

// Activate cuts over to an already accepted agreement once its window opens.
func (uc *UseCase) Activate(ctx context.Context, input LifecycleInput) (Output, error) {
	return uc.applyLifecycle(ctx, input, lifecycleTransition{
		op:                "agreementuc.UseCase.Activate",
		action:            "activate",
		from:              []model.AgreementStatus{model.PendingAcceptanceAgreementStatus},
		to:                model.ActiveAgreementStatus,
		reasonCode:        model.AgreementActivatedDecisionReason,
		requireAcceptance: true,
	})
}

// applyLifecycle applies a Decision-backed status change idempotently.
func (uc *UseCase) applyLifecycle(
	ctx context.Context,
	input LifecycleInput,
	t lifecycleTransition,
) (Output, error) {
	if input.AgreementID.IsZero() {
		return Output{}, cerr.InvalidArgument(fmt.Errorf("%s: agreement id is required", t.op))
	}

	if input.Actor.IsZero() {
		return Output{}, cerr.InvalidArgument(fmt.Errorf("%s: actor is required", t.op))
	}

	err := model.ValidateDecisionReasonCodes(input.ReasonCodes)
	if err != nil {
		return Output{}, mapDomainError(fmt.Errorf("%s: %w", t.op, err))
	}

	reasonCodes := append([]string{t.reasonCode}, input.ReasonCodes...)
	// Treat an absent list and an empty list as the same command intent.
	if len(input.ReasonCodes) == 0 {
		input.ReasonCodes = nil
	}

	var reference merchant.MerchantRef
	var preflightErr error
	if t.requireAcceptance {
		reference, preflightErr = uc.prepareLifecycleActivation(ctx, input, t)
	}

	var output Output
	var applied bool
	err = uc.inTx(ctx, func(ctx context.Context, tx repo.Tx) error {
		out, err := commandreceipt.Run(
			ctx,
			uc.commandReceipts,
			tx,
			input.CommandID,
			"agreement."+t.action,
			input,
			func() (Output, error) {
				applied = true
				if preflightErr != nil {
					return Output{}, preflightErr
				}

				return uc.mutateLifecycle(
					ctx,
					tx,
					input,
					t,
					reasonCodes,
					reference,
				)
			},
		)
		output = out
		return err
	})
	if err != nil {
		return Output{}, err
	}

	output.Replayed = !applied
	return output, nil
}

func (uc *UseCase) mutateLifecycle(
	ctx context.Context,
	tx repo.Tx,
	input LifecycleInput,
	t lifecycleTransition,
	reasonCodes []string,
	reference merchant.MerchantRef,
) (Output, error) {
	agreementQ := uc.agreements.Tx(tx)
	agreement, err := uc.lockAgreementForWrite(ctx, tx, input.AgreementID)
	if err != nil {
		return Output{}, fmt.Errorf("%s: lock agreement: %w", t.op, err)
	}

	if !slices.Contains(t.from, agreement.Status) || !agreement.Status.CanTransitionTo(t.to) {
		return Output{}, cerr.Conflict(fmt.Errorf("%s: agreement cannot move from %s to %s", t.op, agreement.Status, t.to))
	}

	now := uc.clock.Now().UTC()
	if t.requireWindowEnded && (agreement.ValidTo == nil || now.Before(*agreement.ValidTo)) {
		return Output{}, cerr.Conflict(fmt.Errorf("%s: agreement validity window has not ended", t.op))
	}

	decisionType, outcome := model.RestrictionDecisionType, model.RestrictedDecisionOutcome
	if t.requireAcceptance {
		if agreement.AgreementType == model.MerchantCooperationAgreementType {
			if err := uc.requireMerchantAttribution(ctx, tx, agreement, reference); err != nil {
				return Output{}, err
			}
		}

		accepted, err := agreementQ.ListAcceptances(ctx, agreement.ID)
		if err != nil {
			return Output{}, err
		}

		if !agreement.HasRequiredAcceptances(accepted) {
			return Output{}, cerr.Conflict(fmt.Errorf("%s: required acceptances are incomplete", t.op))
		}

		decisionType, outcome = model.EligibilityDecisionType, model.ApprovedDecisionOutcome
	}

	// Keep the Decision’s immutable idempotency identity independently of
	// the command receipt, which stores the exact response after commit.
	key, fingerprint, err := uc.identity(command{
		action:    t.action,
		targetID:  input.AgreementID.UUID(),
		commandID: input.CommandID,
		parts:     append([]string{input.Actor.String()}, reasonCodes...),
	})
	if err != nil {
		return Output{}, err
	}

	decisionsQ := uc.decisions.Tx(tx)
	decision, err := recordDecision(ctx, decisionsQ, decisionSpec{
		decisionType: decisionType,
		targetID:     agreement.ID,
		outcome:      outcome,
		reasonCodes:  reasonCodes,
		actorID:      input.Actor.UUID(),
		prior:        agreement.LastDecisionID,
		key:          key,
		fingerprint:  fingerprint,
		now:          now,
	})
	if err != nil {
		return Output{}, err
	}

	var updated model.Agreement
	if t.requireAcceptance {
		updated, err = uc.activateAcceptedAgreement(
			ctx,
			tx,
			agreement,
			decision.ID,
			now,
		)
	} else {
		updated, err = agreementQ.UpdateStatus(
			ctx,
			agreement.ID,
			t.to,
			&decision.ID,
			now,
		)
	}

	if err != nil {
		return Output{}, fmt.Errorf("%s: update agreement: %w", t.op, err)
	}

	return Output{Agreement: updated, Decision: &decision}, nil
}
