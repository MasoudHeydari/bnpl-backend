package businesspartnermembershipuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// RequestTermination starts the drain and captures the actual source state.
// Only an active membership loses purchase permission at this step.
func (uc *UseCase) RequestTermination(ctx context.Context, input MembershipInput) (Output, error) {
	return uc.moveTerminationRequest(ctx, input, false)
}

// CancelTermination restores only the persisted source status. It never
// clears an independent restriction or turns a suspension into activation.
func (uc *UseCase) CancelTermination(ctx context.Context, input MembershipInput) (Output, error) {
	return uc.moveTerminationRequest(ctx, input, true)
}

func (uc *UseCase) moveTerminationRequest(ctx context.Context, input MembershipInput, cancel bool) (Output, error) {
	name := "request_termination"
	if cancel {
		name = "cancel_termination"
	}

	return uc.runCommand(
		ctx,
		name,
		onMembership(input),
		false,
		func(ctx context.Context, tx repo.Tx, id decisionIdentity) (receiptResult, error) {
			locked, err := uc.lockMembership(ctx, tx, input.BusinessPartnerID, input.MembershipID)
			if err != nil {
				return receiptResult{}, err
			}

			membership := locked.membership
			active := model.ActiveBusinessPartnerMembershipStatus
			suspended := model.SuspendedBusinessPartnerMembershipStatus
			target := model.PendingTerminationBusinessPartnerMembershipStatus
			outcome := model.RestrictedDecisionOutcome
			reason := model.MembershipTerminationRequestedDecisionReason
			if cancel {
				if membership.Status != target || membership.TerminationPriorStatus == nil {
					return receiptResult{}, cerr.Conflict(fmt.Errorf("membership has no open termination request"))
				}

				target = *membership.TerminationPriorStatus
				if target != active && target != suspended {
					return receiptResult{}, cerr.InternalError(fmt.Errorf("invalid stored membership termination prior status"))
				}

				outcome = model.UnrestrictedDecisionOutcome
				reason = model.MembershipTerminationCancelledDecisionReason
				if target == active {
					if err := uc.partnerValidator.ValidatePartnerForCreditTx(ctx, tx, input.BusinessPartnerID); err != nil {
						return receiptResult{}, err
					}
				}
			} else if membership.Status != active && membership.Status != suspended {
				return receiptResult{}, transitionError(name, membership.Status, target)
			}

			now := uc.clock.Now().UTC()
			var decision *model.Decision
			var decisionID *model.DecisionID
			if membership.Status == active || target == active {
				decisionsQ := uc.decisions.Tx(tx)
				row, err := recordDecision(ctx, decisionsQ, decisionSpec{
					decisionType: model.RestrictionDecisionType, targetType: model.BusinessPartnerMembershipDecisionTargetType,
					targetID: membership.ID.UUID(), outcome: outcome, reasonCodes: []string{reason},
					actorID: input.ActorID, prior: membership.LastDecisionID, key: id.key, fingerprint: id.fingerprint, now: now,
				})
				if err != nil {
					return receiptResult{}, err
				}

				decision, decisionID = &row, &row.ID
			}

			membershipsQ := uc.memberships.Tx(tx)
			updated, err := membershipsQ.UpdateStatus(
				ctx,
				membership.ID,
				target,
				decisionID,
				now,
			)
			if err != nil {
				return receiptResult{}, err
			}

			return receiptResult{Result: Output{Membership: updated, Decision: decision}}, nil
		},
	)
}

// Terminate drains all obligations before closing an open membership. A
// prior organizational limit never becomes available on the personal scope.
func (uc *UseCase) Terminate(ctx context.Context, input MembershipInput) (Output, error) {
	const op = "businesspartnermembershipuc.UseCase.Terminate"
	return uc.runCommand(
		ctx,
		"terminate",
		onMembership(input),
		false,
		func(ctx context.Context, tx repo.Tx, id decisionIdentity) (receiptResult, error) {
			ownerQ := uc.creditOwners.Tx(tx)
			decisionQ := uc.decisions.Tx(tx)
			locked, err := uc.lockMembership(ctx, tx, input.BusinessPartnerID, input.MembershipID)
			if err != nil {
				return receiptResult{}, err
			}

			membership := locked.membership
			target := model.TerminatedBusinessPartnerMembershipStatus
			if !membership.Status.CanTransitionTo(target) {
				return receiptResult{}, transitionError(op, membership.Status, target)
			}

			obligations, err := ownerQ.CountOpenObligations(ctx, membership.CreditOwnerID)
			if err != nil {
				return receiptResult{}, fmt.Errorf("%s: count open obligations: %w", op, err)
			}

			now := uc.clock.Now().UTC()
			spec := decisionSpec{
				decisionType: model.MembershipDecisionType, targetType: model.BusinessPartnerMembershipDecisionTargetType,
				targetID: membership.ID.UUID(), outcome: model.ApprovedDecisionOutcome,
				reasonCodes: []string{model.MembershipTerminatedDecisionReason},
				actorID:     input.ActorID, prior: membership.LastDecisionID, key: id.key, fingerprint: id.fingerprint, now: now,
			}
			organizational := locked.state.IsOrganizational()
			if obligations.HasOpen() {
				spec.outcome = model.DeniedDecisionOutcome
				spec.reasonCodes = []string{model.MembershipTerminationDeniedOpenObligationsDecisionReason}
			} else if organizational {
				spec.reasonCodes = append(spec.reasonCodes, model.MembershipCreditAccountsExpiredDecisionReason)
			}

			decision, err := recordDecision(ctx, decisionQ, spec)
			if err != nil {
				return receiptResult{}, err
			}

			if obligations.HasOpen() {
				return receiptResult{Result: Output{Membership: membership, Decision: &decision}, OpenObligations: &obligations}, nil
			}

			scope := locked.state.ActiveScope
			if organizational {
				// Membership termination and its historical credit expiry have
				// one business result; no extra synthetic Decision is needed.
				if _, err := ownerQ.ExpireCreditAccounts(ctx, membership.CreditOwnerID, now); err != nil {
					return receiptResult{}, fmt.Errorf("%s: expire credit accounts: %w", op, err)
				}

				scope = personalScope()
			}

			membershipsQ2 := uc.memberships.Tx(tx)
			updated, err := membershipsQ2.UpdateStatus(
				ctx,
				membership.ID,
				target,
				&decision.ID,
				now,
			)
			if err != nil {
				return receiptResult{}, err
			}

			if err := restoreScope(
				ctx,
				ownerQ,
				membership.CreditOwnerID,
				scope,
				nil,
			); err != nil {
				return receiptResult{}, err
			}

			return receiptResult{Result: Output{Membership: updated, Decision: &decision}}, nil
		},
	)
}
