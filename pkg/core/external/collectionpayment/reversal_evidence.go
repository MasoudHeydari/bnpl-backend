package collectionpayment

import (
	"fmt"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// BankReversalEvidence records the independent FC reversal identity and
// accounting outcome. Provider reversal alone does not reverse a local posting.
type BankReversalEvidence struct {
	ReversalID                string
	PaymentAttemptID          string
	ProviderEvidenceReference string
	AmountMinor               uint64
	Currency                  model.Currency
	ObservedAt                time.Time
	ProviderOccurredAt        *time.Time
	PostingOutcome            PostingOutcome
}

func (r BankReversalEvidence) Validate(currency model.Currency) error {
	const op = "collectionpayment.BankReversalEvidence.Validate"
	if strings.TrimSpace(r.ReversalID) == "" || strings.TrimSpace(r.PaymentAttemptID) == "" ||
		strings.TrimSpace(r.ProviderEvidenceReference) == "" || r.AmountMinor == 0 ||
		!r.Currency.IsValid() || r.Currency != currency || r.ObservedAt.IsZero() ||
		(r.ProviderOccurredAt != nil && r.ProviderOccurredAt.IsZero()) {
		return fmt.Errorf("%s: invalid FC reversal identity, money or observation time", op)
	}

	switch r.PostingOutcome {
	case NotPosted, PostingPending, Posted, ReversalPending, Reversed:
		return nil
	default:
		return fmt.Errorf("%s: unknown FC reversal posting outcome", op)
	}
}

// HasReversalEvidence also recognizes authoritative aggregate reversal signals
// without a detail record. Absence of an identity is never evidence of safety.
func (r Result) HasReversalEvidence() bool {
	return r.Status == BankReversed || r.ProviderOutcome == ProviderReversed ||
		r.PostingOutcome == ReversalPending || r.PostingOutcome == Reversed || len(r.BankReversals) != 0
}
