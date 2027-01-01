package merchantcommercialtermsuc

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ProposeInput supplies the explicit profile terms for one signed plan and channel.
type ProposeInput struct {
	Auth                   permission.AuthContext
	CommandID              uuid.UUID
	MerchantProfileID      model.MerchantProfileID
	AgreementID            model.AgreementID
	FinancingPlanVersionID model.FinancingPlanVersionID
	Channel                model.PurchaseChannel
	Terms                  model.MerchantCommercialTerms
	Reason                 string
}

// Propose records an immutable pending decision. It does not grant any terms.
func (uc *UseCase) Propose(ctx context.Context, input ProposeInput) (Output, error) {
	const op = "merchantcommercialtermsuc.UseCase.Propose"

	maker, err := requireActor(ctx, input.Auth, permission.MerchantCommercialTermsProposeAny)
	if err != nil {
		return Output{}, err
	}

	intent := proposalEvidence{
		proposal: proposal{
			MerchantProfileID:      input.MerchantProfileID,
			AgreementID:            input.AgreementID,
			FinancingPlanVersionID: input.FinancingPlanVersionID,
			Channel:                input.Channel,
			Terms:                  input.Terms,
		},
		actor:  maker,
		Reason: strings.TrimSpace(input.Reason),
	}
	if input.CommandID == uuid.Nil || !validReason(intent.Reason) {
		return Output{}, cerr.InvalidArgument(fmt.Errorf("%s: command and reason are required", op))
	}

	err = intent.validate()
	if err != nil {
		return Output{}, err
	}

	out, replayed, err := commandreceipt.RunInPool(
		ctx,
		uc.pool,
		uc.receipts,
		input.CommandID,
		proposeOperation,
		intent,
		func(ctx context.Context, tx repo.Tx) (Output, error) {
			now := uc.clock.Now().UTC().Truncate(time.Microsecond)
			profilesQ := uc.profiles.Tx(tx)
			profile, err := profilesQ.LockByID(ctx, intent.MerchantProfileID)
			if err != nil {
				return Output{}, fmt.Errorf("%s: lock merchant profile: %w", op, err)
			}

			evidence := intent
			evidence.Qualified, err = uc.qualify(
				ctx,
				tx,
				profile,
				intent.proposal,
				now,
			)
			if err != nil {
				return Output{}, err
			}

			decision, err := uc.record(
				ctx,
				tx,
				writeDecision{
					profile: profile, actor: maker, at: now, commandID: input.CommandID, operation: proposeOperation,
					code: proposedReason, outcome: model.ConditionalDecisionOutcome, intent: intent, evidence: evidence,
				},
			)
			if err != nil {
				return Output{}, err
			}

			return Output{
				ProposalID: decision.ID, MerchantProfileID: profile.ID, DecisionID: decision.ID, Status: "pending",
			}, nil
		},
	)
	out.Replayed = replayed

	return out, err
}
