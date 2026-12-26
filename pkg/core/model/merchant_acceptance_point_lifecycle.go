package model

import (
	"errors"
	"math"
	"time"

	"github.com/google/uuid"
)

// Point participation states are owned by BNPL, never projected from Merchant.
// Only NewActivation can construct an active event from exact evidence.
const (
	ActiveAcceptancePointStatus     MerchantAcceptancePointStatus = "active"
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
		ActiveAcceptancePointStatus: {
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
	Activation        *PointActivationEvidence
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

// PointActivationEvidence freezes the exact accepted documents, current plan
// approval, point-scoped policy versions and provider observations. It is not
// a signed merchant authorization or a reservation of the payout destination.
type PointActivationEvidence struct {
	Master                   PointOfferAgreementFreeze      `json:"master"`
	Annex                    PointOfferAgreementFreeze      `json:"annex"`
	MasterConsentCommandID   uuid.UUID                      `json:"master_consent_command_id"`
	AnnexConsentCommandID    uuid.UUID                      `json:"annex_consent_command_id"`
	PlanVersionID            FinancingPlanVersionID         `json:"plan_version_id"`
	ApprovalRevision         int64                          `json:"approval_revision"`
	MerchantReferenceVersion int64                          `json:"merchant_reference_version"`
	MerchantObservedAt       time.Time                      `json:"merchant_observed_at"`
	Channel                  SalesChannelSnapshot           `json:"channel"`
	SettlementDestination    SettlementDestinationReference `json:"settlement_destination"`
	CommissionPolicy         AgreementPolicyRef             `json:"commission_policy"`
	SettlementPolicy         AgreementPolicyRef             `json:"settlement_policy"`
}

// NewActivation is the only constructor for an active lifecycle event. Its
// caller must first verify the referenced approved and accepted facts under
// the same local transaction fences and obtain provider evidence outside it.
func (p MerchantAcceptancePoint) NewActivation(
	evidence PointActivationEvidence,
	actor SubjectID,
	commandID uuid.UUID,
	at time.Time,
) (MerchantAcceptancePointTransition, error) {
	if p.ID.IsZero() || p.MerchantProfileID.IsZero() || actor.IsZero() ||
		commandID == uuid.Nil || at.IsZero() || p.LifecycleRevision < 0 ||
		p.LifecycleRevision == math.MaxInt64 || p.Status != PendingReadinessAcceptancePointStatus ||
		!evidence.Master.valid() || !evidence.Annex.valid() || evidence.Master.ID == evidence.Annex.ID ||
		evidence.MasterConsentCommandID == uuid.Nil || evidence.AnnexConsentCommandID == uuid.Nil ||
		evidence.MasterConsentCommandID == evidence.AnnexConsentCommandID ||
		evidence.PlanVersionID.IsZero() || evidence.ApprovalRevision <= 0 ||
		evidence.MerchantReferenceVersion <= 0 || evidence.MerchantObservedAt.IsZero() || evidence.MerchantObservedAt.After(at) ||
		p.ValidateCurrentSalesChannel(evidence.Channel) != nil ||
		evidence.Channel.ObservedAt.Before(p.SalesChannel.ObservedAt) || evidence.Channel.ObservedAt.After(at) ||
		!evidence.SettlementDestination.IsValid() || evidence.SettlementDestination.ObservedAt.After(at) ||
		evidence.CommissionPolicy.ID == "" || evidence.CommissionPolicy.Version == "" ||
		evidence.SettlementPolicy.ID == "" || evidence.SettlementPolicy.Version == "" {
		return MerchantAcceptancePointTransition{}, ErrInvalidAcceptancePointTransition
	}

	evidence.MerchantObservedAt = evidence.MerchantObservedAt.UTC()
	evidence.Channel.ObservedAt = evidence.Channel.ObservedAt.UTC()
	evidence.SettlementDestination.ObservedAt = evidence.SettlementDestination.ObservedAt.UTC()

	return MerchantAcceptancePointTransition{
		PointID: p.ID, MerchantProfileID: p.MerchantProfileID,
		Revision: p.LifecycleRevision + 1, From: p.Status, To: ActiveAcceptancePointStatus,
		Actor: actor, CommandID: commandID, OccurredAt: at.UTC(), Activation: &evidence,
	}, nil
}
