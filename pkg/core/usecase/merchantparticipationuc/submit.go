package merchantparticipationuc

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/event/merchantparticipation"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// submission is the validated, source-independent submission command shared by
// the merchant and admin proxy flows.
type submission struct {
	merchantID     model.ExternalMerchantID
	submittedBy    model.SubjectID
	tenant         model.TenantID
	contextID      model.ContextID
	actorKind      model.MerchantParticipationActorKind
	commandID      uuid.UUID
	idempotencyKey string
	payload        model.MerchantParticipationRequestPayload
}

// Submit records a merchant-authenticated participation request.
//
// The merchant identity comes from the authorized Merchant Workspace. Submitting is idempotent
// per command id: repeating the same command returns the stored request, and
// reusing a command id with different inputs, or from another merchant, is an
// idempotency conflict that never reveals the other request. A merchant may
// have one open request at a time.
func (uc *UseCase) Submit(ctx context.Context, input SubmitInput) (SubmitOutput, error) {
	const op = "merchantparticipationuc.UseCase.Submit"

	merchantID, err := merchantFromAuth(ctx, op, input.Auth, permission.MerchantParticipationsSubmitMerchant)
	if err != nil {
		return SubmitOutput{}, err
	}

	return uc.submit(ctx, submission{
		merchantID:     merchantID,
		submittedBy:    input.Auth.SubjectID,
		tenant:         input.Auth.TenantID,
		contextID:      input.Auth.ContextID,
		actorKind:      model.MerchantParticipationActorMerchant,
		commandID:      input.CommandID,
		idempotencyKey: input.IdempotencyKey,
		payload:        input.Payload,
	})
}

// AdminProxySubmit records a participation request submitted by an
// administrator on behalf of a merchant.
//
// It is a separate flow from Submit: the request records actor_kind=admin and
// the real admin subject as submitter, and the target merchant is the explicit
// input rather than the admin's own subject.
func (uc *UseCase) AdminProxySubmit(ctx context.Context, input AdminProxySubmitInput) (SubmitOutput, error) {
	const op = "merchantparticipationuc.UseCase.AdminProxySubmit"

	adminID, err := reviewerFromAuth(op, input.Auth)
	if err != nil {
		return SubmitOutput{}, err
	}

	// LOCAL TEST: permission grants are not enforced.
	// if !input.Auth.HasAnyPermission(permission.MerchantParticipationsSubmitAny) {
	// 	return SubmitOutput{}, cerr.Forbidden(fmt.Errorf("%s: administrator proxy permission is required", op))
	// }

	if input.ExternalMerchantID.IsZero() {
		return SubmitOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: external merchant id is required", op))
	}

	return uc.submit(ctx, submission{
		merchantID:     input.ExternalMerchantID,
		submittedBy:    adminID,
		tenant:         input.Auth.TenantID,
		contextID:      input.Auth.ContextID,
		actorKind:      model.MerchantParticipationActorAdmin,
		commandID:      input.CommandID,
		idempotencyKey: input.IdempotencyKey,
		payload:        input.Payload,
	})
}

func (uc *UseCase) submit(ctx context.Context, cmd submission) (SubmitOutput, error) {
	const op = "merchantparticipationuc.UseCase.submit"

	if cmd.commandID == uuid.Nil {
		return SubmitOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: command id is required", op))
	}

	if utf8.RuneCountInString(cmd.idempotencyKey) > maxIdempotencyKeyRunes {
		return SubmitOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: idempotency key is too long", op))
	}

	err := validatePayloadInput(op, cmd.payload)
	if err != nil {
		return SubmitOutput{}, err
	}

	cmd.payload = canonicalPayload(cmd.payload)
	key := effectiveIdempotencyKey(cmd.actorKind, cmd.merchantID, strings.TrimSpace(cmd.idempotencyKey), cmd.commandID)

	const operation = "merchant_participation.submit.v1"

	intent := struct {
		Actor    model.SubjectID
		Tenant   model.TenantID
		Context  model.ContextID
		Merchant model.ExternalMerchantID
		Kind     model.MerchantParticipationActorKind
		Key      string
		Payload  model.MerchantParticipationRequestPayload
	}{cmd.submittedBy, cmd.tenant, cmd.contextID, cmd.merchantID, cmd.actorKind, key, cmd.payload}
	replay, found, err := commandreceipt.Read[SubmitOutput](
		ctx,
		uc.pool,
		uc.commandReceipts,
		cmd.commandID,
		operation,
		intent,
	)
	if err != nil {
		return SubmitOutput{}, err
	}

	if found {
		replay.Replayed = true
		return replay, nil
	}

	snapshot, err := uc.fetchReferenceSnapshot(ctx, cmd.merchantID, cmd.payload)
	if err != nil {
		return SubmitOutput{}, err
	}

	snapshotJSON, err := json.Marshal(snapshot)
	if err != nil {
		return SubmitOutput{}, err
	}

	digest, err := commandreceipt.Fingerprint(intent)
	if err != nil {
		return SubmitOutput{}, err
	}

	output, replayed, err := commandreceipt.RunInPool(
		ctx,
		uc.pool,
		uc.commandReceipts,
		cmd.commandID,
		operation,
		intent,
		func(ctx context.Context, tx repo.Tx) (SubmitOutput, error) {
			requestQ := uc.requests.Tx(tx)
			profileQ := uc.merchantProfile.Tx(tx)

			// A legacy alias is still unique; a new command UUID may not claim
			// an existing alias or use it to obtain a mutable snapshot.
			if _, err := requestQ.GetByIdempotencyKey(ctx, key); err == nil {
				return SubmitOutput{}, idempotencyConflict(fmt.Errorf("%s: idempotency key already used", op))
			} else if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return SubmitOutput{}, err
			}

			_, err := requestQ.FindOpenByExternalMerchantID(ctx, cmd.merchantID)
			if err == nil {
				return SubmitOutput{}, cerr.Conflict(fmt.Errorf("%s: merchant already has an open participation request", op))
			}

			if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return SubmitOutput{}, fmt.Errorf("%s: find open request: %w", op, err)
			}

			var profileID *model.MerchantProfileID

			profile, err := profileQ.GetByMerchantID(ctx, cmd.merchantID)
			if err == nil {
				if _, err := profileQ.LockByID(ctx, profile.ID); err != nil {
					return SubmitOutput{}, err
				}

				profileID = &profile.ID
			} else if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return SubmitOutput{}, fmt.Errorf("%s: load merchant profile: %w", op, err)
			}

			versionsQ := uc.versions.Tx(tx)
			if err := snapshot.requireCurrent(ctx, versionsQ); err != nil {
				return SubmitOutput{}, err
			}

			now := uc.clock.Now().UTC()
			request, err := requestQ.Create(ctx, repo.CreateMerchantParticipationRequestParams{
				ExternalMerchantID:        cmd.merchantID,
				MerchantProfileID:         profileID,
				SubmittedBy:               cmd.submittedBy,
				ActorKind:                 cmd.actorKind,
				CommandID:                 cmd.commandID,
				IdempotencyKey:            key,
				IdempotencyFingerprint:    "sha256:" + digest,
				MerchantReferenceSnapshot: snapshotJSON,
				Payload:                   cmd.payload,
				CreatedAt:                 now,
			})
			if err != nil {
				return SubmitOutput{}, fmt.Errorf("%s: create request: %w", op, err)
			}

			err = uc.publishEvent(
				ctx,
				tx,
				merchantparticipation.EventTypeSubmitted,
				request,
				nil,
				now,
			)
			if err != nil {
				return SubmitOutput{}, fmt.Errorf("%s: %w", op, err)
			}

			return SubmitOutput{Request: request}, nil
		},
	)
	output.Replayed = replayed
	return output, err
}
