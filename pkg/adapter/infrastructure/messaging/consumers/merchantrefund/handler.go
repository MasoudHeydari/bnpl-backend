package merchantrefund

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// RefundIntake persists a verified Financial Core refund event for ordered processing.
type RefundIntake interface {
	AcceptAuthoritativeRefund(context.Context, model.AuthoritativeMerchantRefund) error
}

// Handler decodes Financial Core refund messages from the configured broker topic.
type Handler struct{ intake RefundIntake }

// New constructs a refund handler with a required durable intake.
func New(intake RefundIntake) (*Handler, error) {
	const op = "merchantrefund.New"
	if intake == nil {
		return nil, fmt.Errorf("%s: refund intake is required", op)
	}

	return &Handler{intake: intake}, nil
}

type refundEnvelope struct {
	EventID       string    `json:"event_id"`
	EventType     string    `json:"event_type"`
	EventVersion  string    `json:"event_version"`
	SourceService string    `json:"source_service"`
	CorrelationID string    `json:"correlation_id"`
	OccurredAt    time.Time `json:"occurred_at"`
	Data          struct {
		Status                    string  `json:"status"`
		SourceType                string  `json:"source_type"`
		SourceID                  string  `json:"source_id"`
		RefundID                  string  `json:"refund_id"`
		FinancialRefundRef        string  `json:"financial_refund_ref"`
		ExternalMerchantID        string  `json:"external_merchant_id"`
		Currency                  string  `json:"currency"`
		RemainingGrossAmountMinor *uint64 `json:"remaining_gross_amount_minor"`
		Revision                  int64   `json:"revision"`
		ReasonCode                string  `json:"reason_code"`
	} `json:"data"`
}

// Handle is registered only on an operator-configured topic whose producer
// must be restricted to Financial Core by the broker's producer ACL.
func (h *Handler) Handle(ctx context.Context, message messaging.Message) error {
	const op = "merchantrefund.Handler.Handle"
	var event refundEnvelope
	err := json.Unmarshal(message.Value, &event)
	if err != nil {
		return messaging.NonRetryable(fmt.Errorf("%s: decode refund result: %w", op, err))
	}

	if event.EventType != "merchant_refund_result" || event.EventVersion != "1" ||
		event.SourceService != "financial-core" || event.Data.Status != "succeeded" ||
		event.Data.SourceType != "bnpl_contract" || event.Data.RemainingGrossAmountMinor == nil {
		return messaging.NonRetryable(fmt.Errorf("%s: unsupported or incomplete authoritative refund", op))
	}

	contractID, err := model.ParseContractID(event.Data.SourceID)
	if err != nil {
		return messaging.NonRetryable(fmt.Errorf("%s: invalid contract source identity: %w", op, err))
	}

	merchantID, err := model.ParseExternalMerchantID(event.Data.ExternalMerchantID)
	if err != nil {
		return messaging.NonRetryable(fmt.Errorf("%s: invalid merchant identity: %w", op, err))
	}

	err = h.intake.AcceptAuthoritativeRefund(ctx, model.AuthoritativeMerchantRefund{
		EventID: event.EventID, RefundID: event.Data.RefundID, ContractID: contractID,
		Revision: event.Data.Revision, FinancialRefundRef: event.Data.FinancialRefundRef,
		ExternalMerchantID: merchantID, Currency: model.Currency(event.Data.Currency),
		RemainingGrossAmountMinor: *event.Data.RemainingGrossAmountMinor,
		ReasonCode:                event.Data.ReasonCode, OccurredAt: event.OccurredAt, CorrelationID: event.CorrelationID,
	})
	if cerr.IsCode(err, cerr.CodeInvalidArgument) || cerr.IsCode(err, cerr.CodeIdempotencyConflict) {
		return messaging.NonRetryable(err)
	}

	return err
}
