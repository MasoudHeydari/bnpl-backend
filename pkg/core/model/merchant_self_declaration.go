package model

// MerchantSelfDeclaration contains merchant-declared financing limits evaluated
// by the legacy merchant_provisioning managed-policy family. Merchant
// participation requests no longer carry declarations; this type survives only
// until that policy family is retired.
type MerchantSelfDeclaration struct {
	MaxAmountMinor  uint64
	Currency        Currency
	MaxTenureMonths uint
}

// MerchantParticipationIssue is a non-sensitive, stable declaration validation
// result reported by the merchant_provisioning policy family.
type MerchantParticipationIssue struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}
