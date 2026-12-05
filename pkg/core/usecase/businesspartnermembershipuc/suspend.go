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
	err := validateMembershipInput(t.op, input)
	if err != nil {
		return Output{}, err
	}

	key, fingerprint, err := uc.identity(command{
		action:    t.action,
		targetID:  input.MembershipID.UUID(),
		commandID: input.CommandID,
		parts:     []string{input.BusinessPartnerID.String()},
	})
	if err != nil {
		return Output{}, err
	}

	var output Output

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			membershipQ := uc.memberships.Tx(tx)
			decisionQ := uc.decisions.Tx(tx)

			locked, err := uc.lockMembership(ctx, tx, input.BusinessPartnerID, input.MembershipID)
			if err != nil {
				return err
			}

			replay, found, err := findReplay(ctx, decisionQ, key, fingerprint)
			if err != nil {
				return err
			}

			if found {
				output = Output{Membership: locked.membership, Decision: &replay, Replayed: true}

				return nil
			}

			membership := locked.membership
			if !slices.Contains(t.from, membership.Status) || !membership.Status.CanTransitionTo(t.to) {
				return transitionError(t.op, membership.Status, t.to)
			}

			now := uc.clock.Now().UTC()

			decision, err := recordDecision(ctx, decisionQ, decisionSpec{
				decisionType: t.decisionType,
				targetType:   model.BusinessPartnerMembershipDecisionTargetType,
				targetID:     membership.ID.UUID(),
				outcome:      t.outcome,
				reasonCodes:  []string{t.reasonCode},
				actorID:      input.ActorID,
				prior:        membership.LastDecisionID,
				key:          key,
				fingerprint:  fingerprint,
				now:          now,
			})
			if err != nil {
				return err
			}

			updated, err := membershipQ.UpdateStatus(ctx, membership.ID, t.to, &decision.ID, now)
			if err != nil {
				return fmt.Errorf("%s: update membership: %w", t.op, err)
			}

			output = Output{Membership: updated, Decision: &decision}

			return nil
		})
	})
	if err != nil {
		return Output{}, err
	}

	return output, nil
}
