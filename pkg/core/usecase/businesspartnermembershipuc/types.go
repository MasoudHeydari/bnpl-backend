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

// DefaultListLimit is the page size used when ListInput.Limit is zero.
const DefaultListLimit uint = 100
