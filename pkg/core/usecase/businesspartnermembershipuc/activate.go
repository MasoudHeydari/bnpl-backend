package businesspartnermembershipuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Activate moves a pending membership to active and puts the credit owner in
// organizational scope.
//
// The partner, its Identity organization, and its guarantee are validated
// before the transaction starts and any failure stops activation. Inside the
// transaction the owner's active credit accounts are expired so personal and
// organizational credit are never active together; open personal obligations
// block activation (use a scope transfer only after they are settled).
func (uc *UseCase) Activate(ctx context.Context, input MembershipInput) (Output, error) {
	const op = "businesspartnermembershipuc.UseCase.Activate"

	err := validateMembershipInput(op, input)
	if err != nil {
		return Output{}, err
	}

	key, fingerprint, err := uc.identity(command{
		action:    "activate",
		targetID:  input.MembershipID.UUID(),
		commandID: input.CommandID,
		parts:     []string{input.BusinessPartnerID.String()},
	})
	if err != nil {
		return Output{}, err
	}

	_, err = uc.partnerValidator.ValidatePartnerForCredit(ctx, input.BusinessPartnerID)
	if err != nil {
		return Output{}, fmt.Errorf("%s: validate partner: %w", op, err)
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
					denied = cerr.Conflict(fmt.Errorf("%s: activation was denied because of open obligations", op))
				}

				output = Output{Membership: locked.membership, Decision: &replay, Replayed: true}

				return nil
			}

			membership := locked.membership
			if membership.Status != model.PendingBusinessPartnerMembershipStatus {
				return transitionError(op, membership.Status, model.ActiveBusinessPartnerMembershipStatus)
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
					reasonCodes:  []string{model.MembershipActivationDeniedOpenObligationsDecisionReason},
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

			decision, err := recordDecision(ctx, decisionQ, decisionSpec{
				decisionType: model.EligibilityDecisionType,
				targetType:   model.BusinessPartnerMembershipDecisionTargetType,
				targetID:     membership.ID.UUID(),
				outcome:      model.ApprovedDecisionOutcome,
				reasonCodes:  []string{model.MembershipActivatedDecisionReason},
				actorID:      input.ActorID,
				prior:        membership.LastDecisionID,
				key:          key,
				fingerprint:  fingerprint,
				now:          now,
			})
			if err != nil {
				return err
			}

			_, err = ownerQ.ExpireCreditAccounts(ctx, membership.CreditOwnerID, now)
			if err != nil {
				return fmt.Errorf("%s: expire credit accounts: %w", op, err)
			}

			updated, err := membershipQ.UpdateStatus(
				ctx,
				membership.ID,
				model.ActiveBusinessPartnerMembershipStatus,
				&decision.ID,
				now,
			)
			if err != nil {
				return fmt.Errorf("%s: update membership: %w", op, err)
			}

			err = restoreScope(ctx, ownerQ, membership.CreditOwnerID, organizationalScope(), &updated.ID)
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

// Transfer moves a credit owner from personal to organizational scope in one
// transaction: it creates an active membership, expires the personal credit
// accounts, and sets the organizational scope. The owner is never in both
// scopes.
//
// Partner, Identity, and guarantee validation run before the transaction.
// Open personal obligations deny the transfer; the denial is recorded as a
// Decision and reported as a conflict.
func (uc *UseCase) Transfer(ctx context.Context, input TransferInput) (Output, error) {
	const op = "businesspartnermembershipuc.UseCase.Transfer"

	if input.BusinessPartnerID.IsZero() || input.CreditOwnerID.IsZero() || input.EligibilityDecisionID.IsZero() {
		return Output{}, cerr.InvalidArgument(
			fmt.Errorf("%s: business partner, credit owner and eligibility decision are required", op),
		)
	}

	key, fingerprint, err := uc.identity(command{
		action:    "transfer-to-organizational",
		targetID:  input.CreditOwnerID.UUID(),
		commandID: input.CommandID,
		parts: []string{
			input.BusinessPartnerID.String(),
			input.EligibilityDecisionID.String(),
		},
	})
	if err != nil {
		return Output{}, err
	}

	_, err = uc.partnerValidator.ValidatePartnerForCredit(ctx, input.BusinessPartnerID)
	if err != nil {
		return Output{}, fmt.Errorf("%s: validate partner: %w", op, err)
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

			state, err := ownerQ.LockCreditState(ctx, input.CreditOwnerID)
			if err != nil {
				return fmt.Errorf("%s: lock credit owner: %w", op, err)
			}

			replay, found, err := findReplay(ctx, decisionQ, key, fingerprint)
			if err != nil {
				return err
			}

			if found {
				return uc.replayTransfer(ctx, op, membershipQ, state, replay, &output, &denied)
			}

			if state.HasOpenMembership() || state.IsOrganizational() {
				return cerr.Conflict(fmt.Errorf("%s: credit owner already has an open membership", op))
			}

			eligibility, err := decisionQ.GetByID(ctx, input.EligibilityDecisionID)
			if err != nil {
				return fmt.Errorf("%s: load eligibility decision: %w", op, err)
			}

			if eligibility.Type != model.EligibilityDecisionType ||
				eligibility.Outcome != model.ApprovedDecisionOutcome ||
				eligibility.TargetType != model.CreditOwnerDecisionTargetType ||
				eligibility.TargetID != input.CreditOwnerID.UUID() {
				return cerr.Conflict(
					fmt.Errorf("%s: an approved eligibility decision for the credit owner is required", op),
				)
			}

			now := uc.clock.Now().UTC()

			obligations, err := ownerQ.CountOpenObligations(ctx, input.CreditOwnerID)
			if err != nil {
				return fmt.Errorf("%s: count open obligations: %w", op, err)
			}

			if obligations.HasOpen() {
				decision, err := recordDecision(ctx, decisionQ, decisionSpec{
					decisionType: model.CreditScopeDecisionType,
					targetType:   model.CreditOwnerDecisionTargetType,
					targetID:     input.CreditOwnerID.UUID(),
					outcome:      model.DeniedDecisionOutcome,
					reasonCodes:  []string{model.CreditScopeTransferDeniedOpenObligationsDecisionReason},
					actorID:      input.ActorID,
					prior:        &input.EligibilityDecisionID,
					key:          key,
					fingerprint:  fingerprint,
					now:          now,
				})
				if err != nil {
					return err
				}

				output = Output{Decision: &decision}
				denied = openObligationsError(op, obligations)

				// Commit the denial Decision; the conflict is returned after.
				return nil
			}

			decision, err := recordDecision(ctx, decisionQ, decisionSpec{
				decisionType: model.CreditScopeDecisionType,
				targetType:   model.CreditOwnerDecisionTargetType,
				targetID:     input.CreditOwnerID.UUID(),
				outcome:      model.ApprovedDecisionOutcome,
				reasonCodes:  []string{model.CreditScopeTransferredToOrganizationalDecisionReason},
				actorID:      input.ActorID,
				prior:        &input.EligibilityDecisionID,
				key:          key,
				fingerprint:  fingerprint,
				now:          now,
			})
			if err != nil {
				return err
			}

			_, err = ownerQ.ExpireCreditAccounts(ctx, input.CreditOwnerID, now)
			if err != nil {
				return fmt.Errorf("%s: expire personal credit accounts: %w", op, err)
			}

			membership, err := membershipQ.Insert(
				ctx,
				input.BusinessPartnerID,
				input.CreditOwnerID,
				model.ActiveBusinessPartnerMembershipStatus,
				&decision.ID,
				now,
				now,
			)
			if err != nil {
				return fmt.Errorf("%s: insert membership: %w", op, err)
			}

			err = restoreScope(ctx, ownerQ, input.CreditOwnerID, organizationalScope(), &membership.ID)
			if err != nil {
				return err
			}

			output = Output{Membership: membership, Decision: &decision}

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

// replayTransfer resolves a repeated transfer command from its stored Decision.
func (uc *UseCase) replayTransfer(
	ctx context.Context,
	op string,
	membershipQ repo.BusinessPartnerMembershipTxQueryer,
	state model.CreditOwnerCreditState,
	replay model.Decision,
	output *Output,
	denied *error,
) error {
	if replay.Outcome == model.DeniedDecisionOutcome {
		*denied = cerr.Conflict(fmt.Errorf("%s: transfer was denied because of open obligations", op))
		*output = Output{Decision: &replay, Replayed: true}

		return nil
	}

	if state.OpenMembershipID == nil {
		return cerr.Conflict(fmt.Errorf("%s: transferred membership is no longer open", op))
	}

	membership, err := membershipQ.GetByID(ctx, *state.OpenMembershipID)
	if err != nil {
		return fmt.Errorf("%s: load membership: %w", op, err)
	}

	*output = Output{Membership: membership, Decision: &replay, Replayed: true}

	return nil
}
