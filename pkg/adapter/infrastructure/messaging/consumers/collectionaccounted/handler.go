package collectionaccounted

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentbatchuc"
)

const EventType = repaymentbatchuc.CollectionAccountedEventType

// Handler validates the event envelope and delegates to the existing
// Collection reconciliation usecase. No accounting decision lives here.
type Handler struct {
	processor *repaymentbatchuc.AccountedNotificationProcessor
	logger    log.Logger
}

func New(processor *repaymentbatchuc.AccountedNotificationProcessor, logger log.Logger) (*Handler, error) {
	const op = "collectionaccounted.New"
	if processor == nil || logger == nil {
		return nil, fmt.Errorf("%s: collection reconciliation and logger required", op)
	}

	return &Handler{processor: processor, logger: logger}, nil
}

type eventPayload struct {
	SnapshotID       uuid.UUID      `json:"snapshot_id"`
	SnapshotRevision int64          `json:"snapshot_revision"`
	PaymentIntentID  uuid.UUID      `json:"payment_intent_id"`
	PaymentAttemptID uuid.UUID      `json:"payment_attempt_id"`
	JournalEntryID   uuid.UUID      `json:"journal_entry_id"`
	AmountMinor      uint64         `json:"amount_minor"`
	Currency         model.Currency `json:"currency"`
}

func decode(msg messaging.Message) (repaymentbatchuc.CollectionAccountedNotification, bool, error) {
	const op = "collectionaccounted.decode"
	kind := strings.TrimSpace(string(msg.Headers["x-event-type"]))
	if kind == "" {
		return repaymentbatchuc.CollectionAccountedNotification{}, false, fmt.Errorf("%s: missing event type", op)
	}

	if kind != EventType {
		// Shared topic contains other financial notifications, owned by
		// other consumer groups. Do not quarantine an unrelated event.
		return repaymentbatchuc.CollectionAccountedNotification{}, false, nil
	}

	id, err := uuid.Parse(strings.TrimSpace(string(msg.Headers["x-event-id"])))
	if err != nil || id == uuid.Nil {
		return repaymentbatchuc.CollectionAccountedNotification{}, false, fmt.Errorf("%s: invalid event identity", op)
	}

	var payload eventPayload
	err = json.Unmarshal(msg.Value, &payload)
	if err != nil {
		return repaymentbatchuc.CollectionAccountedNotification{}, false, fmt.Errorf("%s: invalid payload: %w", op, err)
	}

	in := repaymentbatchuc.CollectionAccountedNotification{EventID: id, SnapshotID: payload.SnapshotID, SnapshotRevision: payload.SnapshotRevision, PaymentIntentID: payload.PaymentIntentID, PaymentAttemptID: payload.PaymentAttemptID, JournalEntryID: payload.JournalEntryID, AmountMinor: payload.AmountMinor, Currency: payload.Currency}
	if err := in.Validate(); err != nil {
		return in, false, err
	}

	return in, true, nil
}

func (h *Handler) Handle(ctx context.Context, msg messaging.Message) error {
	in, relevant, err := decode(msg)
	if err != nil {
		return messaging.NonRetryable(err)
	}

	if !relevant {
		return nil
	}

	if trace.CorrelationID(ctx) == "" {
		ctx = trace.WithCorrelationID(ctx, in.EventID.String())
	}

	err = h.processor.Process(ctx, in)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeInvalidArgument) {
			// Invalid evidence goes to the existing durable quarantine before
			// the offset is marked. Infrastructure and correlation races retry.
			return messaging.NonRetryable(err)
		}

		return err
	}

	h.logger.With("event_id", in.EventID.String(), "snapshot_id", in.SnapshotID.String()).Info(log.Msg("collection accounting notification reconciled"))
	return nil
}
