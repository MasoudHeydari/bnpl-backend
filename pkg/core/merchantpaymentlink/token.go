package merchantpaymentlink

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	// TokenPrefix is the fixed prefix of every generated payment-link token.
	TokenPrefix = "mpl_"

	// tokenRandomBytes is the number of random bytes behind a public token.
	tokenRandomBytes = 32
)

// ErrInvalidTokenFormat is returned when a token does not have the shape
// produced by GeneratePublicToken. Callers must not reveal which check failed.
var ErrInvalidTokenFormat = errors.New("payment link token format is invalid")

// GeneratePublicToken returns a new high-entropy public token of the form
// "mpl_" followed by the unpadded base64url encoding of 32 bytes read from r.
// Pass crypto/rand.Reader in production. Never log the returned value.
func GeneratePublicToken(r io.Reader) (string, error) {
	const op = "merchantpaymentlink.GeneratePublicToken"

	buf := make([]byte, tokenRandomBytes)

	_, err := io.ReadFull(r, buf)
	if err != nil {
		return "", fmt.Errorf("%s: read random: %w", op, err)
	}

	return TokenPrefix + base64.RawURLEncoding.EncodeToString(buf), nil
}

// ValidatePublicTokenFormat reports whether token has the exact shape produced
// by GeneratePublicToken. It does not verify that the token is issued.
func ValidatePublicTokenFormat(token string) error {
	encoded, ok := strings.CutPrefix(token, TokenPrefix)
	if !ok || len(encoded) != base64.RawURLEncoding.EncodedLen(tokenRandomBytes) {
		return ErrInvalidTokenFormat
	}

	var raw [tokenRandomBytes]byte

	decoded, err := base64.RawURLEncoding.Strict().Decode(raw[:], []byte(encoded))
	if err != nil {
		return ErrInvalidTokenFormat
	}

	if decoded != tokenRandomBytes {
		return ErrInvalidTokenFormat
	}

	return nil
}
