package businesspartnermembershipuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Activate promotes a pending membership with its original, consumed
// approval. It expires prior capacity and moves scope only after all
// obligations are settled and the local guarantee is revalidated.
func (uc *UseCase) Activate(ctx context.Context, input MembershipInput) (Output, error) {
	const op = "businesspartnermembershipuc.UseCase.Activate"
	return uc.runCommand(
		ctx,
		"activate",
		onMembership(input),
		true,
		func(ctx context.Context, tx repo.Tx, id decisionIdentity) (receiptResult, error) {
			locked, err := uc.lockMembership(ctx, tx, input.BusinessPartnerID, input.MembershipID)
			if err != nil {
				return receiptResult{}, err
			}

			membership := locked.membership
			if membership.Status != model.PendingBusinessPartnerMembershipStatus {
				return receiptResult{}, transitionError(op, membership.Status, model.ActiveBusinessPartnerMembershipStatus)
			}

			membershipQ := uc.memberships.Tx(tx)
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

			ownerQ := uc.creditOwners.Tx(tx)
			obligations, err := ownerQ.CountOpenObligations(ctx, membership.CreditOwnerID)
			if err != nil {
				return receiptResult{}, fmt.Errorf("%s: count open obligations: %w", op, err)
			}

			now := uc.clock.Now().UTC()
			spec := decisionSpec{
				decisionType: model.MembershipDecisionType, targetType: model.BusinessPartnerMembershipDecisionTargetType,
				targetID: membership.ID.UUID(), outcome: model.ApprovedDecisionOutcome,
				reasonCodes: []string{model.MembershipActivatedDecisionReason},
				actorID:     input.ActorID, prior: membership.LastDecisionID, key: id.key, fingerprint: id.fingerprint, now: now,
			}
			if obligations.HasOpen() {
				spec.outcome = model.DeniedDecisionOutcome
				spec.reasonCodes = []string{model.MembershipActivationDeniedOpenObligationsDecisionReason}
			}

			decisionsQ := uc.decisions.Tx(tx)
			decision, err := recordDecision(ctx, decisionsQ, spec)
			if err != nil {
				return receiptResult{}, err
			}

			if obligations.HasOpen() {
				return receiptResult{Result: Output{Membership: membership, Decision: &decision}, OpenObligations: &obligations}, nil
			}

			if _, err := ownerQ.ExpireCreditAccounts(ctx, membership.CreditOwnerID, now); err != nil {
				return receiptResult{}, fmt.Errorf("%s: expire credit accounts: %w", op, err)
			}

			updated, err := membershipQ.UpdateStatus(
				ctx,
				membership.ID,
				model.ActiveBusinessPartnerMembershipStatus,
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
				organizationalScope(),
				&updated.ID,
			); err != nil {
				return receiptResult{}, err
			}

			return receiptResult{Result: Output{Membership: updated, Decision: &decision}}, nil
		},
	)
}

// Transfer creates an active membership and consumes its approval in the
// scope-changing transaction. The receipt pins the membership created here,
// even after it terminates and the same owner opens a different membership.
func (uc *UseCase) Transfer(ctx context.Context, input TransferInput) (Output, error) {
	const op = "businesspartnermembershipuc.UseCase.Transfer"

	c := membershipCommand{ID: input.CommandID, Actor: input.ActorID, Partner: input.BusinessPartnerID, Target: input.CreditOwnerID.UUID(), Eligibility: input.EligibilityDecisionID}
	if input.EligibilityDecisionID.IsZero() {
		return Output{}, cerr.InvalidArgument(fmt.Errorf("eligibility decision is required"))
	}

	return uc.runCommand(
		ctx,
		"transfer_to_organizational",
		c,
		true,
		func(ctx context.Context, tx repo.Tx, id decisionIdentity) (receiptResult, error) {
			ownerQ := uc.creditOwners.Tx(tx)
			membershipQ := uc.memberships.Tx(tx)
			state, err := ownerQ.LockCreditState(ctx, input.CreditOwnerID)
			if err != nil {
				return receiptResult{}, fmt.Errorf("%s: lock credit owner: %w", op, err)
			}

			if state.HasOpenMembership() || state.IsOrganizational() {
				return receiptResult{}, cerr.Conflict(fmt.Errorf("credit owner already has an open membership"))
			}

			if err := requireEligibility(
				ctx,
				membershipQ,
				input.EligibilityDecisionID,
				input.BusinessPartnerID,
				input.CreditOwnerID,
				model.BusinessPartnerMembershipID{},
			); err != nil {
				return receiptResult{}, err
			}

			if err := uc.partnerValidator.ValidatePartnerForCreditTx(ctx, tx, input.BusinessPartnerID); err != nil {
				return receiptResult{}, err
			}

			obligations, err := ownerQ.CountOpenObligations(ctx, input.CreditOwnerID)
			if err != nil {
				return receiptResult{}, fmt.Errorf("%s: count open obligations: %w", op, err)
			}

			now := uc.clock.Now().UTC()
			spec := decisionSpec{
				decisionType: model.CreditScopeDecisionType, targetType: model.CreditOwnerDecisionTargetType,
				targetID: input.CreditOwnerID.UUID(), outcome: model.ApprovedDecisionOutcome,
				reasonCodes: []string{model.CreditScopeTransferredToOrganizationalDecisionReason},
				actorID:     input.ActorID, prior: &input.EligibilityDecisionID, key: id.key, fingerprint: id.fingerprint, now: now,
			}
			if obligations.HasOpen() {
				spec.outcome = model.DeniedDecisionOutcome
				spec.reasonCodes = []string{model.CreditScopeTransferDeniedOpenObligationsDecisionReason}
			}

			decisionsQ := uc.decisions.Tx(tx)
			decision, err := recordDecision(ctx, decisionsQ, spec)
			if err != nil {
				return receiptResult{}, err
			}

			if obligations.HasOpen() {
				return receiptResult{Result: Output{Decision: &decision}, OpenObligations: &obligations}, nil
			}

			if _, err := ownerQ.ExpireCreditAccounts(ctx, input.CreditOwnerID, now); err != nil {
				return receiptResult{}, fmt.Errorf("%s: expire credit accounts: %w", op, err)
			}

			membership, err := membershipQ.Insert(
				ctx,
				input.BusinessPartnerID,
				input.CreditOwnerID,
				model.ActiveBusinessPartnerMembershipStatus,
				input.EligibilityDecisionID,
				&decision.ID,
				now,
				now,
			)
			if err != nil {
				return receiptResult{}, err
			}

			if err := restoreScope(
				ctx,
				ownerQ,
				input.CreditOwnerID,
				organizationalScope(),
				&membership.ID,
			); err != nil {
				return receiptResult{}, err
			}

			return receiptResult{Result: Output{Membership: membership, Decision: &decision}}, nil
		},
	)
}
