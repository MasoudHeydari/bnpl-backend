package creditallocationrs

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/creditallocationuc"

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

func TestCreditAllocationResponseProjectionPreservesWire(t *testing.T) {
	for _, old := range []model.CreditAllocationRule{{}, {FixedAmountMinor: 18446744073709551615, Version: 2, GroupCode: new(string)}} {
		before, err := json.Marshal(old)
		require.NoError(t, err)
		after, err := json.Marshal(toCreditAllocationRuleResponse(old))
		require.NoError(t, err)
		require.JSONEq(t, string(before), string(after))
	}
	var out creditallocationuc.EligibilityOutput
	out.Entry.NationalCode = "0012345678"
	before, err := json.Marshal(out)
	require.NoError(t, err)
	after, err := json.Marshal(toEligibilityOutputResponse(out))
	require.NoError(t, err)
	require.JSONEq(t, string(before), string(after))
}

// The strict HTTP decoder does not enforce Gin binding tags; required domain
// fields are validated by the UseCase. Preserve false vs missing pointer and
// strict media type, unknown-field and trailing-body rejection at this edge.
func TestCreditAllocationStrictRuleBindingContract(t *testing.T) {
	for _, tc := range []struct {
		name, contentType, body, golden string
		status                          int
	}{
		{"disabled", "application/json", `{"credit_kind":"pay_next_month","currency":"IRR","enabled":false}`, `{"credit_kind":"pay_next_month","currency":"IRR","enabled":false}`, http.StatusOK},
		{"missing_enabled", "application/json", `{"credit_kind":"pay_in_installments","currency":"IRR"}`, `{"credit_kind":"pay_in_installments","currency":"IRR","enabled":null}`, http.StatusOK},
		{"unknown_field", "application/json", `{"enabled":true,"amount_minor":1}`, "", http.StatusBadRequest},
		{"trailing_object", "application/json", `{"enabled":true} {}`, "", http.StatusBadRequest},
		{"unsupported_media", "text/plain", `{"enabled":true}`, "", http.StatusUnsupportedMediaType},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPut, "/credit-allocation/default", strings.NewReader(tc.body))
			c.Request.Header.Set("Content-Type", tc.contentType)
			input, ok := parseDefaultInput(c)
			require.Equal(t, tc.status == http.StatusOK, ok)
			require.Equal(t, tc.status, recorder.Code)
			if ok {
				encoded, err := json.Marshal(input)
				require.NoError(t, err)
				require.Equal(t, tc.golden, string(encoded))
			}
		})
	}
}
