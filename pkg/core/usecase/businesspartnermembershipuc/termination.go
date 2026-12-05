package businesspartnermembershipuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// RequestTermination starts the termination drain of an active or suspended
// membership. Purchases stay blocked while it is pending. The command is
// naturally idempotent: a membership already pending termination is returned
// unchanged.
func (uc *UseCase) RequestTermination(ctx context.Context, input MembershipInput) (Output, error) {
	const op = "businesspartnermembershipuc.UseCase.RequestTermination"

	return uc.moveStatus(ctx, op, input, func(
		membership model.BusinessPartnerMembership,
	) (model.BusinessPartnerMembershipStatus, bool, error) {
		switch membership.Status {
		case model.PendingTerminationBusinessPartnerMembershipStatus:
			return membership.Status, true, nil

		case model.ActiveBusinessPartnerMembershipStatus,
			model.SuspendedBusinessPartnerMembershipStatus:
			return model.PendingTerminationBusinessPartnerMembershipStatus, false, nil

		default:
			return "", false, transitionError(op, membership.Status, model.PendingTerminationBusinessPartnerMembershipStatus)
		}
	})
}

// CancelTermination withdraws a termination request and restores the explicit
// prior status (active or suspended). A membership already in the restore
// status is returned unchanged.
func (uc *UseCase) CancelTermination(ctx context.Context, input CancelTerminationInput) (Output, error) {
	const op = "businesspartnermembershipuc.UseCase.CancelTermination"

	if input.RestoreStatus != model.ActiveBusinessPartnerMembershipStatus &&
		input.RestoreStatus != model.SuspendedBusinessPartnerMembershipStatus {
		return Output{}, cerr.InvalidArgument(
			fmt.Errorf("%s: restore status must be active or suspended", op),
		)
	}

	return uc.moveStatus(ctx, op, input.MembershipInput, func(
		membership model.BusinessPartnerMembership,
	) (model.BusinessPartnerMembershipStatus, bool, error) {
		switch membership.Status {
		case input.RestoreStatus:
			return membership.Status, true, nil

		case model.PendingTerminationBusinessPartnerMembershipStatus:
			return input.RestoreStatus, false, nil

		default:
			return "", false, transitionError(op, membership.Status, input.RestoreStatus)
		}
	})
}

// moveStatus applies a Decision-free status change chosen by plan. The plan
// returns the target status and whether the membership is already there.
func (uc *UseCase) moveStatus(
	ctx context.Context,
	op string,
	input MembershipInput,
	plan func(model.BusinessPartnerMembership) (model.BusinessPartnerMembershipStatus, bool, error),
) (Output, error) {
	err := validateMembershipInput(op, input)
	if err != nil {
		return Output{}, err
	}

	var output Output

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			membershipQ := uc.memberships.Tx(tx)

			locked, err := uc.lockMembership(ctx, tx, input.BusinessPartnerID, input.MembershipID)
			if err != nil {
				return err
			}

			target, unchanged, err := plan(locked.membership)
			if err != nil {
				return err
			}

			if unchanged {
				output = Output{Membership: locked.membership, Replayed: true}

				return nil
			}

			if !locked.membership.Status.CanTransitionTo(target) {
				return transitionError(op, locked.membership.Status, target)
			}

			updated, err := membershipQ.UpdateStatus(
				ctx,
				locked.membership.ID,
				target,
				nil,
				uc.clock.Now().UTC(),
			)
			if err != nil {
				return fmt.Errorf("%s: update membership: %w", op, err)
			}

			output = Output{Membership: updated}

			return nil
		})
	})
	if err != nil {
		return Output{}, err
	}

	return output, nil
}

// Terminate closes a membership and returns the owner to the personal scope.
//
// Termination requires that the owner has no open obligations: contracts,
// unpaid installments (including future ones), or unresolved payment attempts.
// When obligations remain, a denial Decision is recorded and the command
// fails with a conflict. Otherwise the organizational credit accounts expire
// with their own Decision and the organizational scope is cleared; credit then
// reads as not assigned.
func (uc *UseCase) Terminate(ctx context.Context, input MembershipInput) (Output, error) {
	const op = "businesspartnermembershipuc.UseCase.Terminate"

	err := validateMembershipInput(op, input)
	if err != nil {
		return Output{}, err
	}

	key, fingerprint, err := uc.identity(command{
		action:    "terminate",
		targetID:  input.MembershipID.UUID(),
		commandID: input.CommandID,
		parts:     []string{input.BusinessPartnerID.String()},
	})
	if err != nil {
		return Output{}, err
	}

	var (
		output Output
		denied error
	)

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			ownerQ := uc.creditOwners.Tx(tx)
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
				if replay.Outcome == model.DeniedDecisionOutcome {
					denied = cerr.Conflict(fmt.Errorf("%s: termination was denied because of open obligations", op))
				}

				output = Output{Membership: locked.membership, Decision: &replay, Replayed: true}

				return nil
			}

			membership := locked.membership
			if !membership.Status.CanTransitionTo(model.TerminatedBusinessPartnerMembershipStatus) {
				return transitionError(op, membership.Status, model.TerminatedBusinessPartnerMembershipStatus)
			}

			now := uc.clock.Now().UTC()

			obligations, err := ownerQ.CountOpenObligations(ctx, membership.CreditOwnerID)
			if err != nil {
				return fmt.Errorf("%s: count open obligations: %w", op, err)
			}

			if obligations.HasOpen() {
				decision, err := recordDecision(ctx, decisionQ, decisionSpec{
					decisionType: model.MembershipDecisionType,
					targetType:   model.BusinessPartnerMembershipDecisionTargetType,
					targetID:     membership.ID.UUID(),
					outcome:      model.DeniedDecisionOutcome,
					reasonCodes:  []string{model.MembershipTerminationDeniedOpenObligationsDecisionReason},
					actorID:      input.ActorID,
					prior:        membership.LastDecisionID,
					key:          key,
					fingerprint:  fingerprint,
					now:          now,
				})
				if err != nil {
					return err
				}

				output = Output{Membership: membership, Decision: &decision}
				denied = openObligationsError(op, obligations)

				// Commit the denial Decision; the conflict is returned after.
				return nil
			}

			reasonCodes := []string{model.MembershipTerminatedDecisionReason}
			organizational := locked.state.IsOrganizational()

			if organizational {
				reasonCodes = append(reasonCodes, model.MembershipCreditAccountsExpiredDecisionReason)
			}

			decision, err := recordDecision(ctx, decisionQ, decisionSpec{
				decisionType: model.MembershipDecisionType,
				targetType:   model.BusinessPartnerMembershipDecisionTargetType,
				targetID:     membership.ID.UUID(),
				outcome:      model.ApprovedDecisionOutcome,
				reasonCodes:  reasonCodes,
				actorID:      input.ActorID,
				prior:        membership.LastDecisionID,
				key:          key,
				fingerprint:  fingerprint,
				now:          now,
			})
			if err != nil {
				return err
			}

			scope := locked.state.ActiveScope

			if organizational {
				expired, err := ownerQ.ExpireCreditAccounts(ctx, membership.CreditOwnerID, now)
				if err != nil {
					return fmt.Errorf("%s: expire credit accounts: %w", op, err)
				}

				if len(expired) > 0 {
					_, err = recordDecision(ctx, decisionQ, decisionSpec{
						decisionType: model.CreditLimitDecisionType,
						targetType:   model.CreditOwnerDecisionTargetType,
						targetID:     membership.CreditOwnerID.UUID(),
						outcome:      model.DeniedDecisionOutcome,
						reasonCodes:  []string{model.MembershipCreditAccountsExpiredDecisionReason},
						actorID:      input.ActorID,
						prior:        &decision.ID,
						key:          key + ":expire",
						fingerprint:  fingerprint,
						now:          now,
					})
					if err != nil {
						return err
					}
				}

				scope = personalScope()
			}

			updated, err := membershipQ.UpdateStatus(
				ctx,
				membership.ID,
				model.TerminatedBusinessPartnerMembershipStatus,
				&decision.ID,
				now,
			)
			if err != nil {
				return fmt.Errorf("%s: update membership: %w", op, err)
			}

			err = restoreScope(ctx, ownerQ, membership.CreditOwnerID, scope, nil)
			if err != nil {
				return err
			}

			output = Output{Membership: updated, Decision: &decision}

			return nil
		})
	})
	if err != nil {
		return Output{}, err
	}

	if denied != nil {
		return Output{}, denied
	}

	return output, nil
}
