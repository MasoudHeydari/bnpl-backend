package merchantreferenceuc

import "github.com/parstis/bnpl-backend/pkg/core/model"

// LifecycleInput is a normalized Merchant/Outlet/Participation lifecycle wake-up.
type LifecycleInput struct {
	Event             model.InboxEvent
	MerchantID        model.ExternalMerchantID
	OutletID          model.ExternalOutletID
	RequestID         model.MerchantParticipationRequestID
	AggregateVersion  int64
	ConsumerName      string
	InvalidateOutlets bool
	SingleOutletOnly  bool
}
