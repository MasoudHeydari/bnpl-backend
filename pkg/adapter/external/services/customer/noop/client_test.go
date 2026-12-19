package noop

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
)

func TestDisabledClientDoesNotFabricateResult(t *testing.T) {
	t.Parallel()

	result, err := New().ResolveByMobile(context.Background(), extcustomer.ResolveByMobileInput{})
	require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable))
	require.Equal(t, extcustomer.ResolveByMobileOutput{}, result)
}
