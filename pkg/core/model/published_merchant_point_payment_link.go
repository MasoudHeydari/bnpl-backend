package model

import "time"

// PublishedMerchantPointPaymentLink pins an independently published link to
// the exact lifecycle revision that made its Acceptance Point active.
type PublishedMerchantPointPaymentLink struct {
	Scope              MerchantPointPaymentLinkScope
	Link               MerchantPointPaymentLink
	ActivationRevision int64
	Plan               PointActivationPlanSelection
	ValidFrom          time.Time
}
