package serdser

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDecodeStrictJSON(t *testing.T) {
	type request struct{ Value uint64 }
	cases := []struct {
		body                string
		trailing, wantError bool
	}{
		{"{}", false, false},
		{"null", false, false},
		{"", false, true},
		{"{", false, true},
		{"{\"unknown\":1}", false, true},
		{"{\"Value\":18446744073709551615}", false, false},
		{"{\"Value\":18446744073709551616}", false, true},
		{"{} {}", true, false},
		{"{} {", true, true},
		{"{} null", true, false},
	}
	for _, c := range cases {
		var r request
		trailing, err := DecodeStrictJSON(strings.NewReader(c.body), &r)
		require.Equal(t, c.trailing, trailing, c.body)
		require.Equal(t, c.wantError, err != nil, c.body)
	}
}
