package model

import (
	"errors"
	"math"
	"time"

	"github.com/google/uuid"
)

// Point participation states are owned by BNPL, never projected from Merchant.
// Sales activation is deliberately absent until the legal and eligibility gates
// can be evaluated together.
const (
	SuspendedAcceptancePointStatus  MerchantAcceptancePointStatus = "suspended"
	TerminatedAcceptancePointStatus MerchantAcceptancePointStatus = "terminated"
)

// ErrInvalidAcceptancePointTransition rejects ill-formed or unavailable transitions.
var ErrInvalidAcceptancePointTransition = errors.New("invalid merchant acceptance point transition")

var acceptancePointTransitions = newStatusTransitionTable(
	"acceptance point participation",
	map[MerchantAcceptancePointStatus][]MerchantAcceptancePointStatus{
		PendingReadinessAcceptancePointStatus: {
			SuspendedAcceptancePointStatus,
			TerminatedAcceptancePointStatus,
		},
		SuspendedAcceptancePointStatus: {
			PendingReadinessAcceptancePointStatus,
			TerminatedAcceptancePointStatus,
		},
	},
	[]MerchantAcceptancePointStatus{TerminatedAcceptancePointStatus},
)

// MerchantAcceptancePointTransition is an append-only participation event.
// A writer must provide an authenticated actor and the authorized Point.
type MerchantAcceptancePointTransition struct {
	PointID           MerchantAcceptancePointID
	MerchantProfileID MerchantProfileID
	Revision          int64
	From              MerchantAcceptancePointStatus
	To                MerchantAcceptancePointStatus
	Actor             SubjectID
	CommandID         uuid.UUID
	OccurredAt        time.Time
}

// NewTransition creates a versioned local event without changing the original
// channel snapshot. Returning to pending readiness is not activation.
func (p MerchantAcceptancePoint) NewTransition(
	to MerchantAcceptancePointStatus,
	actor SubjectID,
	commandID uuid.UUID,
	at time.Time,
) (MerchantAcceptancePointTransition, error) {
	if p.ID.IsZero() || p.MerchantProfileID.IsZero() || actor.IsZero() ||
		commandID == uuid.Nil || at.IsZero() || p.LifecycleRevision < 0 ||
		p.LifecycleRevision == math.MaxInt64 || p.Status == to ||
		!acceptancePointTransitions.canTransitionTo(p.Status, to) {
		return MerchantAcceptancePointTransition{}, ErrInvalidAcceptancePointTransition
	}

	return MerchantAcceptancePointTransition{
		PointID:           p.ID,
		MerchantProfileID: p.MerchantProfileID,
		Revision:          p.LifecycleRevision + 1,
		From:              p.Status,
		To:                to,
		Actor:             actor,
		CommandID:         commandID,
		OccurredAt:        at.UTC(),
	}, nil
}
