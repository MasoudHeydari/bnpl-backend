package contractuc

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestCheckoutPreviouslyReservedWithoutOriginalCommandFailsClosed(t *testing.T) {
	t.Parallel()

	// No repository or provider dependency: a previously reserved attempt
	// without its original command must never rebuild a new request.
	uc := &UseCase{}
	attempt := model.PaymentAttempt{
		Purpose:                            model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
		FinancialSessionCreateAttemptCount: 1,
	}
	_, _, err := uc.checkoutSessionCreateCommand(context.Background(), model.Contract{}, attempt)
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "%v", err)

	attempt.FinancialSessionCreateRequest = json.RawMessage("{broken")
	_, _, err = uc.checkoutSessionCreateCommand(context.Background(), model.Contract{}, attempt)
	require.True(t, cerr.IsCode(err, cerr.CodeInternalError), "%v", err)
}
