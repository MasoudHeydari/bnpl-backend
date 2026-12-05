package merchantparticipation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/fingerprint"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantprovisioninguc"
)

const eventType = "merchant_business_line_participation_requested"

var correlationIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

// Handler validates the transport envelope and delegates business processing.
type Handler struct {
	uc     *merchantprovisioninguc.UseCase
	hasher fingerprint.Hasher
}

// New constructs the participation consumer handler.
func New(uc *merchantprovisioninguc.UseCase, hasher fingerprint.Hasher) (*Handler, error) {
	const op = "merchantparticipation.New"

	if uc == nil || hasher == nil {
		return nil, fmt.Errorf("%s: use case and fingerprint hasher required", op)
	}

	return &Handler{
		uc:     uc,
		hasher: hasher,
	}, nil
}

// Handle validates a Kafka message and delegates durable processing.
func (h *Handler) Handle(ctx context.Context, msg messaging.Message) error {
	input, err := decode(msg, h.hasher)
	if err != nil {
		return messaging.NonRetryable(err)
	}

	err = h.uc.Process(ctx, input)
	if errors.Is(err, merchantprovisioninguc.ErrConflict) ||
		errors.Is(err, merchantprovisioninguc.ErrInvalidReference) ||
		errors.Is(err, merchant.ErrBlocked) {
		return messaging.NonRetryable(err)
	}

	return err
}

func decode(msg messaging.Message, hasher fingerprint.Hasher) (merchantprovisioninguc.Input, error) {
	const op = "merchantparticipation.decode"

	var input merchantprovisioninguc.Input
	var event requestedEvent
	decoder := json.NewDecoder(bytes.NewReader(msg.Value))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(&event)
	if err != nil || decoder.Decode(new(any)) != io.EOF {
		return input, fmt.Errorf("%s: invalid participation envelope", op)
	}

	if event.EventID == uuid.Nil ||
		!correlationIDPattern.MatchString(event.CorrelationID) ||
		event.OccurredAt.IsZero() ||
		event.MerchantID.IsZero() ||
		event.ApplicationID.IsZero() ||
		event.RequestID.IsZero() ||
		event.DeclarationRevision == nil ||
		*event.DeclarationRevision < 0 ||
		event.EventType != eventType ||
		event.SchemaVersion != 1 ||
		event.BusinessLine != "bnpl" {
		return input, fmt.Errorf("%s: invalid or unsupported participation identity or version", op)
	}

	if err := validateWireIdentity(msg.Value); err != nil {
		return input, fmt.Errorf("%s: %w", op, err)
	}

	if string(msg.Key) != event.MerchantID.String() {
		return input, fmt.Errorf("%s: merchant key mismatch", op)
	}

	expected := map[string]string{
		"x-event-id":       event.EventID.String(),
		"x-event-type":     eventType,
		"x-aggregate-type": "merchant_enrollment",
		"x-aggregate-id":   event.MerchantID.String(),
		"x-schema-version": "1",
	}
	for key, value := range expected {
		if string(msg.Headers[key]) != value {
			return input, fmt.Errorf("%s: missing or mismatched %s", op, key)
		}
	}

	correlation := event.CorrelationID
	if header, ok := msg.Headers["x-correlation-id"]; ok && string(header) != correlation {
		return input, fmt.Errorf("%s: correlation header mismatch", op)
	}

	// Canonicalize the known wire DTO so insignificant JSON formatting differences
	// do not alter replay identity. The command identity is checked independently.
	canonical, err := json.Marshal(event)
	if err != nil {
		return input, fmt.Errorf("%s: normalize envelope: %w", op, err)
	}

	hash, err := hasher.Hash(string(canonical))
	if err != nil {
		return input, fmt.Errorf("%s: fingerprint envelope: %w", op, err)
	}

	return merchantprovisioninguc.Input{
		Event: model.InboxEvent{
			EventID:            event.EventID.String(),
			EventType:          eventType,
			EventVersion:       "1",
			SourceService:      "merchant_service",
			CorrelationID:      &correlation,
			Payload:            canonical,
			PayloadFingerprint: hash.String(),
			ConsumerName:       "merchant_participation",
		},
		MerchantID:          event.MerchantID,
		ApplicationID:       event.ApplicationID,
		RequestID:           event.RequestID,
		DeclarationRevision: *event.DeclarationRevision,
	}, nil
}

// validateWireIdentity checks canonical identifiers before UUID decoding can
// normalize their representation. Actor identities are optional metadata.
func validateWireIdentity(payload []byte) error {
	const op = "merchantparticipation.validateWireIdentity"

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(payload, &fields); err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	for _, field := range []string{
		"event_id", "merchant_id", "application_id", "request_id",
		"actor_subject_id", "actor_membership_id", "actor_context_id",
	} {
		raw, exists := fields[field]
		if !exists || bytes.Equal(raw, []byte("null")) {
			// Required identities are checked by decode.
			continue
		}

		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return fmt.Errorf("%s: invalid %s", op, field)
		}

		id, err := uuid.Parse(value)
		if err != nil || id == uuid.Nil || value != id.String() {
			return fmt.Errorf("%s: non-canonical %s", op, field)
		}
	}

	var occurredAt string
	if err := json.Unmarshal(fields["occurred_at"], &occurredAt); err != nil || !strings.HasSuffix(occurredAt, "Z") {
		return fmt.Errorf("%s: occurred_at must be UTC", op)
	}

	return nil
}
