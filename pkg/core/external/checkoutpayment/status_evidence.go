package checkoutpayment

import (
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// AttemptFinality is FC's selected technical attempt evidence, not intent
// status, commercial completion, or permission to create a replacement.
type AttemptFinality string

const (
	PendingAttemptFinality                AttemptFinality = "pending"
	ReconciliationRequiredAttemptFinality AttemptFinality = "reconciliation_required"
	SucceededRecordedAttemptFinality      AttemptFinality = "succeeded_recorded"
)

// AttemptStatus is the selected FC attempt's independent lifecycle.
type AttemptStatus string

const (
	StartedAttemptStatus   AttemptStatus = "started"
	SucceededAttemptStatus AttemptStatus = "succeeded"
	FailedAttemptStatus    AttemptStatus = "failed"
	CanceledAttemptStatus  AttemptStatus = "canceled"
)

// ReceiptFirstAccounting identifies committed primary accounting on the
// stable economic debt. The receipt may identify a different historical
// intent/attempt than the status requested; it never resolves other attempts.
type ReceiptFirstAccounting struct {
	ReceiptID               string
	AppliedPaymentIntentID  string
	AppliedPaymentAttemptID string
	AmountMinor             int64
	Currency                model.Currency
	AccountedAt             time.Time
}

// Validate requires actual accounting locators, amount, currency and FC time.
// The caller must still match them against the local immutable debt and lineage.
func (r ReceiptFirstAccounting) Validate() error {
	const op = "checkoutpayment.ReceiptFirstAccounting.Validate"

	for _, value := range []string{r.ReceiptID, r.AppliedPaymentIntentID, r.AppliedPaymentAttemptID} {
		id, err := uuid.Parse(value)
		if err != nil || id == uuid.Nil || id.String() != value {
			return fmt.Errorf("%s: invalid receipt or applied payment identity", op)
		}
	}

	if r.AmountMinor <= 0 || !r.Currency.IsValid() || r.AccountedAt.IsZero() {
		return fmt.Errorf("%s: invalid authoritative accounting terms", op)
	}

	return nil
}
