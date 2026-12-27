package merchantpaymentlinkuc

import (
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

// CreateInput describes creation of a new logical payment link (version 1).
type CreateInput struct {
	ExternalMerchantID model.ExternalMerchantID
	OutletScope        model.MerchantOutletScope
	ExternalOutletID   model.ExternalOutletID
	IdempotencyKey     string
}

// CreateOutput carries the new link and its show-once public token.
type CreateOutput struct {
	LinkID             model.MerchantPaymentLinkID
	RootLinkID         model.MerchantPaymentLinkID
	ExternalMerchantID model.ExternalMerchantID
	ExternalOutletID   model.ExternalOutletID
	PurchaseChannel    model.PurchaseChannel
	Version            int64
	Status             model.MerchantPaymentLinkStatus
	PublicToken        string
	ValidFrom          time.Time
	ExpiresAt          time.Time
	Replayed           bool
}

// GetInput identifies a payment link version (or any version in the root chain).
type GetInput struct {
	ExternalMerchantID model.ExternalMerchantID
	OutletScope        model.MerchantOutletScope
	LinkID             model.MerchantPaymentLinkID
}

// LinkView is the merchant-facing view of one payment link version without the
// public token.
type LinkView struct {
	LinkID             model.MerchantPaymentLinkID
	RootLinkID         model.MerchantPaymentLinkID
	ExternalMerchantID model.ExternalMerchantID
	ExternalOutletID   model.ExternalOutletID
	PointID            *model.MerchantAcceptancePointID
	ActivationRevision int64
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

// GetOutput returns one payment link version.
type GetOutput struct {
	Link LinkView
}

// ListInput identifies the merchant whose current links should be listed.
type ListInput struct {
	ExternalMerchantID model.ExternalMerchantID
	OutletScope        model.MerchantOutletScope
	PointID            *model.MerchantAcceptancePointID
}

// ListOutput is the merchant-facing current link collection.
type ListOutput struct {
	Items []LinkView
}

// RotateInput describes rotation of the active version of a logical link.
type RotateInput struct {
	Auth               permission.AuthContext
	ExternalMerchantID model.ExternalMerchantID
	OutletScope        model.MerchantOutletScope
	LinkID             model.MerchantPaymentLinkID
	GracePeriod        *time.Duration
	IdempotencyKey     string
}

// RetiringLink describes the version superseded by a rotation.
type RetiringLink struct {
	LinkID     model.MerchantPaymentLinkID
	Version    int64
	ValidUntil time.Time
}

// RotateOutput carries the new version and its show-once public token.
type RotateOutput struct {
	LinkID             model.MerchantPaymentLinkID
	RootLinkID         model.MerchantPaymentLinkID
	ExternalMerchantID model.ExternalMerchantID
	PointID            *model.MerchantAcceptancePointID
	ActivationRevision int64
	// PreviewOnly identifies internal-only preparation, not purchase readiness.
	PreviewOnly bool
	Version     int64
	Status      model.MerchantPaymentLinkStatus
	PublicToken string
	ValidFrom   time.Time
	Retiring    *RetiringLink
	ExpiresAt   time.Time
	Replayed    bool
}

// RevokeInput identifies a link version (or any version in its root) to revoke.
type RevokeInput struct {
	ExternalMerchantID model.ExternalMerchantID
	OutletScope        model.MerchantOutletScope
	LinkID             model.MerchantPaymentLinkID
}

// RevokeOutput reports the revoked active/retiring versions of the root.
type RevokeOutput struct {
	RootLinkID model.MerchantPaymentLinkID
	RevokedIDs []model.MerchantPaymentLinkID
	RevokedAt  time.Time
}

// ExpireDueInput bounds a background expiry sweep.
type ExpireDueInput struct {
	Limit int
}

// ExpireDueOutput reports how many retiring links were expired.
type ExpireDueOutput struct {
	ExpiredCount int
}

// HistoryInput identifies a logical link whose versions should be listed.
type HistoryInput struct {
	ExternalMerchantID model.ExternalMerchantID
	OutletScope        model.MerchantOutletScope
	LinkID             model.MerchantPaymentLinkID
}

// HistoryOutput lists all versions of a logical link, newest first.
type HistoryOutput struct {
	Items []LinkView
}
