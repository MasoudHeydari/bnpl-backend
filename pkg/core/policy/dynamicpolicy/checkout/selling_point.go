package checkout

import "github.com/parstis/bnpl-backend/pkg/core/model"

// MerchantProfileAllowsCheckout keeps the outlet rule unchanged. A pending
// merchant profile may sell only through the exact, already activated Point
// of a published link; point-specific legal/admission checks still apply.
func (input EligibilityInput) MerchantProfileAllowsCheckout() bool {
	if input.MerchantProfile.Status == model.ActiveMerchantStatus {
		return true
	}
	point := input.AcceptancePoint
	return input.MerchantProfile.Status == model.PendingReviewMerchantStatus &&
		input.MerchantOutlet == nil && point != nil && !point.ID.IsZero() &&
		point.MerchantProfileID == input.MerchantProfile.ID &&
		input.PublishedPointActivationRevision > 0 &&
		point.Status == model.ActiveAcceptancePointStatus &&
		point.LifecycleRevision == input.PublishedPointActivationRevision
}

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

		// Internal preparation retains its pending-readiness semantics.
		// Published purchases require the same active revision fenced by
		// the trusted repository; never grant authority to a shadow link.
		if input.PublishedPointActivationRevision > 0 {
			if point.Status != model.ActiveAcceptancePointStatus || point.LifecycleRevision != input.PublishedPointActivationRevision {
				return model.MerchantAcceptancePointNotReadyDecisionReason
			}
		} else if point.Status != model.PendingReadinessAcceptancePointStatus {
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

// SupportsSellingPointCurrency uses accepted Point terms rather than legacy
// merchant-wide provisioning for Point sales. Outlet behavior is unchanged.
func (input EligibilityInput) SupportsSellingPointCurrency() bool {
	if input.AcceptancePoint != nil {
		return input.AcceptedPointCurrency != "" && input.AcceptedPointCurrency == input.Currency
	}

	for _, supported := range input.MerchantProfile.Currencies {
		if supported == input.Currency {
			return true
		}
	}

	return false
}
