package model

import (
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// SepRetryMode distinguishes FC-authorized replacement cases. A local deadline
// or historical attempt state never selects or authorizes one of these modes.
type SepRetryMode string

const (
	SepRetryNeverDispatched       SepRetryMode = "never_dispatched"
	SepRetryUnresolvedAfterWindow SepRetryMode = "unresolved_after_window"
)

// DisclosureVersion is the exact mode-specific disclosure in the FC contract.
func (m SepRetryMode) DisclosureVersion() string {
	switch m {
	case SepRetryNeverDispatched:
		return "sep-never-dispatched-v1"

	case SepRetryUnresolvedAfterWindow:
		return "sep-unknown-after-window-v1"

	default:
		return ""
	}
}

// SepRetryConsent binds an explicitly confirmed disclosure to a stable local
// operation. The digest is server-derived from persisted customer evidence,
// not a substitute for authenticating or identifying the customer.
type SepRetryConsent struct {
	OperationID       uuid.UUID
	Mode              SepRetryMode
	DisclosureVersion string
	EvidenceSHA256    string
	Confirmed         bool
}

// Validate checks the shape of recorded consent, not FC retry eligibility.
func (c SepRetryConsent) Validate() error {
	const op = "model.SepRetryConsent.Validate"

	if c.OperationID == uuid.Nil || !c.Confirmed || c.Mode.DisclosureVersion() == "" ||
		c.DisclosureVersion != c.Mode.DisclosureVersion() {
		return fmt.Errorf("%s: missing operation or mode-specific customer consent", op)
	}

	digest, err := hex.DecodeString(c.EvidenceSHA256)
	if err != nil || len(digest) != 32 || c.EvidenceSHA256 != strings.ToLower(c.EvidenceSHA256) {
		return fmt.Errorf("%s: invalid consent evidence digest", op)
	}

	return nil
}

// SepRetryAdmissionStatus describes the FC grant lifecycle, not bank finality.
type SepRetryAdmissionStatus string

const (
	SepRetryRecordedUnconsumed SepRetryAdmissionStatus = "recorded_unconsumed"
	SepRetryConsumed           SepRetryAdmissionStatus = "consumed"
)

// SepRetryAdmission is the evidence common to the two official FC admission
// responses. Scope (checkout source or collection ID/revision) and predecessor
// intent must independently match the durable originating command.
type SepRetryAdmission struct {
	ID                          string
	PreviousPaymentAttemptID    string
	AcceptedAt                  time.Time
	Mode                        SepRetryMode
	Status                      SepRetryAdmissionStatus
	ReplacementPaymentIntentID  *string
	ReplacementPaymentAttemptID *string
}

// Validate binds the evidence to the expected predecessor and mode. A recorded
// grant is not a guarantee of future consumption: FC rechecks its positive
// receipt fence when the exact replacement command is submitted.
func (a SepRetryAdmission) Validate(previousIntentID, previousAttemptID string, mode SepRetryMode) error {
	const op = "model.SepRetryAdmission.Validate"

	if !canonicalNonzeroUUID(a.ID) || !canonicalNonzeroUUID(previousIntentID) || !canonicalNonzeroUUID(previousAttemptID) ||
		a.PreviousPaymentAttemptID != previousAttemptID || a.AcceptedAt.IsZero() ||
		mode.DisclosureVersion() == "" || a.Mode != mode {
		return fmt.Errorf("%s: admission does not identify the expected predecessor and mode", op)
	}

	switch a.Status {
	case SepRetryRecordedUnconsumed:
		if a.ReplacementPaymentIntentID != nil || a.ReplacementPaymentAttemptID != nil {
			return fmt.Errorf("%s: unconsumed admission contains replacement identities", op)
		}

	case SepRetryConsumed:
		if a.ReplacementPaymentIntentID == nil || a.ReplacementPaymentAttemptID == nil ||
			!canonicalNonzeroUUID(*a.ReplacementPaymentIntentID) ||
			!canonicalNonzeroUUID(*a.ReplacementPaymentAttemptID) ||
			*a.ReplacementPaymentIntentID == previousIntentID || *a.ReplacementPaymentAttemptID == previousAttemptID {
			return fmt.Errorf("%s: consumed admission lacks distinct replacement identities", op)
		}

	default:
		return fmt.Errorf("%s: unknown admission status", op)
	}

	return nil
}

func canonicalNonzeroUUID(value string) bool {
	id, err := uuid.Parse(value)

	return err == nil && id != uuid.Nil && id.String() == value
}
