package header

import (
	"net/http"
	"strings"
)

const (
	// IdempotencyKey identifies a client-supplied idempotency token for safe retries.
	IdempotencyKey = "Idempotency-Key"
)

// CheckoutIdempotencyKey reads one unambiguous client command key.
// Comma-joined values cannot distinguish an original header from coalesced
// duplicates at a proxy and are therefore rejected.
func CheckoutIdempotencyKey(headers http.Header) (string, bool) {
	values := headers.Values(IdempotencyKey)
	if len(values) != 1 {
		return "", false
	}

	key := strings.TrimSpace(values[0])
	return key, key != "" && len(key) <= 256 && !strings.Contains(key, ",")
}
