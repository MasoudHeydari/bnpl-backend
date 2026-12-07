package merchant

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ErrPaymentLinkCreateNotAllowed means Merchant presence facts do not currently
// permit creating a payment link for the requested merchant/outlet/presence.
var ErrPaymentLinkCreateNotAllowed = errors.New("merchant presence denies payment link create")

// PresenceRef is the Merchant-owned presence projection used for payment-link
// admission. Presence identity and attribution are owned by Merchant Service.
type PresenceRef struct {
	PresenceID       model.ExternalMerchantPresenceID
	MerchantID       model.ExternalMerchantID
	OutletID         model.ExternalOutletID
	Kind             model.OutletPresence
	Status           OperationalStatus
	DisplayName      string
	AggregateVersion int64
}

// BelongsTo reports whether the presence is attributable to merchantID/outletID.
func (p PresenceRef) BelongsTo(
	merchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
) bool {
	return !p.PresenceID.IsZero() &&
		p.MerchantID == merchantID &&
		p.OutletID == outletID &&
		!merchantID.IsZero() &&
		!outletID.IsZero()
}

// ValidVersions reports whether the presence carries a usable aggregate version.
func (p PresenceRef) ValidVersions() bool {
	return p.AggregateVersion > 0
}

// PresenceClient reads Merchant-owned presence projections for payment-link
// binding and admission.
//
// Transport failures are retryable unless ErrBlocked or ErrReferenceNotFound is
// returned. Callers must fail closed when presence is not attributable to the
// requested merchant/outlet.
type PresenceClient interface {
	GetPresence(
		ctx context.Context,
		merchantID model.ExternalMerchantID,
		presenceID model.ExternalMerchantPresenceID,
	) (PresenceRef, error)
}

// AdmitPaymentLinkCreate fails closed unless Merchant presence facts permit
// creating a payment link for merchantID/outletID/presenceID: the presence
// exists, is attributable to that merchant and outlet, is ACTIVE, and has a
// usable aggregate version.
//
// It performs a network call and MUST be invoked outside any database
// transaction.
func AdmitPaymentLinkCreate(
	ctx context.Context,
	client PresenceClient,
	merchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
	presenceID model.ExternalMerchantPresenceID,
) (PresenceRef, error) {
	const op = "merchant.AdmitPaymentLinkCreate"

	if client == nil {
		return PresenceRef{}, fmt.Errorf("%s: presence client is required: %w", op, ErrPaymentLinkCreateNotAllowed)
	}

	if merchantID.IsZero() || outletID.IsZero() || presenceID.IsZero() {
		return PresenceRef{}, fmt.Errorf("%s: merchant, outlet and presence are required: %w", op, ErrPaymentLinkCreateNotAllowed)
	}

	presence, err := client.GetPresence(ctx, merchantID, presenceID)
	if err != nil {
		return PresenceRef{}, fmt.Errorf("%s: get presence reference: %w", op, err)
	}

	if !presence.BelongsTo(merchantID, outletID) {
		return PresenceRef{}, fmt.Errorf("%s: presence not attributable to merchant/outlet: %w", op, ErrPaymentLinkCreateNotAllowed)
	}

	if !presence.ValidVersions() || presence.Status != OperationalStatusActive {
		return PresenceRef{}, fmt.Errorf("%s: payment link create not allowed: %w", op, ErrPaymentLinkCreateNotAllowed)
	}

	if !presence.Kind.IsValid() {
		return PresenceRef{}, fmt.Errorf("%s: presence kind invalid: %w", op, ErrPaymentLinkCreateNotAllowed)
	}

	return presence, nil
}
