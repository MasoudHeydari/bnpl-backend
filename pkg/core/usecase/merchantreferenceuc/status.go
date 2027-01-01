package merchantreferenceuc

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// mapMerchantCommercialStatus projects the Merchant-owned commercial status
// without deriving the BNPL-owned MerchantProfile.Status.
func mapMerchantCommercialStatus(status merchant.OperationalStatus) (model.MerchantCommercialStatus, error) {
	const op = "merchantreferenceuc.mapMerchantCommercialStatus"

	switch status {
	case merchant.OperationalStatusActive:
		return model.ActiveMerchantCommercialStatus, nil

	case merchant.OperationalStatusInactive:
		return model.InactiveMerchantCommercialStatus, nil

	case merchant.OperationalStatusSuspended:
		return model.SuspendedMerchantCommercialStatus, nil

	case merchant.OperationalStatusClosed:
		return model.ClosedMerchantCommercialStatus, nil

	default:
		return "", fmt.Errorf("%s: unsupported commercial status: %w", op, merchant.ErrProtocolFailure)
	}
}

func mapOutletStatus(status merchant.OperationalStatus) (model.OutletStatus, error) {
	const op = "merchantreferenceuc.mapOutletStatus"

	switch status {
	case merchant.OperationalStatusActive:
		return model.ActiveOutletStatus, nil

	case merchant.OperationalStatusInactive:
		return model.PendingReviewOutletStatus, nil

	case merchant.OperationalStatusSuspended:
		return model.SuspendedOutletStatus, nil

	case merchant.OperationalStatusClosed:
		return model.TerminatedOutletStatus, nil

	default:
		return "", fmt.Errorf("%s: unsupported outlet status: %w", op, merchant.ErrProtocolFailure)
	}
}
