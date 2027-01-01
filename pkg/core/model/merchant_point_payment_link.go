package model

import "time"

// MerchantPointPaymentLinkScope identifies the exact BNPL point owner, not
// a merchant outlet scope. It must come from an authorized point command.
type MerchantPointPaymentLinkScope struct {
	MerchantProfileID  MerchantProfileID
	ExternalMerchantID ExternalMerchantID
	AcceptancePointID  MerchantAcceptancePointID
}

// MerchantPointPaymentLink is an internal, outlet-free version. A prepared
// link is not returned by the customer or outlet-facing link repositories.
type MerchantPointPaymentLink struct {
	ID         MerchantPaymentLinkID     `db:"id"`
	RootLinkID MerchantPaymentLinkID     `db:"root_link_id"`
	Version    int64                     `db:"version"`
	Status     MerchantPaymentLinkStatus `db:"status"`
	ValidUntil *time.Time                `db:"valid_until"`
}
