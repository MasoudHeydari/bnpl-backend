package businesspartnermembershipuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Submit creates a pending membership after an approved eligibility Decision.
//
// A pending membership already blocks purchases and other memberships, so the
// credit owner cannot draw personal credit while the request is reviewed.
// Submitting is idempotent per eligibility Decision: repeating the call for
// the same partner returns the existing pending membership.
func (uc *UseCase) Submit(ctx context.Context, input SubmitInput) (Output, error) {
	const op = "businesspartnermembershipuc.UseCase.Submit"

	if input.BusinessPartnerID.IsZero() || input.CreditOwnerID.IsZero() || input.EligibilityDecisionID.IsZero() {
		return Output{}, cerr.InvalidArgument(
			fmt.Errorf("%s: business partner, credit owner and eligibility decision are required", op),
		)
	}

	var output Output

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			ownerQ := uc.creditOwners.Tx(tx)
			membershipQ := uc.memberships.Tx(tx)
			partnerQ := uc.partners.Tx(tx)
			decisionQ := uc.decisions.Tx(tx)

			state, err := ownerQ.LockCreditState(ctx, input.CreditOwnerID)
			if err != nil {
				return fmt.Errorf("%s: lock credit owner: %w", op, err)
			}

			partner, err := partnerQ.GetByID(ctx, input.BusinessPartnerID)
			if err != nil {
				return fmt.Errorf("%s: load business partner: %w", op, err)
			}

			if partner.Status != model.ActiveBusinessPartnerStatus {
				return cerr.Conflict(fmt.Errorf("%s: business partner status %q is not active", op, partner.Status))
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

			if state.HasOpenMembership() {
				existing, err := membershipQ.LockOpenByCreditOwner(ctx, input.CreditOwnerID)
				if err != nil {
					return fmt.Errorf("%s: load open membership: %w", op, err)
				}

				if existing.BusinessPartnerID == input.BusinessPartnerID &&
					existing.Status == model.PendingBusinessPartnerMembershipStatus &&
					existing.LastDecisionID != nil &&
					*existing.LastDecisionID == input.EligibilityDecisionID {
					output = Output{Membership: existing, Replayed: true}

					return nil
				}

				return cerr.Conflict(fmt.Errorf("%s: credit owner already has an open membership", op))
			}

			now := uc.clock.Now().UTC()

			membership, err := membershipQ.Insert(
				ctx,
				input.BusinessPartnerID,
				input.CreditOwnerID,
				model.PendingBusinessPartnerMembershipStatus,
				&input.EligibilityDecisionID,
				now,
				now,
			)
			if err != nil {
				return fmt.Errorf("%s: insert membership: %w", op, err)
			}

			err = restoreScope(ctx, ownerQ, input.CreditOwnerID, state.ActiveScope, &membership.ID)
			if err != nil {
				return err
			}

			output = Output{Membership: membership}

			return nil
		})
	})
	if err != nil {
		return Output{}, err
	}

	return output, nil
}

// List returns the memberships of a business partner. An empty result is a
// successful empty state.
func (uc *UseCase) List(ctx context.Context, input ListInput) ([]model.BusinessPartnerMembership, error) {
	const op = "businesspartnermembershipuc.UseCase.List"

	if input.BusinessPartnerID.IsZero() {
		return nil, cerr.InvalidArgument(fmt.Errorf("%s: business partner id is required", op))
	}

	limit := input.Limit
	if limit == 0 {
		limit = DefaultListLimit
	}

	var memberships []model.BusinessPartnerMembership

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		partnerQ := uc.partners.Conn(conn)
		membershipQ := uc.memberships.Conn(conn)

		_, err := partnerQ.GetByID(ctx, input.BusinessPartnerID)
		if err != nil {
			return fmt.Errorf("%s: load business partner: %w", op, err)
		}

		memberships, err = membershipQ.ListByPartner(ctx, input.BusinessPartnerID, limit)
		if err != nil {
			return fmt.Errorf("%s: list memberships: %w", op, err)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return memberships, nil
}
