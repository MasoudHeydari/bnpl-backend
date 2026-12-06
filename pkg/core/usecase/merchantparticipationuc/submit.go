package merchantparticipationuc

import (
	"context"
	"fmt"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/event/merchantparticipation"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// submission is the validated, source-independent submission command shared by
// the merchant and admin proxy flows.
type submission struct {
	merchantID     model.ExternalMerchantID
	submittedBy    model.SubjectID
	actorKind      model.MerchantParticipationActorKind
	commandID      uuid.UUID
	idempotencyKey string
	payload        model.MerchantParticipationRequestPayload
}

// Submit records a merchant-authenticated participation request.
//
// The merchant identity comes only from AuthContext. Submitting is idempotent
// per command id: repeating the same command returns the stored request, and
// reusing a command id with different inputs, or from another merchant, is an
// idempotency conflict that never reveals the other request. A merchant may
// have one open request at a time.
func (uc *UseCase) Submit(ctx context.Context, input SubmitInput) (SubmitOutput, error) {
	const op = "merchantparticipationuc.UseCase.Submit"

	merchantID, err := merchantFromAuth(op, input.Auth)
	if err != nil {
		return SubmitOutput{}, err
	}

	return uc.submit(ctx, submission{
		merchantID:     merchantID,
		submittedBy:    input.Auth.SubjectID,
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

	if input.ExternalMerchantID.IsZero() {
		return SubmitOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: external merchant id is required", op))
	}

	return uc.submit(ctx, submission{
		merchantID:     input.ExternalMerchantID,
		submittedBy:    adminID,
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

	key := effectiveIdempotencyKey(cmd.actorKind, cmd.merchantID, cmd.idempotencyKey, cmd.commandID)

	fingerprint, err := uc.fingerprint(
		"submit|" + cmd.actorKind.String() + "|" + cmd.merchantID.String() + "|" + payloadFingerprintMaterial(cmd.payload),
	)
	if err != nil {
		return SubmitOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	replay, found, err := uc.lookupSubmitReplay(ctx, cmd, key, fingerprint)
	if err != nil {
		return SubmitOutput{}, err
	}

	if found {
		return SubmitOutput{Request: replay, Replayed: true}, nil
	}

	now := uc.clock.Now().UTC()

	snapshot, err := uc.fetchReferenceSnapshot(ctx, cmd.merchantID, now)
	if err != nil {
		return SubmitOutput{}, err
	}

	var output SubmitOutput

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			requestQ := uc.requests.Tx(tx)
			profileQ := uc.merchantProfile.Tx(tx)

			replay, found, err := matchSubmitReplay(ctx, requestQ, cmd, key, fingerprint)
			if err != nil {
				return err
			}

			if found {
				output = SubmitOutput{Request: replay, Replayed: true}

				return nil
			}

			_, err = requestQ.FindOpenByExternalMerchantID(ctx, cmd.merchantID)
			if err == nil {
				return cerr.Conflict(fmt.Errorf("%s: merchant already has an open participation request", op))
			}

			if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return fmt.Errorf("%s: find open request: %w", op, err)
			}

			var profileID *model.MerchantProfileID

			profile, err := profileQ.GetByMerchantID(ctx, cmd.merchantID)
			if err == nil {
				profileID = &profile.ID
			} else if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return fmt.Errorf("%s: load merchant profile: %w", op, err)
			}

			request, err := requestQ.Create(ctx, repo.CreateMerchantParticipationRequestParams{
				ExternalMerchantID:        cmd.merchantID,
				MerchantProfileID:         profileID,
				SubmittedBy:               cmd.submittedBy,
				ActorKind:                 cmd.actorKind,
				CommandID:                 cmd.commandID,
				IdempotencyKey:            key,
				IdempotencyFingerprint:    fingerprint,
				MerchantReferenceSnapshot: snapshot,
				Payload:                   cmd.payload,
				CreatedAt:                 now,
			})
			if err != nil {
				return fmt.Errorf("%s: create request: %w", op, err)
			}

			err = uc.publishEvent(ctx, tx, merchantparticipation.EventTypeSubmitted, request, nil, now)
			if err != nil {
				return fmt.Errorf("%s: %w", op, err)
			}

			output = SubmitOutput{Request: request}

			return nil
		})
	})
	if err != nil {
		return SubmitOutput{}, err
	}

	return output, nil
}

// lookupSubmitReplay checks for an already applied command before any network
// call is made.
func (uc *UseCase) lookupSubmitReplay(
	ctx context.Context,
	cmd submission,
	key string,
	fingerprint string,
) (model.MerchantParticipationRequest, bool, error) {
	var (
		replay model.MerchantParticipationRequest
		found  bool
	)

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		requestQ := uc.requests.Conn(conn)

		var matchErr error
		replay, found, matchErr = matchSubmitReplay(ctx, requestQ, cmd, key, fingerprint)

		return matchErr
	})
	if err != nil {
		return model.MerchantParticipationRequest{}, false, err
	}

	return replay, found, nil
}

// matchSubmitReplay finds a request created by the command id or key. A match
// is a replay only when it belongs to the same merchant and actor kind and has
// the same fingerprint; any other match is an idempotency conflict.
func matchSubmitReplay(
	ctx context.Context,
	requestQ repo.MerchantParticipationRequestQueryer,
	cmd submission,
	key string,
	fingerprint string,
) (model.MerchantParticipationRequest, bool, error) {
	const op = "merchantparticipationuc.matchSubmitReplay"

	existing, err := requestQ.GetByCommandID(ctx, cmd.commandID)
	if err != nil {
		if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return model.MerchantParticipationRequest{}, false, fmt.Errorf("%s: load by command id: %w", op, err)
		}

		existing, err = requestQ.GetByIdempotencyKey(ctx, key)
		if err != nil {
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return model.MerchantParticipationRequest{}, false, nil
			}

			return model.MerchantParticipationRequest{}, false, fmt.Errorf("%s: load by idempotency key: %w", op, err)
		}
	}

	if existing.ExternalMerchantID != cmd.merchantID ||
		existing.ActorKind != cmd.actorKind ||
		existing.IdempotencyFingerprint != fingerprint {
		return model.MerchantParticipationRequest{}, false, idempotencyConflict(
			fmt.Errorf("%s: command reused with different inputs", op),
		)
	}

	return existing, true, nil
}
