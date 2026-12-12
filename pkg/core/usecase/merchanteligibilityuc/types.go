package merchanteligibilityuc

import (
	"github.com/google/uuid"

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

// RequestFinancingInput is a merchant request for a financing plan.
//
// The merchant target comes from the trusted workspace in context.
type RequestFinancingInput struct {
	// Auth is the trusted gateway authentication context of the merchant.
	Auth permission.AuthContext

	// PlanCode is the financing plan code being requested.
	PlanCode string

	// VersionID is the exact published version displayed to the merchant.
	VersionID model.FinancingPlanVersionID
	// CommandID is retained across retries of this specific request.
	CommandID uuid.UUID
}

// RequestChannelInput is a merchant request for a purchase channel.
//
// The merchant target comes from the trusted workspace in context.
type RequestChannelInput struct {
	// Auth is the trusted gateway authentication context of the merchant.
	Auth permission.AuthContext

	// CommandID is retained across retries of this command.
	CommandID uuid.UUID

	// Channel is the purchase channel being requested.
	Channel model.PurchaseChannel
}

// FinancingOutput is the merchant's financing eligibility after a request.
type FinancingOutput struct {
	// Eligibility is the stored eligibility.
	Eligibility model.MerchantFinancingEligibility

	// Replayed reports that an equivalent open request already existed.
	Replayed bool
}

// ChannelOutput is the merchant's channel eligibility after a request.
type ChannelOutput struct {
	// Eligibility is the stored eligibility.
	Eligibility model.MerchantPurchaseChannelEligibility

	// Replayed reports that an equivalent open request already existed.
	Replayed bool
}

// DecideFinancingInput is an administrator decision on a merchant financing
// eligibility.
type DecideFinancingInput struct {
	// Auth is the trusted gateway authentication context of the administrator.
	Auth permission.AuthContext

	// MerchantProfileID identifies the merchant profile.
	MerchantProfileID model.MerchantProfileID

	// FinancingPlanID identifies the financing plan.
	FinancingPlanID model.FinancingPlanID

	// VersionID identifies the exact reviewed commercial version.
	VersionID model.FinancingPlanVersionID

	// Action is the decision.
	Action Action

	// CommandID makes the decision idempotent.
	CommandID uuid.UUID

	// ReasonCodes are optional stable reason codes added to the Decision.
	ReasonCodes []string
}

// DecideChannelInput is an administrator decision on a merchant channel
// eligibility.
type DecideChannelInput struct {
	// Auth is the trusted gateway authentication context of the administrator.
	Auth permission.AuthContext

	// MerchantProfileID identifies the merchant profile.
	MerchantProfileID model.MerchantProfileID

	// Channel is the purchase channel.
	Channel model.PurchaseChannel

	// Action is the decision.
	Action Action

	// CommandID makes the decision idempotent.
	CommandID uuid.UUID

	// ReasonCodes are optional stable reason codes added to the Decision.
	ReasonCodes []string
}

// DecideFinancingOutput is the result of a financing decision.
type DecideFinancingOutput struct {
	// Eligibility is the eligibility after the decision.
	Eligibility model.MerchantFinancingEligibility

	// Decision is the recorded Decision.
	Decision model.Decision

	// Replayed reports that the command was already applied.
	Replayed bool
}

// DecideChannelOutput is the result of a channel decision.
type DecideChannelOutput struct {
	// Eligibility is the eligibility after the decision.
	Eligibility model.MerchantPurchaseChannelEligibility

	// Decision is the recorded Decision.
	Decision model.Decision

	// Replayed reports that the command was already applied.
	Replayed bool
}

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

// ListCatalogInput lists the financing catalog for the authenticated merchant.
type ListCatalogInput struct {
	// Auth is the trusted gateway authentication context of the merchant.
	Auth permission.AuthContext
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
