package businesspartnermembershipuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Submit creates a pending membership and consumes its exact eligibility.
// The durable receipt, not the current status, makes a replay idempotent.
func (uc *UseCase) Submit(ctx context.Context, input SubmitInput) (Output, error) {
	const op = "businesspartnermembershipuc.UseCase.Submit"

	c := membershipCommand{ID: input.CommandID, Actor: input.ActorID, Partner: input.BusinessPartnerID, Target: input.CreditOwnerID.UUID(), Eligibility: input.EligibilityDecisionID}
	if input.EligibilityDecisionID.IsZero() {
		return Output{}, cerr.InvalidArgument(fmt.Errorf("eligibility decision is required"))
	}

	return uc.runCommand(
		ctx,
		"submit",
		c,
		false,
		func(ctx context.Context, tx repo.Tx, _ decisionIdentity) (receiptResult, error) {
			ownerQ := uc.creditOwners.Tx(tx)
			membershipQ := uc.memberships.Tx(tx)
			state, err := ownerQ.LockCreditState(ctx, input.CreditOwnerID)
			if err != nil {
				return receiptResult{}, fmt.Errorf("%s: lock credit owner: %w", op, err)
			}

			partnersQ := uc.partners.Tx(tx)
			partner, err := partnersQ.LockByID(ctx, input.BusinessPartnerID)
			if err != nil {
				return receiptResult{}, fmt.Errorf("%s: lock business partner: %w", op, err)
			}

			if partner.Status != model.ActiveBusinessPartnerStatus {
				return receiptResult{}, cerr.Conflict(fmt.Errorf("business partner is not active"))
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

			if state.HasOpenMembership() {
				return receiptResult{}, cerr.Conflict(fmt.Errorf("credit owner already has an open membership"))
			}

			now := uc.clock.Now().UTC()
			membership, err := membershipQ.Insert(
				ctx,
				input.BusinessPartnerID,
				input.CreditOwnerID,
				model.PendingBusinessPartnerMembershipStatus,
				input.EligibilityDecisionID,
				&input.EligibilityDecisionID,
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
				state.ActiveScope,
				&membership.ID,
			); err != nil {
				return receiptResult{}, err
			}

			return receiptResult{Result: Output{Membership: membership}}, nil
		},
	)
}

// SubmitInput requests a pending membership for a credit owner.
type SubmitInput struct {
	// BusinessPartnerID is the sponsoring business partner.
	BusinessPartnerID model.BusinessPartnerID

	// CreditOwnerID is the legal person joining the partner.
	CreditOwnerID model.CreditOwnerID

	// EligibilityDecisionID is an approved eligibility Decision targeting the
	// credit owner. A membership may only be submitted after approval.
	EligibilityDecisionID model.DecisionID
	CommandID             uuid.UUID
	ActorID               uuid.UUID
}
