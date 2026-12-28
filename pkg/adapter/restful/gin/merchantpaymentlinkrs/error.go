package merchantpaymentlinkrs

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
)

func errPointPublicationNotConfigured(op string) error {
	return cerr.NewPublic(
		cerr.CodeServiceUnavailable,
		"error.point_payment_link_checkout_not_ready",
		fmt.Errorf("%s: Point payment-link publication is not configured", op),
		cerr.Details{},
	)
}
