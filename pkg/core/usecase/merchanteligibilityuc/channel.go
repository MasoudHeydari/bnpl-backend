package merchanteligibilityuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// RequestChannel records a merchant request for a purchase channel.
//
// A request is never auto-approved. Requesting again while a request is open
// is idempotent; requesting an approved or suspended eligibility is a
// conflict; a rejected or revoked eligibility reopens as requested.
func (uc *UseCase) RequestChannel(ctx context.Context, input RequestChannelInput) (ChannelOutput, error) {
	const op = "merchanteligibilityuc.UseCase.RequestChannel"

	merchantID, err := merchantFromAuth(op, input.Auth)
	if err != nil {
		return ChannelOutput{}, err
	}

	if !input.Channel.IsValid() {
		return ChannelOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: unknown purchase channel %q", op, input.Channel))
	}

	var output ChannelOutput

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			profileQ := uc.merchantProfile.Tx(tx)
			eligibilityQ := uc.channelEligible.Tx(tx)

			profile, err := requireRequestableProfile(ctx, profileQ, merchantID)
			if err != nil {
				return err
			}

			now := uc.clock.Now().UTC()

			existing, err := eligibilityQ.LockByMerchantAndChannel(ctx, profile.ID, input.Channel)
			if err != nil {
				if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
					return fmt.Errorf("%s: lock eligibility: %w", op, err)
				}

				created, createErr := eligibilityQ.Create(
					ctx,
					profile.ID,
					input.Channel,
					model.RequestedEligibilityStatus,
					now,
				)
				if createErr != nil {
					return fmt.Errorf("%s: create eligibility: %w", op, createErr)
				}

				output = ChannelOutput{Eligibility: created}

				return nil
			}

			switch existing.Status {
			case model.RequestedEligibilityStatus:
				output = ChannelOutput{Eligibility: existing, Replayed: true}

				return nil

			case model.RejectedEligibilityStatus, model.RevokedEligibilityStatus:
				reopened, updateErr := eligibilityQ.UpdateStatus(
					ctx,
					existing.ID,
					model.RequestedEligibilityStatus,
					existing.LastDecisionID,
					nil,
					now,
				)
				if updateErr != nil {
					return fmt.Errorf("%s: reopen eligibility: %w", op, updateErr)
				}

				output = ChannelOutput{Eligibility: reopened}

				return nil

			default:
				return cerr.Conflict(
					fmt.Errorf("%s: channel eligibility is already %s", op, existing.Status),
				)
			}
		})
	})
	if err != nil {
		return ChannelOutput{}, err
	}

	return output, nil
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

	var output DecideChannelOutput

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			eligibilityQ := uc.channelEligible.Tx(tx)
			decisionQ := uc.decisions.Tx(tx)

			eligibility, err := eligibilityQ.LockByMerchantAndChannel(ctx, input.MerchantProfileID, input.Channel)
			if err != nil {
				return fmt.Errorf("%s: lock eligibility: %w", op, err)
			}

			replay, found, err := findDecisionReplay(ctx, decisionQ, identity)
			if err != nil {
				return err
			}

			if found {
				output = DecideChannelOutput{Eligibility: eligibility, Decision: replay, Replayed: true}

				return nil
			}

			err = eligibility.Status.ValidateTransitionTo(spec.status)
			if err != nil {
				return transitionError(op, err)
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
				return fmt.Errorf("%s: %w", op, err)
			}

			updated, err := eligibilityQ.UpdateStatus(ctx, eligibility.ID, spec.status, &decision.ID, &now, now)
			if err != nil {
				return fmt.Errorf("%s: update eligibility: %w", op, err)
			}

			output = DecideChannelOutput{Eligibility: updated, Decision: decision}

			return nil
		})
	})
	if err != nil {
		return DecideChannelOutput{}, err
	}

	return output, nil
}

// ListChannels lists the authenticated merchant's channel eligibilities. A
// merchant without a profile or eligibilities gets an empty list.
func (uc *UseCase) ListChannels(
	ctx context.Context,
	input ListChannelsInput,
) ([]model.MerchantPurchaseChannelEligibility, error) {
	const op = "merchanteligibilityuc.UseCase.ListChannels"

	merchantID, err := merchantFromAuth(op, input.Auth)
	if err != nil {
		return nil, err
	}

	eligibilities := []model.MerchantPurchaseChannelEligibility{}

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		profileQ := uc.merchantProfile.Conn(conn)
		eligibilityQ := uc.channelEligible.Conn(conn)

		profile, err := profileQ.GetByMerchantID(ctx, merchantID)
		if err != nil {
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return nil
			}

			return fmt.Errorf("%s: load merchant profile: %w", op, err)
		}

		listed, err := eligibilityQ.ListByMerchantProfileID(ctx, profile.ID, "")
		if err != nil {
			return fmt.Errorf("%s: list eligibilities: %w", op, err)
		}

		if listed != nil {
			eligibilities = listed
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return eligibilities, nil
}
