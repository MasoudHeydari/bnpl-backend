package repo

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// MerchantPointPaymentLinkTxQueryer is the internal point-link storage surface.
// The caller holds the owning merchant fence. Outlet authority never grants access.
type MerchantPointPaymentLinkTxQueryer interface {
	CreatePointRoot(context.Context, model.MerchantPointPaymentLinkScope, model.MerchantPaymentLinkID, string, time.Time) (model.MerchantPointPaymentLink, error)
	LockPointVersion(context.Context, model.MerchantPointPaymentLinkScope, model.MerchantPaymentLinkID) (model.MerchantPointPaymentLink, error)
	LockPointLiveVersions(context.Context, model.MerchantPointPaymentLinkScope, model.MerchantPaymentLinkID) ([]model.MerchantPointPaymentLink, error)
	InsertPointSuccessor(context.Context, model.MerchantPointPaymentLinkScope, model.MerchantPointPaymentLink, model.MerchantPaymentLinkID, string, time.Time) (model.MerchantPointPaymentLink, error)
	TransitionPointVersion(context.Context, model.MerchantPointPaymentLinkScope, model.MerchantPaymentLinkID, model.MerchantPaymentLinkStatus, model.MerchantPaymentLinkStatus, *time.Time, time.Time) error
	RevokePointRoot(context.Context, model.MerchantPointPaymentLinkScope, model.MerchantPaymentLinkID, time.Time) ([]model.MerchantPaymentLinkID, error)
}
