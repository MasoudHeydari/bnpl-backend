package businesspartnermembershipuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ApproveEligibility records a one-use approval for this exact owner/partner
// pair. There is intentionally no implicit expiry; the Decision is immutable.
func (uc *UseCase) ApproveEligibility(ctx context.Context, input ApproveEligibilityInput) (Output, error) {
	const op = "businesspartnermembershipuc.UseCase.ApproveEligibility"

	c := membershipCommand{ID: input.CommandID, Actor: input.ActorID, Partner: input.BusinessPartnerID, Target: input.CreditOwnerID.UUID()}
	return uc.runCommand(
		ctx,
		"approve_eligibility",
		c,
		true,
		func(ctx context.Context, tx repo.Tx, id decisionIdentity) (receiptResult, error) {
			creditOwnersQ := uc.creditOwners.Tx(tx)
			if _, err := creditOwnersQ.LockCreditState(ctx, input.CreditOwnerID); err != nil {
				return receiptResult{}, fmt.Errorf("%s: lock credit owner: %w", op, err)
			}

			if err := uc.partnerValidator.ValidatePartnerForCreditTx(ctx, tx, input.BusinessPartnerID); err != nil {
				return receiptResult{}, err
			}

			decisionsQ := uc.decisions.Tx(tx)
			decision, err := recordDecision(ctx, decisionsQ, decisionSpec{
				decisionType: model.EligibilityDecisionType,
				targetType:   model.CreditOwnerDecisionTargetType,
				targetID:     input.CreditOwnerID.UUID(),
				outcome:      model.ApprovedDecisionOutcome,
				reasonCodes:  []string{model.MembershipEligibilityApprovedDecisionReason},
				actorID:      input.ActorID, key: id.key, fingerprint: id.fingerprint, now: uc.clock.Now().UTC(),
			})
			if err != nil {
				return receiptResult{}, err
			}

			membershipsQ := uc.memberships.Tx(tx)
			if err := membershipsQ.InsertEligibility(ctx, decision.ID, input.BusinessPartnerID, input.CreditOwnerID); err != nil {
				return receiptResult{}, err
			}

			return receiptResult{Result: Output{Decision: &decision}}, nil
		},
	)
}

// ApproveEligibilityInput records eligibility approval for a credit owner.
type ApproveEligibilityInput struct {
	// BusinessPartnerID is the sponsoring business partner.
	BusinessPartnerID model.BusinessPartnerID

	// CreditOwnerID is the legal person receiving eligibility.
	CreditOwnerID model.CreditOwnerID

	// CommandID makes the command idempotent.
	CommandID uuid.UUID

	// ActorID is the authenticated admin that issued the command.
	ActorID uuid.UUID
}
