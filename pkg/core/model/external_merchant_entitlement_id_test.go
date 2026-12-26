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

func TestExternalMerchantEntitlementIDStrictWireFormats(t *testing.T) {
	const canonical = "550e8400-e29b-41d4-a716-446655440000"
	want, err := ParseExternalMerchantEntitlementID(canonical)
	require.NoError(t, err)

	for _, tc := range []struct {
		name  string
		wire  string
		valid bool
	}{
		{name: "canonical", wire: canonical, valid: true},
		{name: "uppercase", wire: strings.ToUpper(canonical), valid: true},
		{name: "compact", wire: strings.ReplaceAll(canonical, "-", ""), valid: true},
		{name: "uppercase_compact", wire: strings.ToUpper(strings.ReplaceAll(canonical, "-", "")), valid: true},
		{name: "braces", wire: "{" + canonical + "}", valid: true},
		{name: "URN", wire: "urn:uuid:" + canonical, valid: true},
		{name: "uppercase_URN", wire: "URN:UUID:" + strings.ToUpper(canonical), valid: true},
		{name: "zero", wire: "00000000-0000-0000-0000-000000000000"},
		{name: "zero_compact", wire: strings.Repeat("0", 32)},
		{name: "zero_braces", wire: "{00000000-0000-0000-0000-000000000000}"},
		{name: "zero_URN", wire: "urn:uuid:00000000-0000-0000-0000-000000000000"},
		{name: "empty"},
		{name: "whitespace_only", wire: " 	\n"},
		{name: "leading_whitespace", wire: " " + canonical},
		{name: "trailing_whitespace", wire: canonical + " "},
		{name: "wrapped_whitespace", wire: " " + canonical + " "},
		{name: "invalid_prefix", wire: "x" + canonical},
		{name: "invalid_suffix", wire: canonical + "y"},
		{name: "wrong_URN_prefix", wire: "urn:uuix:" + canonical},
		{name: "malformed_open_brace", wire: "[" + canonical + "}"},
		{name: "malformed_close_brace", wire: "{" + canonical + "]"},
		{name: "arbitrary_wrapper", wire: "x" + canonical + "y"},
		{name: "invalid_hex", wire: "550e840g" + canonical[8:]},
		{name: "invalid_compact_hex", wire: "g" + strings.ReplaceAll(canonical, "-", "")[1:]},
		{name: "invalid_hyphen", wire: canonical[:8] + "_" + canonical[9:]},
		{name: "shifted_hyphen", wire: canonical[:7] + "-0" + canonical[9:]},
		{name: "truncated", wire: canonical[:35]},
		{name: "oversized", wire: canonical + "abc"},
		{name: "embedded_space", wire: canonical[:10] + " " + canonical[11:]},
		{name: "embedded_null", wire: canonical[:10] + "\x00" + canonical[11:]},
		{name: "unicode", wire: "é" + canonical[2:]},
		{name: "unicode_wrapper", wire: "«" + canonical + "»"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parsed, parseErr := ParseExternalMerchantEntitlementID(tc.wire)
			var fromText, fromJSON, fromSQLText, fromSQLBytes ExternalMerchantEntitlementID
			textErr := fromText.UnmarshalText([]byte(tc.wire))
			encoded, marshalErr := json.Marshal(tc.wire)
			require.NoError(t, marshalErr)
			jsonErr := json.Unmarshal(encoded, &fromJSON)
			scanTextErr := fromSQLText.Scan(tc.wire)
			scanBytesErr := fromSQLBytes.Scan([]byte(tc.wire))
			if tc.valid {
				for _, err := range []error{parseErr, textErr, jsonErr, scanTextErr, scanBytesErr} {
					require.NoError(t, err)
				}

				for _, id := range []ExternalMerchantEntitlementID{parsed, fromText, fromJSON, fromSQLText, fromSQLBytes} {
					require.Equal(t, want, id)
					require.Equal(t, canonical, id.String())
				}
				return
			}

			for _, err := range []error{parseErr, textErr, jsonErr, scanTextErr, scanBytesErr} {
				require.Error(t, err)
			}

			for _, id := range []ExternalMerchantEntitlementID{parsed, fromText, fromJSON, fromSQLText, fromSQLBytes} {
				require.True(t, id.IsZero())
			}
		})
	}
}

func TestExternalMerchantEntitlementIDBinaryScan(t *testing.T) {
	const canonical = "550e8400-e29b-41d4-a716-446655440000"
	want, err := ParseExternalMerchantEntitlementID(canonical)
	require.NoError(t, err)
	binary, err := want.UUID().MarshalBinary()
	require.NoError(t, err)
	var id ExternalMerchantEntitlementID
	require.NoError(t, id.Scan(binary))
	require.Equal(t, want, id)

	// SQL binary UUID values are 16 raw bytes, unlike textual ingress.
	for _, invalid := range []any{nil, make([]byte, 16), []byte{}, "x" + canonical + "y"} {
		require.Error(t, id.Scan(invalid))
		require.Equal(t, want, id, "an invalid scan must not mutate the existing identifier")
	}
}
