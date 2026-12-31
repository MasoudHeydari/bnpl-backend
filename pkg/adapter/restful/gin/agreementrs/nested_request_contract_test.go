package agreementrs

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin/binding"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/stretchr/testify/require"
)

func TestMerchantTermsRequestPreservesBindingContract(t *testing.T) {
	for _, raw := range []string{`{}`, `null`, `{"plan_ids":[],"purchase_channels":[]}`, `{"plan_ids":["eb0d516e-6cb3-4f35-9f22-e2533ef108f8"],"purchase_channels":["online"],"commission_min_bps":0,"commission_max_bps":100,"unknown":9}`, `{"plan_ids":["invalid"]}`, `{"commission_min_bps":-1}`, `{"purchase_channels":null,"plan_ids":null}`} {
		t.Run(raw, func(t *testing.T) {
			var old agreementuc.MerchantTermsProposal
			var got merchantTermsRequest
			oldErr := binding.JSON.Bind(httptest.NewRequest("POST", "/", strings.NewReader(raw)), &old)
			err := binding.JSON.Bind(httptest.NewRequest("POST", "/", strings.NewReader(strings.ReplaceAll(raw, `"plan_ids"`, `"financing_plan_ids"`))), &got)
			require.Equal(t, oldErr == nil, err == nil)
			if oldErr == nil {
				require.Equal(t, old, got.input())
			}
		})
	}
}

// The exact legal value-object codec remains the request field type; Gin must
// not accept duplicate/unknown fields or a nonobject through the exception.
func TestSigningScopeRequestPreservesStrictCodec(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		valid bool
	}{
		{`{"version":1,"agreement_type":"merchant_cooperation"}`, true},
		{`{"version":1,"version":2}`, false},
		{`{"version":1,"unknown":2}`, false},
		{`null`, false}, {`[]`, false}, {`{"version":"1"}`, false},
	} {
		var old model.SigningScope
		var got submitAuthorityRequest
		req := httptest.NewRequest("POST", "/", strings.NewReader(`{"command_id":"eb0d516e-6cb3-4f35-9f22-e2533ef108f8","party_id":"eb0d516e-6cb3-4f35-9f22-e2533ef108f8","scope":`+tc.raw+`}`))
		oldErr := old.UnmarshalJSON([]byte(tc.raw))
		err := binding.JSON.Bind(req, &got)
		require.Equal(t, tc.valid, oldErr == nil, tc.raw)
		require.Equal(t, tc.valid, err == nil, tc.raw)
		if tc.valid {
			require.Equal(t, old, got.Scope)
		}
	}
}
