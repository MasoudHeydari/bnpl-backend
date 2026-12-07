package merchantpaymentlinkuc

import (
	"fmt"
	"strconv"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const fingerprintVersion = "v1"

func createFingerprint(
	merchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
	presenceID model.ExternalMerchantPresenceID,
) string {
	return fmt.Sprintf(
		"%s|create|%s|%s|%s",
		fingerprintVersion,
		merchantID.UUID(),
		outletID.UUID(),
		presenceID.UUID(),
	)
}

func rotateFingerprint(
	merchantID model.ExternalMerchantID,
	rootID model.MerchantPaymentLinkID,
	effectiveGrace time.Duration,
) string {
	return fmt.Sprintf(
		"%s|rotate|%s|%s|%s",
		fingerprintVersion,
		merchantID.UUID(),
		rootID.UUID(),
		strconv.FormatInt(effectiveGrace.Nanoseconds(), 10),
	)
}
