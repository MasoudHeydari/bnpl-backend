package bootstrap

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	paymentlimitsv1 "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/paymentlimits/v1"
)

// TestPaymentLimitSwaggerContract fences the necessary literal in the
// generator from drifting away from the only runtime policy.
func TestPaymentLimitSwaggerContract(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile(filepath.Join(moduleRoot(t), "gen", "swagger", "swagger.json"))
	require.NoError(t, err)

	var spec struct {
		Definitions map[string]struct {
			Properties map[string]struct {
				MaxItems int `json:"maxItems"`
				MinItems int `json:"minItems"`
			} `json:"properties"`
		} `json:"definitions"`
	}
	require.NoError(t, json.Unmarshal(data, &spec))

	ids := spec.Definitions["repaymentbatchrs.CreateRepaymentRequestSchema"].Properties["installment_ids"]
	require.Equal(t, paymentlimitsv1.MaxCollectionItems, ids.MaxItems)
	require.Equal(t, 1, ids.MinItems)
}
