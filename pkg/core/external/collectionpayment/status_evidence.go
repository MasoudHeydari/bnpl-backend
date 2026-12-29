package collectionpayment

import (
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// SepRetryLineage preserves the original and replacement technical handles
// independently of the collection snapshot and its accounting.
type SepRetryLineage struct {
	AdmissionID                 string
	PreviousPaymentIntentID     string
	PreviousPaymentAttemptID    string
	Mode                        model.SepRetryMode
	ReplacementPaymentIntentID  *string
	ReplacementPaymentAttemptID *string
	ReplacementPaymentSessionID *string
	PredecessorCollected        bool
}

// HistoricalIntentStatus and HistoricalAttemptStatus are separate FC
// lifecycle facts, not the aggregate collection or posting outcome.
type HistoricalIntentStatus string
type HistoricalAttemptStatus string

const (
	HistoricalIntentCreated    HistoricalIntentStatus = "created"
	HistoricalIntentProcessing HistoricalIntentStatus = "processing"
	HistoricalIntentSucceeded  HistoricalIntentStatus = "succeeded"
	HistoricalIntentFailed     HistoricalIntentStatus = "failed"
	HistoricalIntentCanceled   HistoricalIntentStatus = "canceled"
	HistoricalIntentExpired    HistoricalIntentStatus = "expired"

	HistoricalAttemptStarted   HistoricalAttemptStatus = "started"
	HistoricalAttemptSucceeded HistoricalAttemptStatus = "succeeded"
	HistoricalAttemptFailed    HistoricalAttemptStatus = "failed"
	HistoricalAttemptCanceled  HistoricalAttemptStatus = "canceled"
)

func (s HistoricalIntentStatus) valid() bool {
	switch s {
	case HistoricalIntentCreated, HistoricalIntentProcessing, HistoricalIntentSucceeded,
		HistoricalIntentFailed, HistoricalIntentCanceled, HistoricalIntentExpired:
		return true
	}
	return false
}

func (s HistoricalAttemptStatus) valid() bool {
	switch s {
	case HistoricalAttemptStarted, HistoricalAttemptSucceeded, HistoricalAttemptFailed, HistoricalAttemptCanceled:
		return true
	}
	return false
}

// ReceiptFirstAccounting is FC's primary committed receipt; historical
// statuses describe the actual technical payment and do not override posting.
type ReceiptFirstAccounting struct {
	ReceiptID               string
	AppliedPaymentIntentID  string
	AppliedPaymentAttemptID string
	AccountedAt             time.Time
	HistoricalIntentStatus  HistoricalIntentStatus
	HistoricalAttemptStatus HistoricalAttemptStatus
}

func (r ReceiptFirstAccounting) Validate() error {
	const op = "collectionpayment.ReceiptFirstAccounting.Validate"
	for _, value := range []string{r.ReceiptID, r.AppliedPaymentIntentID, r.AppliedPaymentAttemptID} {
		if !validUUID(value) {
			return fmt.Errorf("%s: exact accounting locator required", op)
		}
	}
	if r.AccountedAt.IsZero() || !r.HistoricalIntentStatus.valid() || !r.HistoricalAttemptStatus.valid() {
		return fmt.Errorf("%s: accounting time and historical statuses required", op)
	}
	return nil
}

func (r SepRetryLineage) Validate() error {
	const op = "collectionpayment.SepRetryLineage.Validate"
	for _, value := range []string{r.AdmissionID, r.PreviousPaymentIntentID, r.PreviousPaymentAttemptID} {
		if !validUUID(value) {
			return fmt.Errorf("%s: invalid required lineage locator", op)
		}
	}
	if r.Mode != model.SepRetryNeverDispatched && r.Mode != model.SepRetryUnresolvedAfterWindow {
		return fmt.Errorf("%s: invalid explicit SEP retry mode", op)
	}
	if r.ReplacementPaymentIntentID == nil && r.ReplacementPaymentAttemptID == nil && r.ReplacementPaymentSessionID == nil {
		return nil
	}
	if r.ReplacementPaymentIntentID == nil || r.ReplacementPaymentAttemptID == nil || r.ReplacementPaymentSessionID == nil ||
		!validUUID(*r.ReplacementPaymentIntentID) || !validUUID(*r.ReplacementPaymentAttemptID) || !validUUID(*r.ReplacementPaymentSessionID) ||
		*r.ReplacementPaymentIntentID == r.PreviousPaymentIntentID || *r.ReplacementPaymentAttemptID == r.PreviousPaymentAttemptID {
		return fmt.Errorf("%s: incomplete or conflicting replacement handles", op)
	}
	return nil
}

func validUUID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id != uuid.Nil && id.String() == value
}
