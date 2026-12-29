package checkoutprojection

import (
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// SepRetryRequest is the explicit buyer instruction for an existing checkout
// attempt. The server derives consent evidence from identity and stored debt.
type SepRetryRequest struct {
	PreviousAttemptID model.PaymentAttemptID `json:"previous_attempt_id" swaggertype:"string" format:"uuid" binding:"required"`
	Mode              model.SepRetryMode     `json:"mode" binding:"required" enums:"never_dispatched,unresolved_after_window"`
	DisclosureVersion string                 `json:"disclosure_version" binding:"required"`
	Confirmed         bool                   `json:"confirmed" binding:"required"`
}

// Selection returns the typed Core instruction without trusting client evidence.
func (r *SepRetryRequest) Selection() (*commandreceipt.CheckoutSepRetrySelection, error) {
	if r == nil {
		return nil, nil
	}

	selection := commandreceipt.CheckoutSepRetrySelection{PreviousAttemptID: r.PreviousAttemptID, Mode: r.Mode, DisclosureVersion: r.DisclosureVersion, Confirmed: r.Confirmed}
	if err := selection.Validate(); err != nil {
		return nil, err
	}

	return &selection, nil
}
