package creditallocationrs

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func compareCreditInput[T any, R any](t *testing.T, mapper func(R) T, samples ...string) {
	t.Helper()
	for _, sample := range samples {
		var before T
		oldDecoder := json.NewDecoder(strings.NewReader(sample))
		oldDecoder.DisallowUnknownFields()
		oldErr := oldDecoder.Decode(&before)
		var request R
		newDecoder := json.NewDecoder(strings.NewReader(sample))
		newDecoder.DisallowUnknownFields()
		newErr := newDecoder.Decode(&request)
		require.Equal(t, oldErr == nil, newErr == nil, "sample: %s", sample)
		if oldErr == nil {
			require.Equal(t, before, mapper(request), "sample: %s", sample)
		}
	}
}

func TestCreditAllocationTransportPreservesInputContract(t *testing.T) {
	common := []string{"{}", "null", "", "{", "{\"unknown\":true}"}
	compareCreditInput(t, toEligibilityInput, append(common, "{\"national_code\":\"0012345678\",\"group_code\":null}", "{\"group_code\":\"\"}")...)
	compareCreditInput(t, toRuleInput, append(common, "{\"scope\":\"group\",\"group_code\":\"workers\",\"currency\":\"IRR\",\"credit_kind\":\"pay_in_installments\",\"strategy\":\"fixed_limit\",\"fixed_amount_minor\":18446744073709551615}", "{\"fixed_amount_minor\":18446744073709551616}", "{\"eligibility_id\":\"invalid\"}")...)
	compareCreditInput(t, toDefaultInput, append(common, "{\"enabled\":null}", "{\"enabled\":false}", "{\"enabled\":true,\"currency\":\"IRR\",\"credit_kind\":\"pay_next_month\"}")...)
}
