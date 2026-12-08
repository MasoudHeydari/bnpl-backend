package agreementuc

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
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
	Actor model.SubjectID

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

	key, fingerprint, err := uc.identity(command{
		action:    t.action,
		targetID:  input.AgreementID.UUID(),
		commandID: input.CommandID,
		parts:     []string{strings.Join(reasonCodes, ",")},
	})
	if err != nil {
		return Output{}, err
	}

	var output Output

	err = uc.inTx(ctx, func(ctx context.Context, tx repo.Tx) error {
		agreementQ := uc.agreements.Tx(tx)
		decisionQ := uc.decisions.Tx(tx)

		agreement, err := uc.lockAgreementForWrite(ctx, tx, input.AgreementID)
		if err != nil {
			return fmt.Errorf("%s: lock agreement: %w", t.op, err)
		}

		replay, found, err := findReplay(ctx, decisionQ, key, fingerprint)
		if err != nil {
			return err
		}

		if found {
			output = Output{Agreement: agreement, Decision: &replay, Replayed: true}

			return nil
		}

		if !slices.Contains(t.from, agreement.Status) || !agreement.Status.CanTransitionTo(t.to) {
			return cerr.Conflict(
				fmt.Errorf("%s: agreement cannot move from %s to %s", t.op, agreement.Status, t.to),
			)
		}

		now := uc.clock.Now().UTC()

		if t.requireWindowEnded && (agreement.ValidTo == nil || now.Before(*agreement.ValidTo)) {
			return cerr.Conflict(fmt.Errorf("%s: agreement validity window has not ended", t.op))
		}

		decision, err := recordDecision(ctx, decisionQ, decisionSpec{
			decisionType: model.RestrictionDecisionType,
			targetID:     agreement.ID,
			outcome:      model.RestrictedDecisionOutcome,
			reasonCodes:  reasonCodes,
			actorID:      input.Actor.UUID(),
			prior:        agreement.LastDecisionID,
			key:          key,
			fingerprint:  fingerprint,
			now:          now,
		})
		if err != nil {
			return err
		}

		updated, err := agreementQ.UpdateStatus(ctx, agreement.ID, t.to, &decision.ID, now)
		if err != nil {
			return fmt.Errorf("%s: update agreement: %w", t.op, err)
		}

		output = Output{Agreement: updated, Decision: &decision}

		return nil
	})
	if err != nil {
		return Output{}, err
	}

	return output, nil
}
