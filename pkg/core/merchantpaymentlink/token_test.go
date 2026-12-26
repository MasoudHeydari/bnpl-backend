package merchantpaymentlink

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidatePublicTokenFormat_RequiresCanonicalEncoding(t *testing.T) {
	t.Parallel()

	token, err := GeneratePublicToken(strings.NewReader(strings.Repeat("a", tokenRandomBytes)))
	require.NoError(t, err)
	require.NoError(t, ValidatePublicTokenFormat(token))

	for _, input := range []string{
		token[:len(token)-1],
		token + "\n",
		token[:7] + "\r" + token[8:],
		token + "=",
		"X" + token[1:],
		token[:len(token)-1] + "B",
	} {
		require.ErrorIs(t, ValidatePublicTokenFormat(input), ErrInvalidTokenFormat)
	}
}

func BenchmarkValidatePublicTokenFormat(b *testing.B) {
	token, err := GeneratePublicToken(strings.NewReader(strings.Repeat("a", tokenRandomBytes)))
	if err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()

	for b.Loop() {
		if err := ValidatePublicTokenFormat(token); err != nil {
			b.Fatal(err)
		}
	}
}
