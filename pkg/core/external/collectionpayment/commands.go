package collectionpayment

import (
	"fmt"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ReleaseInput identifies one unstarted accepted snapshot. It does not
// authorize local release until FC returns matching authoritative evidence.
type ReleaseInput struct {
	CollectionPaymentID string
	SnapshotRevision    int64
}

func (i ReleaseInput) Validate() error {
	if !validUUID(i.CollectionPaymentID) || i.SnapshotRevision < 1 {
		return fmt.Errorf("collection release requires exact snapshot identity")
	}
	return nil
}

type ReleaseReceipt struct {
	CollectionPaymentID string
	SnapshotRevision    int64
	ReleasedAt          time.Time
}

func (r ReleaseReceipt) Validate(i ReleaseInput) error {
	if err := i.Validate(); err != nil {
		return err
	}
	if r.CollectionPaymentID != i.CollectionPaymentID || r.SnapshotRevision != i.SnapshotRevision || r.ReleasedAt.IsZero() {
		return fmt.Errorf("collection release receipt does not match accepted snapshot")
	}
	return nil
}

type AdmitSepRetryInput struct {
	ReleaseInput
	PreviousPaymentIntentID  string
	PreviousPaymentAttemptID string
	Consent                  model.SepRetryConsent
}

func (i AdmitSepRetryInput) Validate() error {
	if err := i.ReleaseInput.Validate(); err != nil {
		return err
	}
	if !validUUID(i.PreviousPaymentIntentID) || !validUUID(i.PreviousPaymentAttemptID) {
		return fmt.Errorf("collection SEP admission requires exact predecessor")
	}
	return i.Consent.Validate()
}

type StartSepReplacementInput struct {
	ReleaseInput
	AdmissionID              string
	PreviousPaymentIntentID  string
	PreviousPaymentAttemptID string // locally verified; not a wire field
	Mode                     model.SepRetryMode
	IdempotencyKey           string
	ProviderCode             string
	URLs                     ReturnURLs
}

func (i StartSepReplacementInput) Validate() error {
	if err := i.ReleaseInput.Validate(); err != nil {
		return err
	}
	if !validUUID(i.AdmissionID) || !validUUID(i.PreviousPaymentIntentID) || !validUUID(i.PreviousPaymentAttemptID) ||
		i.Mode.DisclosureVersion() == "" || strings.TrimSpace(i.IdempotencyKey) == "" || i.ProviderCode != "sep" || !i.URLs.IsComplete() {
		return fmt.Errorf("collection SEP replacement requires exact grant and start settings")
	}
	return nil
}

// ReplacementReceipt contains immutable technical handles only. The customer
// action and financial status must be read from Get separately.
type ReplacementReceipt struct {
	CollectionPaymentID    string
	PaymentIntentID        string
	PaymentAttemptID       string
	PaymentSessionID       string
	ReusedIdempotentResult bool
}

func (r ReplacementReceipt) Validate(i StartSepReplacementInput) error {
	if err := i.Validate(); err != nil {
		return err
	}
	if r.CollectionPaymentID != i.CollectionPaymentID || !validUUID(r.PaymentIntentID) ||
		!validUUID(r.PaymentAttemptID) || !validUUID(r.PaymentSessionID) ||
		r.PaymentIntentID == i.PreviousPaymentIntentID || r.PaymentAttemptID == i.PreviousPaymentAttemptID {
		return fmt.Errorf("collection replacement receipt does not match admitted snapshot")
	}
	return nil
}

// SepRetryFailure retains only documented structured FC reason evidence.
type SepRetryFailure struct {
	Reason string
	Cause  error
}

func (e *SepRetryFailure) Error() string { return e.Cause.Error() }
func (e *SepRetryFailure) Unwrap() error { return e.Cause }
