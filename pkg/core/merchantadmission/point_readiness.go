package merchantadmission

import (
	"errors"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// PointReadinessBlocker is a machine-readable diagnostic, not authorization.
type PointReadinessBlocker string

const (
	PointReadinessMerchantUnavailable PointReadinessBlocker = "MERCHANT_PARTICIPATION_UNAVAILABLE"
	PointReadinessMerchantCommercial  PointReadinessBlocker = "MERCHANT_COMMERCIAL_STATUS_NOT_ACTIVE"
	PointReadinessPointRequired       PointReadinessBlocker = "ACCEPTANCE_POINT_REQUIRED"
	PointReadinessScopeMismatch       PointReadinessBlocker = "ACCEPTANCE_POINT_SCOPE_MISMATCH"
	PointReadinessLocalDenied         PointReadinessBlocker = "ACCEPTANCE_POINT_LOCAL_PARTICIPATION_DENIED"
	PointReadinessChannelUnknown      PointReadinessBlocker = "SALES_CHANNEL_REFERENCE_UNCONFIRMED"
	PointReadinessChannelUnavailable  PointReadinessBlocker = "SALES_CHANNEL_UNAVAILABLE"
	PointReadinessDestinationChanged  PointReadinessBlocker = "SALES_CHANNEL_DESTINATION_CHANGED"
	PointReadinessTermsUncovered      PointReadinessBlocker = "POINT_TERMS_NOT_COVERED"
	PointReadinessLegalUnconfirmed    PointReadinessBlocker = "POINT_LEGAL_ACCEPTANCE_UNCONFIRMED"
	PointReadinessWorkspaceUnverified PointReadinessBlocker = "POINT_WORKSPACE_AUTHORITY_UNCONFIRMED"
	PointReadinessSettlementUnknown   PointReadinessBlocker = "POINT_SETTLEMENT_READINESS_UNCONFIRMED"
	PointReadinessOriginationClosed   PointReadinessBlocker = "POINT_ORIGINATION_NOT_ENABLED"
)

// PointReadinessFacts contains observations loaded under trusted scopes.
// Channel identity continuity is useful but does not prove provider freshness.
type PointReadinessFacts struct {
	Merchant model.MerchantProfile
	Point    *model.MerchantAcceptancePoint
	Channel  *model.SalesChannelSnapshot
	Annex    *model.Agreement
	Terms    *model.PointCommercialCheck
	At       time.Time
}

// PointReadiness separates merchant-wide diagnostics from per-point blockers.
type PointReadiness struct {
	MerchantBlockers []PointReadinessBlocker
	PointBlockers    []PointReadinessBlocker
}

// AssessPointReadiness is an internal diagnostic, with no ready/active result.
// Until legal, workspace and Financial Core guarantees are wired, even apparently
// healthy facts cannot make a point eligible to accept a purchase here.
func AssessPointReadiness(facts PointReadinessFacts) PointReadiness {
	report := PointReadiness{
		MerchantBlockers: []PointReadinessBlocker{},
		PointBlockers: []PointReadinessBlocker{
			PointReadinessLegalUnconfirmed,
			PointReadinessWorkspaceUnverified,
			PointReadinessSettlementUnknown,
			PointReadinessOriginationClosed,
		},
	}

	switch {
	case facts.Merchant.ID.IsZero(), facts.Merchant.ExternalMerchantID.IsZero():
		report.MerchantBlockers = append(report.MerchantBlockers, PointReadinessMerchantUnavailable)
	case !facts.Merchant.Status.IsValid(), facts.Merchant.Status.IsTerminal(),
		facts.Merchant.Status == model.SuspendedMerchantStatus,
		facts.Merchant.Status == model.DeactivatedMerchantStatus:
		report.MerchantBlockers = append(report.MerchantBlockers, PointReadinessMerchantUnavailable)
	}

	if facts.Merchant.CommercialStatus != model.ActiveMerchantCommercialStatus {
		report.MerchantBlockers = append(report.MerchantBlockers, PointReadinessMerchantCommercial)
	}

	if facts.Point == nil {
		report.PointBlockers = append(report.PointBlockers, PointReadinessPointRequired)
		return report
	}

	p := *facts.Point
	if p.ID.IsZero() || p.MerchantProfileID.IsZero() || p.MerchantProfileID != facts.Merchant.ID ||
		p.SalesChannel.ExternalMerchantID.IsZero() || p.SalesChannel.ExternalMerchantID != facts.Merchant.ExternalMerchantID {
		report.PointBlockers = append(report.PointBlockers, PointReadinessScopeMismatch)
		return report
	}

	if p.ChannelSuspended || p.Status != model.PendingReadinessAcceptancePointStatus {
		report.PointBlockers = append(report.PointBlockers, PointReadinessLocalDenied)
	}

	if blocker := checkPointChannelContinuity(p, facts.Channel, facts.At); blocker != "" {
		report.PointBlockers = append(report.PointBlockers, blocker)
	}

	if facts.Annex == nil || facts.Terms == nil || facts.Terms.Point.ID != p.ID ||
		facts.Terms.Point.MerchantProfileID != p.MerchantProfileID {
		report.PointBlockers = append(report.PointBlockers, PointReadinessTermsUncovered)
		return report
	}

	check := *facts.Terms
	check.Point = p
	check.At = facts.At
	if _, err := facts.Annex.RequirePointCommercialTerms(check); err != nil {
		report.PointBlockers = append(report.PointBlockers, PointReadinessTermsUncovered)
	}

	return report
}

func checkPointChannelContinuity(
	p model.MerchantAcceptancePoint,
	observation *model.SalesChannelSnapshot,
	at time.Time,
) PointReadinessBlocker {
	if observation == nil || at.IsZero() || observation.ObservedAt.Before(p.SalesChannel.ObservedAt) ||
		observation.ObservedAt.After(at) {
		return PointReadinessChannelUnknown
	}

	err := p.ValidateCurrentSalesChannel(*observation)
	switch {
	case err == nil:
		return ""
	case errors.Is(err, model.ErrSalesChannelDestinationChanged):
		return PointReadinessDestinationChanged
	default:
		return PointReadinessChannelUnavailable
	}
}
