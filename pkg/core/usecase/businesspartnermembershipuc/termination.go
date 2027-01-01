package businesspartnermembershipuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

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
