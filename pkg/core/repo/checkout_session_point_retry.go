package repo

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// PointCheckoutRetryTxQueryer fences an explicit replacement payment using the
// original claim without imposing the earlier, pre-contract checkout TTL.
type PointCheckoutRetryTxQueryer interface {
	LockPointRetrySource(context.Context, model.PointCheckoutFinancialConfirmation, bool) error
}
