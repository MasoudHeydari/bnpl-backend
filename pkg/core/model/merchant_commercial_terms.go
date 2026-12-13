package model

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
