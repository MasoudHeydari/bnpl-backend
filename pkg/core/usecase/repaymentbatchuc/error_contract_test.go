package repaymentbatchuc

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
)

func TestSpecializedErrorPreservesPublicContract(t *testing.T) {
	t.Parallel()
	cause := errors.New("underlying diagnostic")
	err := businessPartnerPayerNotSupportedError(cause)
	var typed *cerr.Error
	require.ErrorAs(t, err, &typed)
	require.ErrorIs(t, err, cause)
	require.Same(t, cause, typed.Unwrap())
	require.Equal(t, cerr.CodeInvalidArgument, typed.Code)
	require.Equal(t, cerr.MessageKey("error.business_partner_payer_not_supported"), typed.MessageKey)
	require.Nil(t, typed.MessageParams)
	require.Equal(t, cerr.Details{Fields: []string{"payer"}}, typed.Details)
}
