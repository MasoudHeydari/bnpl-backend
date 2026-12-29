package collectionpayment

import (
	"encoding/hex"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// AcceptedSnapshot is immutable FC acceptance metadata. Fingerprint binds
// the complete wire economics (source, participants, money and all nested item
// evidence), not the aggregate lifecycle or the caller's idempotency key.
type AcceptedSnapshot struct {
	Fingerprint string
	AcceptedAt  time.Time
	ExpiresAt   time.Time
	AmountMinor uint64
	Currency    model.Currency
}

func (s AcceptedSnapshot) Validate() error {
	raw, err := hex.DecodeString(s.Fingerprint)
	if err != nil || len(raw) != 32 || s.AcceptedAt.IsZero() || !s.ExpiresAt.Equal(s.AcceptedAt.Add(10*time.Minute)) || s.AmountMinor == 0 || !s.Currency.IsValid() {
		return fmt.Errorf("invalid immutable collection acceptance")
	}
	return nil
}
