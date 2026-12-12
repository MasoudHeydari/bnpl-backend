package decisionuc

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// previousMonthlyCycleUnpaid checks the BNPL contractual installment state.
// A prior month's pending installment blocks NEW monthly spending starting at
// midnight on the first of the next Jalali month, even though its due date is
// the fifth. The rule neither changes credit limit nor marks money settled.
func previousMonthlyCycleUnpaid(
	ctx context.Context,
	q repo.CreditAccountProductQueryer,
	customerID model.CustomerID,
	currency model.Currency,
	now time.Time,
) (bool, error) {
	return purchasegate.PreviousMonthlyCycleUnpaid(ctx, q, customerID, currency, now)
}
