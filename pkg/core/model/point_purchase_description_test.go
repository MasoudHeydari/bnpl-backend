package model

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidatePointPurchaseDescription(t *testing.T) {
	for _, value := range []string{"", "سفارش ۱۲۳", strings.Repeat("م", MaxPointPurchaseDescriptionLength)} {
		require.NoError(t, ValidatePointPurchaseDescription(value))
	}
	for _, value := range []string{strings.Repeat("م", MaxPointPurchaseDescriptionLength+1), "line\nfeed", string([]byte{0xff})} {
		require.ErrorIs(t, ValidatePointPurchaseDescription(value), ErrInvalidPointPurchaseDescription)
	}
}
