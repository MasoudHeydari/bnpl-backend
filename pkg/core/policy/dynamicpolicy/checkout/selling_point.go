package checkout

import "github.com/parstis/bnpl-backend/pkg/core/model"

// SellingPointDenialReason validates the exact trusted source without using
// outlet identity as a proxy for an Acceptance Point. It does not replace
// admission, current Merchant reference checks or legal evidence.
func (input EligibilityInput) SellingPointDenialReason() string {
	if point := input.AcceptancePoint; point != nil {
		if input.MerchantOutlet != nil {
			return model.MerchantSellingPointAmbiguousDecisionReason
		}

		if point.ID.IsZero() || point.MerchantProfileID.IsZero() || point.MerchantProfileID != input.MerchantProfile.ID {
			return model.MerchantAcceptancePointInvalidDecisionReason
		}

		if err := point.SalesChannel.ValidateBinding(input.MerchantProfile.ExternalMerchantID, point.SalesChannel.ID); err != nil {
			return model.MerchantAcceptancePointInvalidDecisionReason
		}

		// This path evaluates an internal preparation. It does not mark
		// the point active or give a customer permission to purchase.
		if point.Status != model.PendingReadinessAcceptancePointStatus {
			return model.MerchantAcceptancePointNotReadyDecisionReason
		}

		return ""
	}

	outlet := input.MerchantOutlet
	if outlet == nil {
		return model.MerchantOutletRequiredDecisionReason
	}

	if outlet.ExternalMerchantID != input.MerchantProfile.ExternalMerchantID {
		return model.MerchantOutletDoesNotBelongToMerchantDecisionReason
	}

	if outlet.Status != model.ActiveOutletStatus {
		return model.MerchantOutletNotActiveDecisionReason
	}

	if outlet.Jurisdiction != "" && outlet.Jurisdiction != input.CustomerProfile.Jurisdiction {
		return model.JurisdictionMismatchDecisionReason
	}

	return ""
}
