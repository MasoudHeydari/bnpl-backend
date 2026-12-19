package merchantparticipation

import (
	"fmt"
	"time"
)

const (
	// EventTypeSubmitted is published when a participation request is submitted.
	EventTypeSubmitted = "bnpl.merchant_participation.submitted.v1"

	// EventTypeApproved is published when a participation request is approved.
	// Approval does not activate credit sales.
	EventTypeApproved = "bnpl.merchant_participation.approved.v1"

	// EventTypeRejected is published when a participation request is rejected.
	EventTypeRejected = "bnpl.merchant_participation.rejected.v1"

	// EventVersion is the schema version of the envelope.
	EventVersion = "1"

	// ProducerName identifies BNPL as the producer of the event.
	ProducerName = "bnpl-backend"

	// AggregateType names the aggregate that produced the event.
	AggregateType = "merchant_participation_request"
)

// Event is the participation lifecycle notification envelope.
type Event struct {
	// EventID uniquely identifies this event for consumer deduplication.
	EventID string `json:"event_id"`

	// EventType is the machine-readable outbox event type.
	EventType string `json:"event_type"`

	// EventVersion is the schema version of the envelope.
	EventVersion string `json:"event_version"`

	// Producer identifies the service that produced the event.
	Producer string `json:"producer"`

	// OccurredAt is when the transition occurred.
	OccurredAt time.Time `json:"occurred_at"`

	// Data carries the participation request facts.
	Data EventData `json:"data"`
}

// EventData carries merchant-safe participation request details.
type EventData struct {
	// RequestID is the BNPL participation request identifier.
	RequestID string `json:"request_id"`

	// ExternalMerchantID is the Merchant Service merchant identity.
	ExternalMerchantID string `json:"external_merchant_id"`

	// Status is the request status after the transition.
	Status string `json:"status"`

	// ActorKind tells whether the merchant or an admin submitted the request.
	ActorKind string `json:"actor_kind"`

	// ReasonCodes are the stable decision reason codes on review outcomes.
	ReasonCodes []string `json:"reason_codes,omitempty"`
}

// NewEvent constructs a versioned participation event envelope.
func NewEvent(eventID string, eventType string, occurredAt time.Time, data EventData) (Event, error) {
	const op = "merchantparticipation.NewEvent"

	if eventID == "" {
		return Event{}, fmt.Errorf("%s: event id is required", op)
	}

	switch eventType {
	case EventTypeSubmitted, EventTypeApproved, EventTypeRejected:
		// Allowed participation event types.

	default:
		return Event{}, fmt.Errorf("%s: unsupported event type %q", op, eventType)
	}

	if data.RequestID == "" || data.ExternalMerchantID == "" {
		return Event{}, fmt.Errorf("%s: request id and merchant id are required", op)
	}

	return Event{
		EventID:      eventID,
		EventType:    eventType,
		EventVersion: EventVersion,
		Producer:     ProducerName,
		OccurredAt:   occurredAt.UTC(),
		Data:         data,
	}, nil
}
