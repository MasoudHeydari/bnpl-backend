package businesspartnermembershipuc

import (
	"context"
	"fmt"
	"slices"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// decidedTransition describes a membership status change that records one
// Decision and leaves the credit scope untouched.
type decidedTransition struct {
	op           string
	action       string
	from         []model.BusinessPartnerMembershipStatus
	to           model.BusinessPartnerMembershipStatus
	decisionType model.DecisionType
	outcome      model.DecisionOutcome
	reasonCode   string
}

// Suspend blocks organizational purchases of an active membership. The
// membership stays open, so the owner can neither draw personal credit nor
// join another partner. A restriction Decision records the suspension.
func (uc *UseCase) Suspend(ctx context.Context, input MembershipInput) (Output, error) {
	return uc.applyDecidedTransition(ctx, input, decidedTransition{
		op:     "businesspartnermembershipuc.UseCase.Suspend",
		action: "suspend",
		from: []model.BusinessPartnerMembershipStatus{
			model.ActiveBusinessPartnerMembershipStatus,
		},
		to:           model.SuspendedBusinessPartnerMembershipStatus,
		decisionType: model.RestrictionDecisionType,
		outcome:      model.RestrictedDecisionOutcome,
		reasonCode:   model.MembershipSuspendedDecisionReason,
	})
}

// Reactivate clears the membership suspension only.
//
// It deliberately does not read or modify customer restrictions: collections
// and other credit usage restrictions keep blocking new credit through their
// own guard after the membership is active again.
func (uc *UseCase) Reactivate(ctx context.Context, input MembershipInput) (Output, error) {
	return uc.applyDecidedTransition(ctx, input, decidedTransition{
		op:     "businesspartnermembershipuc.UseCase.Reactivate",
		action: "reactivate",
		from: []model.BusinessPartnerMembershipStatus{
			model.SuspendedBusinessPartnerMembershipStatus,
		},
		to:           model.ActiveBusinessPartnerMembershipStatus,
		decisionType: model.RestrictionDecisionType,
		outcome:      model.UnrestrictedDecisionOutcome,
		reasonCode:   model.MembershipReactivatedDecisionReason,
	})
}

// applyDecidedTransition applies a Decision-backed status change idempotently.
func (uc *UseCase) applyDecidedTransition(
	ctx context.Context,
	input MembershipInput,
	t decidedTransition,
) (Output, error) {
	reactivate := t.to == model.ActiveBusinessPartnerMembershipStatus
	return uc.runCommand(
		ctx,
		t.action,
		onMembership(input),
		reactivate,
		func(ctx context.Context, tx repo.Tx, id decisionIdentity) (receiptResult, error) {
			membershipQ := uc.memberships.Tx(tx)
			locked, err := uc.lockMembership(ctx, tx, input.BusinessPartnerID, input.MembershipID)
			if err != nil {
				return receiptResult{}, err
			}

			membership := locked.membership
			if !slices.Contains(t.from, membership.Status) || !membership.Status.CanTransitionTo(t.to) {
				return receiptResult{}, transitionError(t.op, membership.Status, t.to)
			}

			if reactivate {
				if err := requireEligibility(
					ctx,
					membershipQ,
					membership.EligibilityDecisionID,
					membership.BusinessPartnerID,
					membership.CreditOwnerID,
					membership.ID,
				); err != nil {
					return receiptResult{}, err
				}

				if err := uc.partnerValidator.ValidatePartnerForCreditTx(ctx, tx, input.BusinessPartnerID); err != nil {
					return receiptResult{}, err
				}
			}

			now := uc.clock.Now().UTC()
			decisionsQ := uc.decisions.Tx(tx)
			decision, err := recordDecision(ctx, decisionsQ, decisionSpec{
				decisionType: t.decisionType, targetType: model.BusinessPartnerMembershipDecisionTargetType,
				targetID: membership.ID.UUID(), outcome: t.outcome, reasonCodes: []string{t.reasonCode},
				actorID: input.ActorID, prior: membership.LastDecisionID, key: id.key, fingerprint: id.fingerprint, now: now,
			})
			if err != nil {
				return receiptResult{}, err
			}

			updated, err := membershipQ.UpdateStatus(
				ctx,
				membership.ID,
				t.to,
				&decision.ID,
				now,
			)
			if err != nil {
				return receiptResult{}, fmt.Errorf("%s: update membership: %w", t.op, err)
			}

			return receiptResult{Result: Output{Membership: updated, Decision: &decision}}, nil
		},
	)
}
