package merchantuc

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
)

func TestPurchaseChannelInvalidErrorPreservesPublicContract(t *testing.T) {
	t.Parallel()
	var typed *cerr.Error
	require.ErrorAs(t, purchaseChannelInvalidError(), &typed)
	require.Nil(t, typed.Unwrap())
	require.Equal(t, cerr.CodeInvalidArgument, typed.Code)
	require.Equal(t, cerr.MessageKey("error.purchase_channel_invalid"), typed.MessageKey)
	require.Nil(t, typed.MessageParams)
	require.Equal(t, cerr.Details{Fields: []string{"purchase_channel"}, Violations: []cerr.Violation{{Code: "INVALID", MessageKey: "error.purchase_channel_invalid", Fields: []string{"purchase_channel"}}}}, typed.Details)
}
