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
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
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

// referenceSnapshot freezes the Merchant Service facts seen at submit time. It
// is evidence for reviewers, not an editable source of truth.
type referenceSnapshot struct {
	ExternalMerchantID string    `json:"external_merchant_id"`
	TradeName          string    `json:"trade_name"`
	CommercialStatus   string    `json:"commercial_status"`
	AggregateVersion   int64     `json:"aggregate_version"`
	CapturedAt         time.Time `json:"captured_at"`
}

// parseReferenceSnapshot decodes a stored snapshot; an empty or invalid
// snapshot yields the zero value.
func parseReferenceSnapshot(raw json.RawMessage) referenceSnapshot {
	var snapshot referenceSnapshot

	if len(raw) == 0 {
		return snapshot
	}

	err := json.Unmarshal(raw, &snapshot)
	if err != nil {
		return referenceSnapshot{}
	}

	return snapshot
}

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

// payloadFingerprintMaterial canonicalizes the payload (sorted, de-ordered).
func payloadFingerprintMaterial(payload model.MerchantParticipationRequestPayload) string {
	plans := slices.Clone(payload.RequestedFinancingPlanCodes)
	slices.Sort(plans)

	channels := make([]string, 0, len(payload.RequestedPurchaseChannels))
	for _, channel := range payload.RequestedPurchaseChannels {
		channels = append(channels, string(channel))
	}

	slices.Sort(channels)

	outlets := make([]string, 0, len(payload.RequestedExternalOutletIDs))
	for _, outlet := range payload.RequestedExternalOutletIDs {
		outlets = append(outlets, outlet.String())
	}

	slices.Sort(outlets)

	return strings.Join(plans, ",") + "|" + strings.Join(channels, ",") + "|" +
		strings.Join(outlets, ",") + "|" + strings.TrimSpace(payload.ApplicantNotes)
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

// merchantFromAuth derives the merchant identity from trusted auth only.
func merchantFromAuth(op string, auth permission.AuthContext) (model.ExternalMerchantID, error) {
	if auth.SubjectID.IsZero() {
		return model.ExternalMerchantID{}, cerr.Unauthorized(fmt.Errorf("%s: authenticated subject is required", op))
	}

	return auth.SubjectID.AsExternalMerchantID(), nil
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

// fetchReferenceSnapshot reads Merchant Reference facts outside any
// transaction and freezes them.
func (uc *UseCase) fetchReferenceSnapshot(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	now time.Time,
) (json.RawMessage, error) {
	const op = "merchantparticipationuc.UseCase.fetchReferenceSnapshot"

	ref, err := uc.reference.GetMerchant(ctx, merchantID)
	if err != nil {
		if errors.Is(err, merchant.ErrReferenceNotFound) {
			return nil, cerr.ResourceNotFound(fmt.Errorf("%s: merchant reference: %w", op, err))
		}

		return nil, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: read merchant reference: %w", op, err))
	}

	if ref.MerchantID != merchantID {
		return nil, cerr.ResourceNotFound(fmt.Errorf("%s: reference identity mismatch", op))
	}

	if ref.CommercialStatus == merchant.OperationalStatusClosed {
		return nil, cerr.Conflict(fmt.Errorf("%s: merchant is closed", op))
	}

	raw, err := json.Marshal(referenceSnapshot{
		ExternalMerchantID: merchantID.String(),
		TradeName:          strings.TrimSpace(ref.TradeName),
		CommercialStatus:   string(ref.CommercialStatus),
		AggregateVersion:   ref.AggregateVersion,
		CapturedAt:         now,
	})
	if err != nil {
		return nil, fmt.Errorf("%s: marshal snapshot: %w", op, err)
	}

	return raw, nil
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

// findDecisionReplay returns the Decision already recorded for a command key.
// A recorded Decision with a different fingerprint is an idempotency conflict.
func findDecisionReplay(
	ctx context.Context,
	decisionQ repo.DecisionTxQueryer,
	key string,
	fingerprint string,
) (model.Decision, bool, error) {
	const op = "merchantparticipationuc.findDecisionReplay"

	existing, err := decisionQ.GetByIdempotencyKey(ctx, key)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return model.Decision{}, false, nil
		}

		return model.Decision{}, false, fmt.Errorf("%s: load decision: %w", op, err)
	}

	if existing.IdempotencyFingerprint != fingerprint {
		return model.Decision{}, false, idempotencyConflict(
			fmt.Errorf("%s: command id reused with different inputs", op),
		)
	}

	return existing, true, nil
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
