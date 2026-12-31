package merchantcommercialtermsrs

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/stretchr/testify/require"
)

func TestCommercialTermsRequestPreservesStrictBindingContract(t *testing.T) {
	for _, raw := range []string{`{}`, `{"terms":null}`, `{"terms":{}}`, `{"terms":{"currencies":[],"funding_models":[],"settlement_models":[]}}`, `{"terms":{"currencies":["IRR"],"currency":"IRR","funding_models":["platform_funded"],"settlement_models":["direct"],"risk_tier":"low","max_amount_minor":18446744073709551615,"max_tenure_months":12}}`, `{"terms":{"unknown":9}}`, `{"terms":{"max_amount_minor":-1}}`, `{"terms":{}} {}`} {
		t.Run(raw, func(t *testing.T) {
			var old struct {
				Terms *model.MerchantCommercialTerms `json:"terms" binding:"required"`
			}
			var got struct {
				Terms *commercialTermsRequest `json:"terms" binding:"required"`
			}
			oldReq := httptest.NewRequest("POST", "/", strings.NewReader(raw))
			oldReq.Header.Set("Content-Type", "application/json")
			newReq := httptest.NewRequest("POST", "/", strings.NewReader(strings.ReplaceAll(raw, `"max_amount_minor"`, `"max_purchase_amount_minor"`)))
			newReq.Header.Set("Content-Type", "application/json")
			oldErr := (commandJSON{}).Bind(oldReq, &old)
			err := (commandJSON{}).Bind(newReq, &got)
			require.Equal(t, oldErr == nil, err == nil)
			if oldErr == nil {
				require.Equal(t, *old.Terms, got.Terms.input())
			}
		})
	}
}
