package businesspartnermembershipuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ApproveEligibility records an approved eligibility Decision for a credit
// owner so Submit or scope transfer can reference it. The sponsoring partner
// must be active; partner validation runs before the transaction.
func (uc *UseCase) ApproveEligibility(ctx context.Context, input ApproveEligibilityInput) (Output, error) {
	const op = "businesspartnermembershipuc.UseCase.ApproveEligibility"

	if input.BusinessPartnerID.IsZero() || input.CreditOwnerID.IsZero() {
		return Output{}, cerr.InvalidArgument(
			fmt.Errorf("%s: business partner and credit owner are required", op),
		)
	}

	key, fingerprint, err := uc.identity(command{
		action:    "approve-eligibility",
		targetID:  input.CreditOwnerID.UUID(),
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

	var output Output

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			partnerQ := uc.partners.Tx(tx)
			ownerQ := uc.creditOwners.Tx(tx)
			decisionQ := uc.decisions.Tx(tx)

			partner, err := partnerQ.GetByID(ctx, input.BusinessPartnerID)
			if err != nil {
				return fmt.Errorf("%s: load business partner: %w", op, err)
			}

			if partner.Status != model.ActiveBusinessPartnerStatus {
				return cerr.Conflict(fmt.Errorf("%s: business partner status %q is not active", op, partner.Status))
			}

			_, err = ownerQ.LockCreditState(ctx, input.CreditOwnerID)
			if err != nil {
				return fmt.Errorf("%s: lock credit owner: %w", op, err)
			}

			replay, found, err := findReplay(ctx, decisionQ, key, fingerprint)
			if err != nil {
				return err
			}

			if found {
				output = Output{Decision: &replay, Replayed: true}

				return nil
			}

			now := uc.clock.Now().UTC()

			decision, err := recordDecision(ctx, decisionQ, decisionSpec{
				decisionType: model.EligibilityDecisionType,
				targetType:   model.CreditOwnerDecisionTargetType,
				targetID:     input.CreditOwnerID.UUID(),
				outcome:      model.ApprovedDecisionOutcome,
				reasonCodes:  []string{model.MembershipEligibilityApprovedDecisionReason},
				actorID:      input.ActorID,
				key:          key,
				fingerprint:  fingerprint,
				now:          now,
			})
			if err != nil {
				return err
			}

			output = Output{Decision: &decision}

			return nil
		})
	})
	if err != nil {
		return Output{}, err
	}

	return output, nil
}
