package businesspartnermembershipuc

import (
	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// Output is the result of a membership command.
type Output struct {
	// Membership is the membership after the command.
	Membership model.BusinessPartnerMembership

	// Decision is the Decision recorded by the command, when the command
	// records one. It is nil for commands that record no Decision.
	Decision *model.Decision

	// Replayed reports that the command id was already applied and the stored
	// outcome is returned unchanged.
	Replayed bool
}

// ApproveEligibilityInput records eligibility approval for a credit owner.
type ApproveEligibilityInput struct {
	// BusinessPartnerID is the sponsoring business partner.
	BusinessPartnerID model.BusinessPartnerID

	// CreditOwnerID is the legal person receiving eligibility.
	CreditOwnerID model.CreditOwnerID

	// CommandID makes the command idempotent.
	CommandID uuid.UUID

	// ActorID is the authenticated admin that issued the command.
	ActorID uuid.UUID
}

// SubmitInput requests a pending membership for a credit owner.
type SubmitInput struct {
	// BusinessPartnerID is the sponsoring business partner.
	BusinessPartnerID model.BusinessPartnerID

	// CreditOwnerID is the legal person joining the partner.
	CreditOwnerID model.CreditOwnerID

	// EligibilityDecisionID is an approved eligibility Decision targeting the
	// credit owner. A membership may only be submitted after approval.
	EligibilityDecisionID model.DecisionID
}

// MembershipInput identifies the membership a management command targets.
type MembershipInput struct {
	// BusinessPartnerID is the partner that owns the membership.
	BusinessPartnerID model.BusinessPartnerID

	// MembershipID is the membership the command applies to.
	MembershipID model.BusinessPartnerMembershipID

	// CommandID makes the command idempotent. Required by management commands
	// that record Decisions.
	CommandID uuid.UUID

	// ActorID is the authenticated admin that issued the command.
	ActorID uuid.UUID
}

// CancelTerminationInput restores a membership whose termination was requested.
type CancelTerminationInput struct {
	// MembershipInput identifies the membership and command.
	MembershipInput

	// RestoreStatus is the status the membership returns to. It must be active
	// or suspended: the status it held before termination was requested.
	RestoreStatus model.BusinessPartnerMembershipStatus
}

// TransferInput moves a credit owner from personal to organizational scope.
type TransferInput struct {
	// BusinessPartnerID is the sponsoring business partner.
	BusinessPartnerID model.BusinessPartnerID

	// CreditOwnerID is the legal person transferring scope.
	CreditOwnerID model.CreditOwnerID

	// EligibilityDecisionID is an approved eligibility Decision targeting the
	// credit owner.
	EligibilityDecisionID model.DecisionID

	// CommandID makes the transfer idempotent.
	CommandID uuid.UUID

	// ActorID is the authenticated admin that issued the command.
	ActorID uuid.UUID
}

// ListInput selects the memberships of one business partner.
type ListInput struct {
	// BusinessPartnerID is the partner whose memberships are listed.
	BusinessPartnerID model.BusinessPartnerID

	// Limit bounds the page; zero selects DefaultListLimit.
	Limit uint
}

// DefaultListLimit is the page size used when ListInput.Limit is zero.
const DefaultListLimit uint = 100
