package model

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// MerchantParticipationRequestID is the internal BNPL primary key for a
// merchant participation request (merchant_participation_requests.id).
type MerchantParticipationRequestID uuid.UUID

// ParseMerchantParticipationRequestID parses a MerchantParticipationRequestID from its canonical string form.
func ParseMerchantParticipationRequestID(value string) (MerchantParticipationRequestID, error) {
	const op = "model.ParseMerchantParticipationRequestID"

	id, err := uuid.Parse(value)
	if err != nil {
		return MerchantParticipationRequestID{}, fmt.Errorf("%s: %w", op, err)
	}

	return MerchantParticipationRequestID(id), nil
}

// UUID exposes the underlying UUID for persistence and polymorphic boundaries.
func (id MerchantParticipationRequestID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical merchant participation request identifier.
func (id MerchantParticipationRequestID) String() string { return uuid.UUID(id).String() }

// IsZero reports whether this merchant participation request identifier is unset.
func (id MerchantParticipationRequestID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

// MarshalText encodes the identifier as canonical UUID text.
func (id MerchantParticipationRequestID) MarshalText() ([]byte, error) {
	return uuid.UUID(id).MarshalText()
}

// UnmarshalText decodes a canonical UUID into this identifier.
func (id *MerchantParticipationRequestID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = MerchantParticipationRequestID(u)

	return nil
}

// Scan reads this identifier from a database value.
func (id *MerchantParticipationRequestID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = MerchantParticipationRequestID(u)

	return nil
}

// Value provides a database driver representation of this identifier.
func (id MerchantParticipationRequestID) Value() (driver.Value, error) {
	return uuid.UUID(id).Value()
}

var (
	// ErrInvalidMerchantParticipationRequestStatus is returned when a request
	// status is unknown.
	ErrInvalidMerchantParticipationRequestStatus = errors.New("invalid merchant participation request status")

	// ErrInvalidMerchantParticipationActorKind is returned when a request actor
	// kind is unknown.
	ErrInvalidMerchantParticipationActorKind = errors.New("invalid merchant participation actor kind")

	// ErrInvalidMerchantParticipationRequest is returned when a request or its
	// payload violates domain rules.
	ErrInvalidMerchantParticipationRequest = errors.New("invalid merchant participation request")
)

const (
	// MaxMerchantParticipationNotesRunes bounds applicant and review notes.
	MaxMerchantParticipationNotesRunes = 2000

	// MaxMerchantParticipationRequestedPlans bounds requested financing plans.
	MaxMerchantParticipationRequestedPlans = 50

	// MaxMerchantParticipationRequestedOutlets bounds requested outlets.
	MaxMerchantParticipationRequestedOutlets = 500
)

// MerchantParticipationRequestStatus identifies the BNPL-owned lifecycle state
// of a merchant participation request.
//
// Approving a request does not activate credit sales. Activation additionally
// requires a valid cooperation agreement, financing and channel eligibility,
// and the local BNPL status gates.
type MerchantParticipationRequestStatus string

const (
	// SubmittedMerchantParticipationRequestStatus indicates the request was
	// submitted and awaits review.
	SubmittedMerchantParticipationRequestStatus MerchantParticipationRequestStatus = "submitted"

	// UnderReviewMerchantParticipationRequestStatus indicates a reviewer picked
	// the request up.
	UnderReviewMerchantParticipationRequestStatus MerchantParticipationRequestStatus = "under_review"

	// ApprovedMerchantParticipationRequestStatus is a terminal state: the
	// request was approved.
	ApprovedMerchantParticipationRequestStatus MerchantParticipationRequestStatus = "approved"

	// RejectedMerchantParticipationRequestStatus is a terminal state: the
	// request was rejected.
	RejectedMerchantParticipationRequestStatus MerchantParticipationRequestStatus = "rejected"

	// WithdrawnMerchantParticipationRequestStatus is a terminal state: the
	// applicant withdrew the request.
	WithdrawnMerchantParticipationRequestStatus MerchantParticipationRequestStatus = "withdrawn"
)

var merchantParticipationRequestStatusTransitions = newStatusTransitionTable(
	"merchant participation request status",
	map[MerchantParticipationRequestStatus][]MerchantParticipationRequestStatus{
		SubmittedMerchantParticipationRequestStatus: {
			UnderReviewMerchantParticipationRequestStatus,
			ApprovedMerchantParticipationRequestStatus,
			RejectedMerchantParticipationRequestStatus,
			WithdrawnMerchantParticipationRequestStatus,
		},
		UnderReviewMerchantParticipationRequestStatus: {
			ApprovedMerchantParticipationRequestStatus,
			RejectedMerchantParticipationRequestStatus,
			WithdrawnMerchantParticipationRequestStatus,
		},
	},
	[]MerchantParticipationRequestStatus{
		ApprovedMerchantParticipationRequestStatus,
		RejectedMerchantParticipationRequestStatus,
		WithdrawnMerchantParticipationRequestStatus,
	},
)

// IsValid reports whether the status is known by the domain.
func (s MerchantParticipationRequestStatus) IsValid() bool {
	return merchantParticipationRequestStatusTransitions.isValid(s)
}

// CanTransitionTo reports whether the status may change to next.
func (s MerchantParticipationRequestStatus) CanTransitionTo(next MerchantParticipationRequestStatus) bool {
	return merchantParticipationRequestStatusTransitions.canTransitionTo(s, next)
}

// ValidateTransitionTo returns an error when the status may not change to next.
func (s MerchantParticipationRequestStatus) ValidateTransitionTo(next MerchantParticipationRequestStatus) error {
	return merchantParticipationRequestStatusTransitions.validateTransitionTo(s, next)
}

// IsTerminal reports whether the status is terminal.
func (s MerchantParticipationRequestStatus) IsTerminal() bool {
	return merchantParticipationRequestStatusTransitions.isTerminal(s)
}

// IsOpen reports whether the request still awaits a final outcome.
func (s MerchantParticipationRequestStatus) IsOpen() bool {
	return s.IsValid() && !s.IsTerminal()
}

// String returns the wire/database status value.
func (s MerchantParticipationRequestStatus) String() string { return string(s) }

// MerchantParticipationActorKind identifies who submitted a participation
// request.
type MerchantParticipationActorKind string

const (
	// MerchantParticipationActorMerchant indicates the merchant panel subject
	// submitted the request.
	MerchantParticipationActorMerchant MerchantParticipationActorKind = "merchant"

	// MerchantParticipationActorAdmin indicates an administrator submitted the
	// request on behalf of the merchant.
	MerchantParticipationActorAdmin MerchantParticipationActorKind = "admin"
)

// IsValid reports whether the actor kind is known by the domain.
func (k MerchantParticipationActorKind) IsValid() bool {
	return k == MerchantParticipationActorMerchant || k == MerchantParticipationActorAdmin
}

// String returns the wire/database actor kind value.
func (k MerchantParticipationActorKind) String() string { return string(k) }

// MerchantParticipationRequestPayload is the merchant-requested commercial
// scope of a participation request: which financing plans, purchase channels,
// and outlets the merchant wants to sell through, plus free-form notes.
//
// It replaces the retired MerchantSelfDeclaration (financing limits are no
// longer declared by the merchant).
type MerchantParticipationRequestPayload struct {
	// RequestedFinancingPlanCodes lists the Financing Plan codes the merchant
	// wants to offer.
	RequestedFinancingPlanCodes []string `db:"requested_financing_plan_codes" json:"requested_financing_plan_codes"`

	// RequestedPurchaseChannels lists the sales channels the merchant wants to
	// use.
	RequestedPurchaseChannels []PurchaseChannel `db:"requested_purchase_channels" json:"requested_purchase_channels"`

	// RequestedExternalOutletIDs lists the Merchant Service outlets the
	// merchant wants to enable. Empty means no outlet was singled out.
	RequestedExternalOutletIDs []ExternalOutletID `db:"requested_external_outlet_ids" json:"requested_external_outlet_ids"`

	// ApplicantNotes is optional free-form text from the applicant.
	ApplicantNotes string `db:"applicant_notes" json:"applicant_notes"`
}

// Validate checks the requested plans, channels, outlets, and notes.
func (p MerchantParticipationRequestPayload) Validate() error {
	const op = "model.MerchantParticipationRequestPayload.Validate"

	if len(p.RequestedFinancingPlanCodes) == 0 {
		return fmt.Errorf("%s: %w: at least one financing plan is required", op, ErrInvalidMerchantParticipationRequest)
	}

	if len(p.RequestedFinancingPlanCodes) > MaxMerchantParticipationRequestedPlans {
		return fmt.Errorf("%s: %w: too many financing plans", op, ErrInvalidMerchantParticipationRequest)
	}

	seenPlans := make(map[string]struct{}, len(p.RequestedFinancingPlanCodes))

	for _, code := range p.RequestedFinancingPlanCodes {
		err := ValidateFinancingPlanCode(code)
		if err != nil {
			return fmt.Errorf("%s: %w: %w", op, ErrInvalidMerchantParticipationRequest, err)
		}

		if _, dup := seenPlans[code]; dup {
			return fmt.Errorf("%s: %w: duplicate financing plan %q", op, ErrInvalidMerchantParticipationRequest, code)
		}

		seenPlans[code] = struct{}{}
	}

	if len(p.RequestedPurchaseChannels) == 0 {
		return fmt.Errorf("%s: %w: at least one purchase channel is required", op, ErrInvalidMerchantParticipationRequest)
	}

	seenChannels := make(map[PurchaseChannel]struct{}, len(p.RequestedPurchaseChannels))

	for _, channel := range p.RequestedPurchaseChannels {
		if !channel.IsValid() {
			return fmt.Errorf("%s: %w: unknown purchase channel %q", op, ErrInvalidMerchantParticipationRequest, channel)
		}

		if _, dup := seenChannels[channel]; dup {
			return fmt.Errorf("%s: %w: duplicate purchase channel %q", op, ErrInvalidMerchantParticipationRequest, channel)
		}

		seenChannels[channel] = struct{}{}
	}

	if len(p.RequestedExternalOutletIDs) > MaxMerchantParticipationRequestedOutlets {
		return fmt.Errorf("%s: %w: too many outlets", op, ErrInvalidMerchantParticipationRequest)
	}

	seenOutlets := make(map[ExternalOutletID]struct{}, len(p.RequestedExternalOutletIDs))

	for _, outletID := range p.RequestedExternalOutletIDs {
		if outletID.IsZero() {
			return fmt.Errorf("%s: %w: outlet id is required", op, ErrInvalidMerchantParticipationRequest)
		}

		if _, dup := seenOutlets[outletID]; dup {
			return fmt.Errorf("%s: %w: duplicate outlet %s", op, ErrInvalidMerchantParticipationRequest, outletID)
		}

		seenOutlets[outletID] = struct{}{}
	}

	if utf8.RuneCountInString(p.ApplicantNotes) > MaxMerchantParticipationNotesRunes {
		return fmt.Errorf("%s: %w: applicant notes are too long", op, ErrInvalidMerchantParticipationRequest)
	}

	return nil
}

// MerchantParticipationRequest is the BNPL-owned record of a merchant asking
// to participate in BNPL.
//
// The reference snapshot freezes Merchant Service facts at submit time; it is
// not an editable source of truth. Approval is a lifecycle outcome only and
// never activates credit sales by itself.
type MerchantParticipationRequest struct {
	// ID is the internal BNPL primary key.
	ID MerchantParticipationRequestID `db:"id" json:"id"`

	// ExternalMerchantID is the Merchant Service merchant identity.
	ExternalMerchantID ExternalMerchantID `db:"external_merchant_id" json:"external_merchant_id"`

	// MerchantProfileID is the BNPL merchant profile; nil until one exists.
	MerchantProfileID *MerchantProfileID `db:"merchant_profile_id" json:"merchant_profile_id,omitempty"`

	// Status is the lifecycle state.
	Status MerchantParticipationRequestStatus `db:"status" json:"status"`

	// SubmittedBy is the Identity Service subject (merchant panel subject or
	// admin) that submitted the request.
	SubmittedBy SubjectID `db:"submitted_by" json:"submitted_by"`

	// ActorKind tells whether the merchant or an admin submitted the request.
	ActorKind MerchantParticipationActorKind `db:"actor_kind" json:"actor_kind"`

	// CommandID is the idempotent command identity of the submission.
	CommandID uuid.UUID `db:"command_id" json:"command_id"`

	// IdempotencyKey is the caller-supplied idempotency key.
	IdempotencyKey string `db:"idempotency_key" json:"idempotency_key"`

	// IdempotencyFingerprint is the canonical payload fingerprint used to
	// detect key reuse with a different payload.
	IdempotencyFingerprint string `db:"idempotency_fingerprint" json:"idempotency_fingerprint"`

	// MerchantReferenceSnapshot freezes Merchant Service facts at submit time.
	MerchantReferenceSnapshot json.RawMessage `db:"merchant_reference_snapshot" json:"merchant_reference_snapshot"`

	// Payload is the merchant-requested commercial scope.
	Payload MerchantParticipationRequestPayload `db:"-" json:"payload"`

	// ReviewNotes are the reviewer notes recorded on review.
	ReviewNotes string `db:"review_notes" json:"review_notes"`

	// LastDecisionID is the governed decision that last changed this request.
	LastDecisionID *DecisionID `db:"last_decision_id" json:"last_decision_id,omitempty"`

	// ReviewedAt is when a reviewer last acted on the request.
	ReviewedAt *time.Time `db:"reviewed_at" json:"reviewed_at,omitempty"`

	// ReviewedBy is the reviewer who last acted on the request.
	ReviewedBy *SubjectID `db:"reviewed_by" json:"reviewed_by,omitempty"`

	// CreatedAt is when the request was created.
	CreatedAt time.Time `db:"created_at" json:"created_at"`

	// UpdatedAt is when the request last changed.
	UpdatedAt time.Time `db:"updated_at" json:"updated_at"`
}

// Validate checks the structural invariants of a request.
func (r MerchantParticipationRequest) Validate() error {
	const op = "model.MerchantParticipationRequest.Validate"

	if r.ExternalMerchantID.IsZero() {
		return fmt.Errorf("%s: %w: external merchant id is required", op, ErrInvalidMerchantParticipationRequest)
	}

	if !r.Status.IsValid() {
		return fmt.Errorf("%s: %w: %q", op, ErrInvalidMerchantParticipationRequestStatus, r.Status)
	}

	if r.SubmittedBy.IsZero() {
		return fmt.Errorf("%s: %w: submitted by is required", op, ErrInvalidMerchantParticipationRequest)
	}

	if !r.ActorKind.IsValid() {
		return fmt.Errorf("%s: %w: %q", op, ErrInvalidMerchantParticipationActorKind, r.ActorKind)
	}

	if r.CommandID == uuid.Nil {
		return fmt.Errorf("%s: %w: command id is required", op, ErrInvalidMerchantParticipationRequest)
	}

	if strings.TrimSpace(r.IdempotencyKey) == "" {
		return fmt.Errorf("%s: %w: idempotency key is required", op, ErrInvalidMerchantParticipationRequest)
	}

	if strings.TrimSpace(r.IdempotencyFingerprint) == "" {
		return fmt.Errorf("%s: %w: idempotency fingerprint is required", op, ErrInvalidMerchantParticipationRequest)
	}

	if len(r.MerchantReferenceSnapshot) > 0 && !json.Valid(r.MerchantReferenceSnapshot) {
		return fmt.Errorf("%s: %w: reference snapshot is not valid JSON", op, ErrInvalidMerchantParticipationRequest)
	}

	if utf8.RuneCountInString(r.ReviewNotes) > MaxMerchantParticipationNotesRunes {
		return fmt.Errorf("%s: %w: review notes are too long", op, ErrInvalidMerchantParticipationRequest)
	}

	err := r.Payload.Validate()
	if err != nil {
		return fmt.Errorf("%s: validate payload: %w", op, err)
	}

	return nil
}

// IsOpen reports whether the request still awaits a final outcome.
func (r MerchantParticipationRequest) IsOpen() bool { return r.Status.IsOpen() }

// StartReview returns the request moved to under_review by reviewer at now.
func (r MerchantParticipationRequest) StartReview(
	reviewer SubjectID,
	now time.Time,
) (MerchantParticipationRequest, error) {
	const op = "model.MerchantParticipationRequest.StartReview"

	next, err := r.review(UnderReviewMerchantParticipationRequestStatus, reviewer, r.ReviewNotes, now)
	if err != nil {
		return MerchantParticipationRequest{}, fmt.Errorf("%s: %w", op, err)
	}

	return next, nil
}

// Approve returns the request approved by reviewer at now. Approval does not
// activate credit sales.
func (r MerchantParticipationRequest) Approve(
	reviewer SubjectID,
	notes string,
	now time.Time,
) (MerchantParticipationRequest, error) {
	const op = "model.MerchantParticipationRequest.Approve"

	next, err := r.review(ApprovedMerchantParticipationRequestStatus, reviewer, notes, now)
	if err != nil {
		return MerchantParticipationRequest{}, fmt.Errorf("%s: %w", op, err)
	}

	return next, nil
}

// Reject returns the request rejected by reviewer at now. Rejection requires
// review notes so the applicant can learn the reason.
func (r MerchantParticipationRequest) Reject(
	reviewer SubjectID,
	notes string,
	now time.Time,
) (MerchantParticipationRequest, error) {
	const op = "model.MerchantParticipationRequest.Reject"

	if strings.TrimSpace(notes) == "" {
		return MerchantParticipationRequest{}, fmt.Errorf("%s: %w: review notes are required", op, ErrInvalidMerchantParticipationRequest)
	}

	next, err := r.review(RejectedMerchantParticipationRequestStatus, reviewer, notes, now)
	if err != nil {
		return MerchantParticipationRequest{}, fmt.Errorf("%s: %w", op, err)
	}

	return next, nil
}

// Withdraw returns the request withdrawn by the applicant at now.
func (r MerchantParticipationRequest) Withdraw(now time.Time) (MerchantParticipationRequest, error) {
	const op = "model.MerchantParticipationRequest.Withdraw"

	if now.IsZero() {
		return MerchantParticipationRequest{}, fmt.Errorf("%s: %w: time is required", op, ErrInvalidMerchantParticipationRequest)
	}

	if r.Status == WithdrawnMerchantParticipationRequestStatus {
		return MerchantParticipationRequest{}, fmt.Errorf("%s: %w: request is already withdrawn", op, ErrInvalidStatusTransition)
	}

	err := r.Status.ValidateTransitionTo(WithdrawnMerchantParticipationRequestStatus)
	if err != nil {
		return MerchantParticipationRequest{}, fmt.Errorf("%s: %w", op, err)
	}

	r.Status = WithdrawnMerchantParticipationRequestStatus
	r.UpdatedAt = now

	return r, nil
}

func (r MerchantParticipationRequest) review(
	next MerchantParticipationRequestStatus,
	reviewer SubjectID,
	notes string,
	now time.Time,
) (MerchantParticipationRequest, error) {
	const op = "model.MerchantParticipationRequest.review"

	if reviewer.IsZero() {
		return MerchantParticipationRequest{}, fmt.Errorf("%s: %w: reviewer is required", op, ErrInvalidMerchantParticipationRequest)
	}

	if now.IsZero() {
		return MerchantParticipationRequest{}, fmt.Errorf("%s: %w: time is required", op, ErrInvalidMerchantParticipationRequest)
	}

	if utf8.RuneCountInString(notes) > MaxMerchantParticipationNotesRunes {
		return MerchantParticipationRequest{}, fmt.Errorf("%s: %w: review notes are too long", op, ErrInvalidMerchantParticipationRequest)
	}

	if r.Status == next {
		return MerchantParticipationRequest{}, fmt.Errorf("%s: %w: request is already %q", op, ErrInvalidStatusTransition, next)
	}

	err := r.Status.ValidateTransitionTo(next)
	if err != nil {
		return MerchantParticipationRequest{}, fmt.Errorf("%s: %w", op, err)
	}

	r.Status = next
	r.ReviewNotes = notes
	r.ReviewedBy = &reviewer
	r.ReviewedAt = &now
	r.UpdatedAt = now

	return r, nil
}
