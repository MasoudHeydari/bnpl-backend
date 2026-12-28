package merchanteligibilityuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// DecideChannelInput is an administrator decision on a merchant channel
// eligibility.
type DecideChannelInput struct {
	// Auth is the trusted gateway authentication context of the administrator.
	Auth permission.AuthContext

	// MerchantProfileID identifies the merchant profile.
	MerchantProfileID model.MerchantProfileID

	// Channel is the purchase channel.
	Channel model.PurchaseChannel

	// Action is the decision.
	Action Action

	// CommandID makes the decision idempotent.
	CommandID uuid.UUID

	// ReasonCodes are optional stable reason codes added to the Decision.
	ReasonCodes []string
}

// DecideChannelOutput is the result of a channel decision.
type DecideChannelOutput struct {
	// Eligibility is the eligibility after the decision.
	Eligibility model.MerchantPurchaseChannelEligibility

	// Decision is the recorded Decision.
	Decision model.Decision

	// Replayed reports that the command was already applied.
	Replayed bool
}

// DecideChannel records an administrator decision (approve, reject, suspend,
// or revoke) on a merchant channel eligibility with an immutable Decision.
//
// Approval never activates credit sales by itself. The command is idempotent
// per command id.
func (uc *UseCase) DecideChannel(ctx context.Context, input DecideChannelInput) (DecideChannelOutput, error) {
	const op = "merchanteligibilityuc.UseCase.DecideChannel"

	admin, err := adminFromAuth(op, input.Auth)
	if err != nil {
		return DecideChannelOutput{}, err
	}

	if input.MerchantProfileID.IsZero() || !input.Channel.IsValid() {
		return DecideChannelOutput{}, cerr.InvalidArgument(
			fmt.Errorf("%s: merchant profile id and a valid channel are required", op),
		)
	}

	spec, ok := input.Action.spec()
	if !ok {
		return DecideChannelOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: unknown action %q", op, input.Action))
	}

	identity, err := uc.identity(
		op,
		"channel",
		input.Action,
		input.MerchantProfileID.String()+"/"+string(input.Channel),
		input.CommandID,
		input.ReasonCodes,
	)
	if err != nil {
		return DecideChannelOutput{}, err
	}

	intent := struct {
		Actor   model.SubjectID
		Tenant  model.TenantID
		Context model.ContextID
		Profile model.MerchantProfileID
		Channel model.PurchaseChannel
		Action  Action
		Reasons []string
	}{admin, input.Auth.TenantID, input.Auth.ContextID, input.MerchantProfileID, input.Channel, input.Action, append([]string(nil), identity.reasons...)}

	output, replayed, err := commandreceipt.RunInPool(
		ctx,
		uc.pool,
		uc.commandReceipts,
		input.CommandID,
		"merchant_channel.decide.v1",
		intent,
		func(ctx context.Context, tx repo.Tx) (DecideChannelOutput, error) {
			merchantProfileQ := uc.merchantProfile.Tx(tx)
			if _, err := merchantProfileQ.LockByID(ctx, input.MerchantProfileID); err != nil {
				return DecideChannelOutput{}, err
			}

			eligibilityQ := uc.channelEligible.Tx(tx)
			decisionQ := uc.decisions.Tx(tx)

			eligibility, err := eligibilityQ.LockByMerchantAndChannel(ctx, input.MerchantProfileID, input.Channel)
			if err != nil {
				return DecideChannelOutput{}, fmt.Errorf("%s: lock eligibility: %w", op, err)
			}

			err = eligibility.Status.ValidateTransitionTo(spec.status)
			if err != nil {
				return DecideChannelOutput{}, transitionError(op, err)
			}

			now := uc.clock.Now().UTC()

			reasonCodes := append([]string{spec.channelReason}, identity.reasons...)

			decision, err := recordDecision(
				ctx,
				decisionQ,
				model.MerchantPurchaseChannelEligibilityDecisionTargetType,
				eligibility.ID.UUID(),
				spec,
				reasonCodes,
				admin,
				identity,
				now,
			)
			if err != nil {
				return DecideChannelOutput{}, fmt.Errorf("%s: %w", op, err)
			}

			updated, err := eligibilityQ.UpdateStatus(ctx, eligibility.ID, spec.status, &decision.ID, &now, now)
			if err != nil {
				return DecideChannelOutput{}, fmt.Errorf("%s: update eligibility: %w", op, err)
			}

			return DecideChannelOutput{Eligibility: updated, Decision: decision}, nil
		},
	)
	output.Replayed = replayed

	return output, err
}
