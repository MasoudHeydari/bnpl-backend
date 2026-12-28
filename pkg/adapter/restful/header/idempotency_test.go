package header

import (
	"net/http"
	"strings"
	"testing"
)

func TestCheckoutIdempotencyKey(t *testing.T) {
	for _, test := range []struct {
		name   string
		values []string
		want   string
		valid  bool
	}{
		{name: "missing"},
		{name: "empty", values: []string{" "}},
		{name: "multiple", values: []string{"a", "b"}},
		{name: "duplicate", values: []string{"a", "a"}},
		{name: "coalesced", values: []string{"a,b"}},
		{name: "too long", values: []string{strings.Repeat("x", 257)}},
		{name: "trim", values: []string{" command "}, want: "command", valid: true},
		{name: "one byte", values: []string{"x"}, want: "x", valid: true},
		{name: "256 bytes", values: []string{strings.Repeat("x", 256)}, want: strings.Repeat("x", 256), valid: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := http.Header{}
			for _, value := range test.values {
				h.Add(IdempotencyKey, value)
			}
			got, ok := CheckoutIdempotencyKey(h)
			if ok != test.valid || (ok && got != test.want) {
				t.Fatalf("got (%q,%v), want (%q,%v)", got, ok, test.want, test.valid)
			}
		})
	}
}
