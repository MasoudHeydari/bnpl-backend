package v1

// Platform ceilings apply to merchant declarations in every deployment.
// BNPL represents IRR amounts in whole rials; 5 billion rials equal 500 million tomans.
const (
	platformMaxAmountMinor  uint64 = 5_000_000_000
	platformMaxTenureMonths uint   = 12
)
