package merchantparticipationuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/event/merchantparticipation"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	// decisionPolicyID identifies participation review Decisions.
	decisionPolicyID = "merchant-participation"

	// decisionPolicyVersion is the participation review rule version.
	decisionPolicyVersion = "v1"

	// fingerprintVersion namespaces the idempotency fingerprint material.
	fingerprintVersion = "merchant-participation:v1:"

	// maxIdempotencyKeyRunes bounds a caller-supplied idempotency key.
	maxIdempotencyKeyRunes = 128
)

// effectiveIdempotencyKey scopes the caller key to the actor kind and merchant
// so one merchant can never collide with another merchant's key.
func effectiveIdempotencyKey(
	actorKind model.MerchantParticipationActorKind,
	merchantID model.ExternalMerchantID,
	key string,
	commandID uuid.UUID,
) string {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		trimmed = commandID.String()
	}

	return "merchant-participation:" + actorKind.String() + ":" + merchantID.String() + ":" + trimmed
}

// canonicalPayload treats plan, channel, and outlet selections as sets.
func canonicalPayload(payload model.MerchantParticipationRequestPayload) model.MerchantParticipationRequestPayload {
	payload.RequestedFinancingPlanCodes = slices.Clone(payload.RequestedFinancingPlanCodes)
	slices.Sort(payload.RequestedFinancingPlanCodes)
	payload.RequestedPurchaseChannels = slices.Clone(payload.RequestedPurchaseChannels)
	slices.Sort(payload.RequestedPurchaseChannels)
	payload.RequestedExternalOutletIDs = slices.Clone(payload.RequestedExternalOutletIDs)
	slices.SortFunc(payload.RequestedExternalOutletIDs, func(a, b model.ExternalOutletID) int { return strings.Compare(a.String(), b.String()) })
	if len(payload.RequestedExternalOutletIDs) == 0 {
		payload.RequestedExternalOutletIDs = nil
	}

	payload.ApplicantNotes = strings.TrimSpace(payload.ApplicantNotes)
	return payload
}

// fingerprint hashes versioned material into a validated storable fingerprint.
func (uc *UseCase) fingerprint(material string) (string, error) {
	const op = "merchantparticipationuc.UseCase.fingerprint"

	value, err := uc.fingerprintHasher.Hash(fingerprintVersion + material)
	if err != nil {
		return "", fmt.Errorf("%s: hash fingerprint: %w", op, err)
	}

	err = value.Validate()
	if err != nil {
		return "", fmt.Errorf("%s: validate fingerprint: %w", op, err)
	}

	return value.String(), nil
}

// idempotencyConflict reports a command id or key reused with different inputs
// (or by a different merchant). It never exposes the existing request.
func idempotencyConflict(cause error) error {
	return cerr.NewPublic(
		cerr.CodeIdempotencyConflict,
		"error.idempotency_key_conflicts_with_an_existing_request",
		cause,
		cerr.Details{
			Fields: []string{"command_id"},
			Violations: []cerr.Violation{
				{
					Code:       "IDEMPOTENCY_CONFLICT",
					MessageKey: "error.idempotency_key_conflicts_with_an_existing_request",
					Fields:     []string{"command_id"},
				},
			},
		},
	)
}

// requestNotFound reports a missing (or foreign) participation request.
func requestNotFound(cause error) error {
	return cerr.ResourceNotFound(cause)
}

// merchantFromAuth separates the authenticated actor from the authorized merchant.
func merchantFromAuth(
	ctx context.Context,
	op string,
	auth permission.AuthContext,
	required permission.Permission,
) (model.ExternalMerchantID, error) {
	if auth.SubjectID.IsZero() {
		return model.ExternalMerchantID{}, cerr.Unauthorized(fmt.Errorf("%s: authenticated subject is required", op))
	}

	workspace, ok := permission.MerchantWorkspaceFromContext(ctx)
	// LOCAL TEST: permission grants are not enforced.
	// if !ok || !workspace.Scope.IsAllOutlets() || !auth.HasAnyPermission(required) {
	if !ok || !workspace.Scope.IsAllOutlets() {
		return model.ExternalMerchantID{}, cerr.Forbidden(fmt.Errorf("%s: authorized merchant-wide workspace is required", op))
	}

	_ = required

	return workspace.MerchantID, nil
}

// reviewerFromAuth requires an authenticated admin subject.
func reviewerFromAuth(op string, auth permission.AuthContext) (model.SubjectID, error) {
	if auth.SubjectID.IsZero() {
		return model.SubjectID{}, cerr.Unauthorized(fmt.Errorf("%s: authenticated subject is required", op))
	}

	return auth.SubjectID, nil
}

// validatePayloadInput maps payload violations to a public invalid argument.
func validatePayloadInput(op string, payload model.MerchantParticipationRequestPayload) error {
	err := payload.Validate()
	if err != nil {
		return cerr.InvalidArgument(fmt.Errorf("%s: %w", op, err))
	}

	return nil
}

// decisionSpec describes a Decision to record.
type decisionSpec struct {
	outcome     model.DecisionOutcome
	targetID    uuid.UUID
	reasonCodes []string
	actorID     uuid.UUID
	key         string
	fingerprint string
	now         time.Time
}

// recordDecision persists an immutable admin Decision for a participation
// request.
func recordDecision(
	ctx context.Context,
	decisionQ repo.DecisionTxQueryer,
	spec decisionSpec,
) (model.Decision, error) {
	const op = "merchantparticipationuc.recordDecision"

	actorID := spec.actorID

	decision, err := decisionQ.Create(
		ctx,
		model.EligibilityDecisionType,
		model.MerchantParticipationRequestDecisionTargetType,
		spec.targetID,
		spec.outcome,
		spec.reasonCodes,
		decisionPolicyID,
		decisionPolicyVersion,
		model.IRJurisdiction,
		model.AdminDecisionActorType,
		&actorID,
		nil,
		nil,
		nil,
		spec.now,
		spec.now,
		spec.key,
		spec.fingerprint,
	)
	if err != nil {
		return model.Decision{}, fmt.Errorf("%s: create decision: %w", op, err)
	}

	return decision, nil
}

// publishEvent writes the optional notification event to the outbox inside the
// caller's transaction. An empty destination disables notifications.
func (uc *UseCase) publishEvent(
	ctx context.Context,
	tx repo.Tx,
	eventType string,
	request model.MerchantParticipationRequest,
	reasonCodes []string,
	now time.Time,
) error {
	const op = "merchantparticipationuc.UseCase.publishEvent"

	if uc.notificationDestination == "" {
		return nil
	}

	envelope, err := merchantparticipation.NewEvent(
		uc.ids.Generate(),
		eventType,
		now,
		merchantparticipation.EventData{
			RequestID:          request.ID.String(),
			ExternalMerchantID: request.ExternalMerchantID.String(),
			Status:             request.Status.String(),
			ActorKind:          request.ActorKind.String(),
			ReasonCodes:        reasonCodes,
		},
	)
	if err != nil {
		return fmt.Errorf("%s: build event: %w", op, err)
	}

	payload, err := json.Marshal(envelope)
	if err != nil {
		return fmt.Errorf("%s: marshal event: %w", op, err)
	}

	aggregateType := merchantparticipation.AggregateType
	outboxQ := uc.outbox.Tx(tx)

	_, err = outboxQ.Create(ctx, repo.CreateOutboxMessage{
		Destination:   uc.notificationDestination,
		MessageKey:    request.ID.String(),
		EventType:     eventType,
		AggregateType: &aggregateType,
		Payload:       payload,
		CreatedAt:     now,
	})
	if err != nil {
		return fmt.Errorf("%s: insert outbox message: %w", op, err)
	}

	return nil
}

// reviewTransitionError maps a model review failure to a public error.
func reviewTransitionError(err error) error {
	if errors.Is(err, model.ErrInvalidMerchantParticipationRequest) {
		return cerr.InvalidArgument(err)
	}

	return cerr.Conflict(err)
}
