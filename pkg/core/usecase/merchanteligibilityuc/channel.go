package merchanteligibilityuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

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

// ListChannels lists the authenticated merchant's channel eligibilities. A
// merchant without a profile or eligibilities gets an empty list.
func (uc *UseCase) ListChannels(
	ctx context.Context,
	input ListChannelsInput,
) ([]model.MerchantPurchaseChannelEligibility, error) {
	const op = "merchanteligibilityuc.UseCase.ListChannels"

	workspace, err := requireMerchantWorkspace(ctx, input.Auth, permission.MerchantPurchaseChannelEligibilitiesReadMerchant, true)
	if err != nil {
		return nil, err
	}

	eligibilities := []model.MerchantPurchaseChannelEligibility{}

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		profileQ := uc.merchantProfile.Conn(conn)
		eligibilityQ := uc.channelEligible.Conn(conn)

		profile, err := profileQ.GetByMerchantID(ctx, workspace.MerchantID)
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

// ListChannelCatalog lists supported channels and, for merchant-wide readers,
// projects the existing profile and eligibility from a consistent snapshot.
// General discovery never creates a profile or asserts sales authorization.
func (uc *UseCase) ListChannelCatalog(ctx context.Context, input ListChannelsInput) ([]ChannelCatalogEntry, error) {
	const op = "merchanteligibilityuc.UseCase.ListChannelCatalog"

	workspace, err := requireMerchantWorkspace(ctx, input.Auth, permission.MerchantPurchaseChannelEligibilitiesReadMerchant, false)
	if err != nil {
		return nil, err
	}

	entries := []ChannelCatalogEntry{
		{Channel: model.POSPurchaseChannel, SelectableForInitialParticipation: true},
		{Channel: model.OnlinePurchaseChannel, SelectableForInitialParticipation: true},
		{Channel: model.PaymentLinkPurchaseChannel, SelectableForInitialParticipation: true},
	}
	if !workspace.Scope.IsAllOutlets() {
		return entries, nil
	}

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.ReadSnapshot(ctx, func(ctx context.Context, tx repo.Tx) error {
			profileQ := uc.merchantProfile.Tx(tx)
			profile, err := profileQ.GetByMerchantID(ctx, workspace.MerchantID)
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return nil
			}

			if err != nil {
				return fmt.Errorf("%s: load merchant profile: %w", op, err)
			}

			eligibleQ := uc.channelEligible.Tx(tx)
			rows, err := eligibleQ.ListByMerchantProfileID(ctx, profile.ID, "")
			if err != nil {
				return fmt.Errorf("%s: list channel eligibilities: %w", op, err)
			}

			byChannel := make(map[model.PurchaseChannel]model.MerchantPurchaseChannelEligibility, len(rows))
			for _, row := range rows {
				byChannel[row.Channel] = row
			}

			for i := range entries {
				entry := &entries[i]
				entry.Requestable = !profile.Status.IsTerminal()

				if row, ok := byChannel[entry.Channel]; ok {
					entry.Eligibility = &row
					entry.Requestable = entry.Requestable && (row.Status == model.RejectedEligibilityStatus ||
						row.Status == model.RevokedEligibilityStatus)
				}
			}

			return nil
		})
	})
	if err != nil {
		return nil, err
	}

	return entries, nil
}
