package merchanteligibilityuc

import (
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

// Action is an administrator eligibility decision.
type Action string

const (
	// ApproveAction approves a requested or suspended eligibility.
	ApproveAction Action = "approve"

	// RejectAction rejects a requested eligibility.
	RejectAction Action = "reject"

	// SuspendAction suspends an approved eligibility.
	SuspendAction Action = "suspend"

	// RevokeAction revokes an approved or suspended eligibility.
	RevokeAction Action = "revoke"
)

// CatalogEntry is one financing plan as exposed to a merchant.
type CatalogEntry struct {
	// Plan is the financing plan.
	Plan model.FinancingPlan

	// InstallmentCount is the installment count of the current plan version.
	InstallmentCount int

	// Rule.Requestable refers to additional eligibility for an existing profile.
	Rule model.FinancingPlanCatalogRule

	// SelectableForInitialParticipation denotes a catalog option, not
	// authorization to submit an application or to originate a sale.
	SelectableForInitialParticipation bool

	// VersionID is the exact published version a new eligibility would cover.
	VersionID model.FinancingPlanVersionID
	// Approved is independent from whether the merchant is currently enabled.
	Approved bool
	// Enabled denotes local financing readiness: exact approval, active
	// profile, effective accepted agreement and an approved channel.
	// It does not assert an eligible selling outlet, external settlement
	// readiness, a customer's offer, or sales authorization.
	Enabled bool

	// Eligibility is the merchant's eligibility for the plan, when one exists.
	Eligibility *model.MerchantFinancingEligibility
}

// ListChannelsInput lists the authenticated merchant's channel eligibilities.
type ListChannelsInput struct {
	// Auth is the trusted gateway authentication context of the merchant.
	Auth permission.AuthContext
}

// ChannelCatalogEntry is an available purchase channel and optional merchant
// eligibility. Discovery is independent of outlet or Terminal provisioning.
type ChannelCatalogEntry struct {
	Channel                           model.PurchaseChannel
	SelectableForInitialParticipation bool
	Requestable                       bool
	Eligibility                       *model.MerchantPurchaseChannelEligibility
}
