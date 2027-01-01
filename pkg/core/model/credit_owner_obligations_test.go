package model_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestCreditOwnerObligations_HasOpen_UnreleasedCheckoutClaim(t *testing.T) {
	t.Parallel()

	obligations := model.CreditOwnerObligations{UnreleasedCheckoutClaims: 1}
	require.True(t, obligations.HasOpen())
}
