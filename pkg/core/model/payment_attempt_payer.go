package model

import (
	"errors"
	"fmt"
	"time"
)

// ErrInvalidPaymentAttemptPayer is returned when a payer record violates its
// invariants.
var ErrInvalidPaymentAttemptPayer = errors.New("invalid payment attempt payer")

// PaymentAttemptPayer records who funds a PaymentAttempt when that is not the
// debtor customer paying for themselves, and which operator (Actor) started it.
//
// Debtor remains the contract customer. Self-paid attempts carry no record.
// The record is written in the same transaction as the PaymentAttempt and is
// immutable. It is local attribution evidence only: it is never proof of
// payment and never changes the immutable amount, items, or debtor.
type PaymentAttemptPayer struct {
	// PaymentAttemptID is the payment attempt this record attributes.
	PaymentAttemptID PaymentAttemptID `db:"payment_attempt_id" json:"payment_attempt_id"`

	// PayerType is the kind of funding party (business_partner today).
	PayerType PayerType `db:"payer_type" json:"payer_type"`

	// BusinessPartnerID is the funding organization.
	BusinessPartnerID BusinessPartnerID `db:"business_partner_id" json:"business_partner_id"`

	// MembershipID is the historical membership that linked the contract to
	// the partner when the payment was started.
	MembershipID BusinessPartnerMembershipID `db:"membership_id" json:"membership_id"`

	// ActorSubjectID is the authenticated operator who initiated the payment.
	// An operator is never a payer.
	ActorSubjectID SubjectID `db:"actor_subject_id" json:"actor_subject_id"`

	// CreatedAt is when the record was written.
	CreatedAt time.Time `db:"created_at" json:"created_at"`
}

// Validate checks the structural invariants of the record.
func (p PaymentAttemptPayer) Validate() error {
	const op = "model.PaymentAttemptPayer.Validate"

	if p.PaymentAttemptID.IsZero() {
		return fmt.Errorf("%s: %w: payment attempt id is required", op, ErrInvalidPaymentAttemptPayer)
	}

	if p.PayerType != BusinessPartnerPayerType {
		return fmt.Errorf("%s: %w: payer type %q is not recorded", op, ErrInvalidPaymentAttemptPayer, p.PayerType)
	}

	if p.BusinessPartnerID.IsZero() || p.MembershipID.IsZero() {
		return fmt.Errorf("%s: %w: partner and membership are required", op, ErrInvalidPaymentAttemptPayer)
	}

	if p.ActorSubjectID.IsZero() {
		return fmt.Errorf("%s: %w: actor subject is required", op, ErrInvalidPaymentAttemptPayer)
	}

	return nil
}
