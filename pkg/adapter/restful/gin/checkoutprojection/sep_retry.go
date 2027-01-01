package checkoutprojection

import (
	"context"
	resti18n "github.com/parstis/bnpl-backend/pkg/adapter/restful/i18n"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// SepRetryRequest is the explicit buyer instruction for an existing checkout
// attempt. The server derives consent evidence from identity and stored debt.
type SepRetryRequest struct {
	PreviousAttemptID model.PaymentAttemptID `json:"previous_attempt_id" swaggertype:"string" format:"uuid" binding:"required"`
	Mode              model.SepRetryMode     `json:"mode" binding:"required" enums:"never_dispatched,unresolved_after_window"`
	DisclosureVersion string                 `json:"disclosure_version" binding:"required"`
	Confirmed         bool                   `json:"retry_confirmed" binding:"required"`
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

// SepRetryDisclosureSchema is the versioned instruction the buyer must see
// before requesting FC admission. It is not a financial grant.
type SepRetryDisclosureSchema struct {
	Mode    model.SepRetryMode `json:"mode" enums:"never_dispatched,unresolved_after_window"`
	Version string             `json:"disclosure_version"`
	Text    string             `json:"disclosure"`
	Message string             `json:"message,omitempty" i18n:"localized"`
}

type SepRetryCandidateSchema struct {
	PreviousAttemptID       model.PaymentAttemptID     `json:"previous_attempt_id" swaggertype:"string" format:"uuid"`
	AdmissionRequired       bool                       `json:"admission_required"`
	CustomerConsentRequired bool                       `json:"customer_consent_required"`
	Disclosures             []SepRetryDisclosureSchema `json:"disclosures"`
}

func ProjectSepRetryCandidate(ctx context.Context, id *model.PaymentAttemptID) *SepRetryCandidateSchema {
	if id == nil || id.IsZero() {
		return nil
	}
	out := &SepRetryCandidateSchema{PreviousAttemptID: *id, AdmissionRequired: true, CustomerConsentRequired: true}
	out.Disclosures = ProjectSepRetryDisclosures(ctx)
	return out
}

// ProjectSepRetryDisclosures keeps the canonical consent text unchanged and
// adds a localized explanation for the user's selected language.
func ProjectSepRetryDisclosures(ctx context.Context) []SepRetryDisclosureSchema {
	var out []SepRetryDisclosureSchema
	for _, mode := range []model.SepRetryMode{model.SepRetryNeverDispatched, model.SepRetryUnresolvedAfterWindow} {
		message, _ := resti18n.Localize(ctx, "checkout.sep_retry_disclosure", nil)
		out = append(out, SepRetryDisclosureSchema{Mode: mode, Version: mode.DisclosureVersion(), Text: commandreceipt.CheckoutSepRetryDisclosure(mode), Message: message})
	}
	return out
}
