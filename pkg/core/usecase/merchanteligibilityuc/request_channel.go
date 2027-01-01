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

// ChannelOutput is the merchant's channel eligibility after a request.
type ChannelOutput struct {
	// Eligibility is the stored eligibility.
	Eligibility model.MerchantPurchaseChannelEligibility

	// Replayed reports that an equivalent open request already existed.
	Replayed bool
}

// RequestChannelInput is a merchant request for a purchase channel.
//
// The merchant target comes from the trusted workspace in context.
type RequestChannelInput struct {
	// Auth is the trusted gateway authentication context of the merchant.
	Auth permission.AuthContext

	// CommandID is retained across retries of this command.
	CommandID uuid.UUID

	// Channel is the purchase channel being requested.
	Channel model.PurchaseChannel
}

// RequestChannel records a merchant request for a purchase channel.
//
// A request is never auto-approved. Requesting again while a request is open
// is idempotent; requesting an approved or suspended eligibility is a
// conflict; a rejected or revoked eligibility reopens as requested.
func (uc *UseCase) RequestChannel(ctx context.Context, input RequestChannelInput) (ChannelOutput, error) {
	const op = "merchanteligibilityuc.UseCase.RequestChannel"

	workspace, err := requireMerchantWorkspace(ctx, input.Auth, permission.MerchantPurchaseChannelEligibilitiesRequestMerchant, true)
	if err != nil {
		return ChannelOutput{}, err
	}

	if !input.Channel.IsValid() {
		return ChannelOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: unknown purchase channel %q", op, input.Channel))
	}

	intent := struct {
		Actor    model.SubjectID
		Tenant   model.TenantID
		Context  model.ContextID
		Merchant model.ExternalMerchantID
		Channel  model.PurchaseChannel
	}{input.Auth.SubjectID, input.Auth.TenantID, input.Auth.ContextID, workspace.MerchantID, input.Channel}

	output, replayed, err := commandreceipt.RunInPool(
		ctx,
		uc.pool,
		uc.commandReceipts,
		input.CommandID,
		"merchant_channel.request.v1",
		intent,
		func(ctx context.Context, tx repo.Tx) (ChannelOutput, error) {
			profileQ := uc.merchantProfile.Tx(tx)
			eligibilityQ := uc.channelEligible.Tx(tx)

			profile, err := requireRequestableProfile(ctx, profileQ, workspace.MerchantID)
			if err != nil {
				return ChannelOutput{}, err
			}

			profile, err = profileQ.LockByID(ctx, profile.ID)
			if err != nil {
				return ChannelOutput{}, err
			}

			if profile.Status.IsTerminal() {
				return ChannelOutput{}, cerr.Conflict(fmt.Errorf("%s: terminated merchant cannot request eligibility", op))
			}

			now := uc.clock.Now().UTC()

			existing, err := eligibilityQ.LockByMerchantAndChannel(ctx, profile.ID, input.Channel)
			if err != nil {
				if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
					return ChannelOutput{}, fmt.Errorf("%s: lock eligibility: %w", op, err)
				}

				created, createErr := eligibilityQ.Create(
					ctx,
					profile.ID,
					input.Channel,
					model.RequestedEligibilityStatus,
					now,
				)
				if createErr != nil {
					return ChannelOutput{}, fmt.Errorf("%s: create eligibility: %w", op, createErr)
				}

				return ChannelOutput{Eligibility: created}, nil
			}

			switch existing.Status {
			case model.RequestedEligibilityStatus:
				return ChannelOutput{Eligibility: existing}, nil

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
					return ChannelOutput{}, fmt.Errorf("%s: reopen eligibility: %w", op, updateErr)
				}

				return ChannelOutput{Eligibility: reopened}, nil

			default:
				return ChannelOutput{}, cerr.Conflict(
					fmt.Errorf("%s: channel eligibility is already %s", op, existing.Status),
				)
			}
		},
	)
	output.Replayed = replayed

	return output, err
}
