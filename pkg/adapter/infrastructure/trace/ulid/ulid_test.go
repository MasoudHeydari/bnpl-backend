package ulid

import (
	"testing"

	"github.com/google/uuid"
	oklogulid "github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"
)

func TestProvider_IDFormats(t *testing.T) {
	t.Parallel()

	provider := New()

	_, err := oklogulid.Parse(provider.NewTraceID())
	require.NoError(t, err)

	_, err = oklogulid.Parse(provider.NewRequestID())
	require.NoError(t, err)

	_, err = oklogulid.Parse(provider.Generate())
	require.NoError(t, err)

	_, err = uuid.Parse(provider.NewCorrelationID())
	require.NoError(t, err)
}

type fixedCorrelationIDGenerator string

func (g fixedCorrelationIDGenerator) Generate() string {
	return string(g)
}

func TestProvider_NewCorrelationIDUsesUUIDGenerator(t *testing.T) {
	t.Parallel()

	provider := New()
	provider.correlationIDGenerator = fixedCorrelationIDGenerator("delegated-correlation-id")

	require.Equal(t, "delegated-correlation-id", provider.NewCorrelationID())
}
