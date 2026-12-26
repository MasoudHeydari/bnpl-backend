package model

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestExternalMerchantEntitlementID(t *testing.T) {
	const canonical = "bb104993-3dc3-53d0-b334-5875c31a4905"
	id, err := ParseExternalMerchantEntitlementID(canonical)
	require.NoError(t, err)
	require.False(t, id.IsZero())
	for _, raw := range []string{strings.ToUpper(canonical), strings.ReplaceAll(canonical, "-", "")} {
		parsed, err := ParseExternalMerchantEntitlementID(raw)
		require.NoError(t, err)
		require.Equal(t, id, parsed)
		require.Equal(t, canonical, parsed.String())
	}

	encoded, err := json.Marshal(id)
	require.NoError(t, err)
	require.Equal(t, `"`+canonical+`"`, string(encoded))
	var decoded ExternalMerchantEntitlementID
	require.NoError(t, json.Unmarshal(encoded, &decoded))
	require.Equal(t, id, decoded)

	for _, raw := range []string{"", "invalid", "00000000-0000-0000-0000-000000000000"} {
		parsed, err := ParseExternalMerchantEntitlementID(raw)
		require.Error(t, err)
		require.True(t, parsed.IsZero())
		require.Error(t, json.Unmarshal([]byte(`"`+raw+`"`), &decoded))
	}

	value, err := id.Value()
	require.NoError(t, err)
	require.NoError(t, decoded.Scan(value))
	require.Equal(t, id, decoded)
	require.Error(t, decoded.Scan("00000000-0000-0000-0000-000000000000"))
	_, err = (ExternalMerchantEntitlementID{}).Value()
	require.Error(t, err)
}
