package installmentrepaymentuc

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
)

func TestSpecializedErrorPreservesPublicContract(t *testing.T) {
	t.Parallel()
	cause := errors.New("underlying diagnostic")
	err := cashAdjustmentRequiredError(cause)
	var typed *cerr.Error
	require.ErrorAs(t, err, &typed)
	require.ErrorIs(t, err, cause)
	require.Same(t, cause, typed.Unwrap())
	require.Equal(t, cerr.CodeConflict, typed.Code)
	require.Equal(t, cerr.MessageKey("error.installment_financial_adjustment_required"), typed.MessageKey)
	require.Nil(t, typed.MessageParams)
	require.Equal(t, cerr.Details{}, typed.Details)
}
