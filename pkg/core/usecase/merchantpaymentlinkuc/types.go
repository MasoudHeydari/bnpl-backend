package merchantpaymentlinkuc

import (
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// LinkView is the merchant-facing view of one payment link version without the
// public token.
type LinkView struct {
	LinkID             model.MerchantPaymentLinkID
	RootLinkID         model.MerchantPaymentLinkID
	ExternalMerchantID model.ExternalMerchantID
	ExternalOutletID   model.ExternalOutletID
	PointID            *model.MerchantAcceptancePointID
	ActivationRevision int64
	PointPlan          model.PointActivationPlanSelection
	// PreviewOnly identifies internal-only preparation, not purchase readiness.
	PreviewOnly     bool
	PurchaseChannel model.PurchaseChannel
	Version         int64
	Status          model.MerchantPaymentLinkStatus
	// LifecycleUsable only describes the version status and deadline, not merchant admission.
	LifecycleUsable bool
	ValidFrom       time.Time
	ValidUntil      *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// RetiringLink describes the version superseded by a rotation.
type RetiringLink struct {
	LinkID     model.MerchantPaymentLinkID
	Version    int64
	ValidUntil time.Time
}
