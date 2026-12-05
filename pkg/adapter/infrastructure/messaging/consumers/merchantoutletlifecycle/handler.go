package merchantoutletlifecycle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/fingerprint"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantreferenceuc"
)

var (
	correlationIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)
	eventTypes           = map[string]struct{}{
		"outlet_created":               {},
		"outlet_profile_updated":       {},
		"outlet_address_replaced":      {},
		"outlet_activated":             {},
		"outlet_enamad_attested":       {},
		"outlet_suspended":             {},
		"outlet_reactivated":           {},
		"outlet_closed":                {},
		"outlet_business_line_enabled": {},
		"outlet_business_line_disabled": {},
	}
)

// Handler validates the Outlet lifecycle envelope and refreshes projections.
type Handler struct {
	uc     *merchantreferenceuc.UseCase
	hasher fingerprint.Hasher
}

// New constructs the outlet lifecycle consumer handler.
func New(uc *merchantreferenceuc.UseCase, hasher fingerprint.Hasher) (*Handler, error) {
	const op = "merchantoutletlifecycle.New"

	if uc == nil || hasher == nil {
		return nil, fmt.Errorf("%s: use case and fingerprint hasher required", op)
	}

	return &Handler{uc: uc, hasher: hasher}, nil
}

// Handle validates a Kafka message and delegates durable processing.
func (h *Handler) Handle(ctx context.Context, msg messaging.Message) error {
	input, err := decode(msg, h.hasher)
	if err != nil {
		return messaging.NonRetryable(err)
	}

	err = h.uc.ProcessOutletLifecycle(ctx, input)
	if errors.Is(err, merchant.ErrBlocked) || errors.Is(err, merchant.ErrReferenceNotFound) {
		return messaging.NonRetryable(err)
	}

	return err
}

type lifecycleEvent struct {
	EventID          uuid.UUID               `json:"event_id"`
	EventType        string                  `json:"event_type"`
	SchemaVersion    int                     `json:"schema_version"`
	CorrelationID    string                  `json:"correlation_id"`
	OccurredAt       time.Time               `json:"occurred_at"`
	MerchantID       model.ExternalMerchantID `json:"merchant_id"`
	OutletID         model.ExternalOutletID   `json:"outlet_id"`
	AggregateVersion int64                   `json:"aggregate_version"`
}

func decode(msg messaging.Message, hasher fingerprint.Hasher) (merchantreferenceuc.LifecycleInput, error) {
	const op = "merchantoutletlifecycle.decode"

	var input merchantreferenceuc.LifecycleInput
	var event lifecycleEvent
	decoder := json.NewDecoder(bytes.NewReader(msg.Value))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(&event)
	if err != nil || decoder.Decode(new(any)) != io.EOF {
		return input, fmt.Errorf("%s: invalid lifecycle envelope", op)
	}

	if event.EventID == uuid.Nil ||
		!correlationIDPattern.MatchString(event.CorrelationID) ||
		event.OccurredAt.IsZero() ||
		event.MerchantID.IsZero() ||
		event.OutletID.IsZero() ||
		event.AggregateVersion <= 0 ||
		event.SchemaVersion != 1 {
		return input, fmt.Errorf("%s: invalid or unsupported lifecycle identity", op)
	}

	if _, ok := eventTypes[event.EventType]; !ok {
		return input, fmt.Errorf("%s: unsupported event type", op)
	}

	if err := validateWireIdentity(msg.Value); err != nil {
		return input, fmt.Errorf("%s: %w", op, err)
	}

	if string(msg.Key) != event.OutletID.String() {
		return input, fmt.Errorf("%s: outlet key mismatch", op)
	}

	expected := map[string]string{
		"x-event-id":       event.EventID.String(),
		"x-event-type":     event.EventType,
		"x-aggregate-type": "merchant_outlet",
		"x-aggregate-id":   event.OutletID.String(),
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

	canonical, err := json.Marshal(event)
	if err != nil {
		return input, fmt.Errorf("%s: normalize envelope: %w", op, err)
	}

	hash, err := hasher.Hash(string(canonical))
	if err != nil {
		return input, fmt.Errorf("%s: fingerprint envelope: %w", op, err)
	}

	return merchantreferenceuc.LifecycleInput{
		Event: model.InboxEvent{
			EventID:            event.EventID.String(),
			EventType:          event.EventType,
			EventVersion:       "1",
			SourceService:      "merchant_service",
			CorrelationID:      &correlation,
			Payload:            canonical,
			PayloadFingerprint: hash.String(),
			ConsumerName:       "merchant_outlet_lifecycle",
		},
		MerchantID:       event.MerchantID,
		OutletID:         event.OutletID,
		AggregateVersion: event.AggregateVersion,
		ConsumerName:     "merchant_outlet_lifecycle",
	}, nil
}

func validateWireIdentity(payload []byte) error {
	const op = "merchantoutletlifecycle.validateWireIdentity"

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(payload, &fields); err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	for _, field := range []string{"event_id", "merchant_id", "outlet_id"} {
		raw, exists := fields[field]
		if !exists {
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
