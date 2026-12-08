package contractuc

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// NewCreditUsageGuard fail-closes new financed commitments when collections
// (or other) restrictions prohibit new credit usage. Lock the legal
// person before customer/contract rows; then check current restrictions before
// a new commitment. Replays of existing commitments stay idempotent.
type NewCreditUsageGuard interface {
	purchasegate.GuaranteeEvidenceResolver

	LockCreditOwnerForCheckout(
		ctx context.Context,
		tx repo.Tx,
		externalSubjectID model.ExternalSubjectID,
	) error

	AssertNewCreditAllowed(
		ctx context.Context,
		tx repo.Tx,
		customerID model.CustomerID,
		currency model.Currency,
		now time.Time,
	) error
}

var _ NewCreditUsageGuard = (*purchasegate.Guard)(nil)
