package model

import (
	"math"
	"slices"
)

// MerchantCommercialTerms is a merchant's BNPL-owned initial commercial configuration.
// It is independent of Merchant Reference and does not change participation status.
type MerchantCommercialTerms struct {
	FundingModels    []FundingModel    `json:"funding_models"`
	SettlementModels []SettlementModel `json:"settlement_models"`
	Currencies       []Currency        `json:"currencies"`
	RiskTier         RiskTier          `json:"risk_tier"`
	MaxAmountMinor   uint64            `json:"max_amount_minor"`
	Currency         Currency          `json:"currency"`
	MaxTenureMonths  uint              `json:"max_tenure_months"`
}

// HasExecutableCommercialTerms reports whether the persisted profile has the
// complete BNPL commercial configuration. Pending or rejected proposals never
// write these fields. Official development seeds supply them directly; this
// check does not grant, change, or bypass approval for any runtime write.
func (p MerchantProfile) HasExecutableCommercialTerms() bool {
	return p.Jurisdiction == IRJurisdiction && p.Currency == IRRCurrency &&
		slices.Equal(p.Currencies, []Currency{p.Currency}) &&
		p.MaxAmountMinor > 0 && p.MaxAmountMinor <= math.MaxInt64 &&
		p.MaxTenureMonths > 0 && p.MaxTenureMonths <= MaxMerchantCommercialTenureMonths &&
		slices.Equal(p.FundingModels, []FundingModel{PlatformFundedFundingModel}) &&
		slices.Equal(p.SettlementModels, []SettlementModel{DirectSettlementModel}) &&
		(p.RiskTier == LowRiskTier || p.RiskTier == MediumRiskTier || p.RiskTier == HighRiskTier)
}

// MaxMerchantCommercialTenureMonths bounds the merchant limit in months,
// independently of the maximum number of installments a plan may contain.
const MaxMerchantCommercialTenureMonths = 12
