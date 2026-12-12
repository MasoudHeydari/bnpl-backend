package model

import (
	"errors"
	"fmt"
	"time"
)

// ErrInvalidBusinessPartnerContractLink is returned when a contract link
// violates its invariants.
var ErrInvalidBusinessPartnerContractLink = errors.New("invalid business partner contract link")

// BusinessPartnerContractLink is the historical Contract ↔ BusinessPartner ↔
// Guarantee relationship used to decide which obligations a BusinessPartner
// may list and pay.
//
// The link is derived from facts that are never rewritten: the contract's
// credit owner held a membership in the partner when the contract was
// created. The purchase gate only lets an owner originate new purchases while
// the membership is active and the credit scope is organizational, so any
// contract created inside a membership window drew organizational credit
// backed by that partner's guarantee.
//
// The link does not depend on the current membership status, on the current
// guarantee agreement status, or on guarantee validity dates. A terminated
// membership or an expired guarantee keeps the link, so prior obligations stay
// payable. The link never reaches credit accounts: it cannot revive expired
// credit.
type BusinessPartnerContractLink struct {
	// BusinessPartnerID is the sponsoring organization.
	BusinessPartnerID BusinessPartnerID `db:"business_partner_id" json:"business_partner_id"`

	// ContractID is the debtor's purchase contract.
	ContractID ContractID `db:"contract_id" json:"contract_id"`

	// CreditOwnerID is the debtor's legal person.
	CreditOwnerID CreditOwnerID `db:"credit_owner_id" json:"credit_owner_id"`

	// MembershipID is the membership whose window contains the contract's
	// creation time.
	MembershipID BusinessPartnerMembershipID `db:"membership_id" json:"membership_id"`

	// MembershipStatus is the current status of that membership. It is
	// informational only and never gates payment.
	MembershipStatus BusinessPartnerMembershipStatus `db:"membership_status" json:"membership_status"`

	// MembershipCreatedAt opens the membership window.
	MembershipCreatedAt time.Time `db:"membership_created_at" json:"membership_created_at"`

	// MembershipTerminatedAt closes the membership window; nil while open.
	MembershipTerminatedAt *time.Time `db:"membership_terminated_at" json:"membership_terminated_at,omitempty"`

	// GuaranteeAgreementID is the guarantee agreement of the partner that was
	// effective for the contract's creation time, when one could be resolved.
	// It is evidence only; its current status never gates payment.
	GuaranteeAgreementID *AgreementID `db:"guarantee_agreement_id" json:"guarantee_agreement_id,omitempty"`

	// ContractStatus is the current contract lifecycle status.
	ContractStatus ContractStatus `db:"contract_status" json:"contract_status"`

	// Currency is the contract currency.
	Currency Currency `db:"currency" json:"currency"`

	// RequestedAmountMinor is the gross purchase amount.
	RequestedAmountMinor uint64 `db:"requested_amount_minor" json:"requested_amount_minor"`

	// RemainingPrincipalAmountMinor is the outstanding financed principal.
	RemainingPrincipalAmountMinor uint64 `db:"remaining_principal_amount_minor" json:"remaining_principal_amount_minor"`

	// ContractCreatedAt is when the contract was created; it is the keyset
	// cursor for listings.
	ContractCreatedAt time.Time `db:"contract_created_at" json:"contract_created_at"`
}

// IsHistorical reports whether the membership behind the link is already
// closed. Historical links stay payable.
func (l BusinessPartnerContractLink) IsHistorical() bool {
	return !l.MembershipStatus.IsOpen()
}

// Validate checks the structural invariants of the link.
func (l BusinessPartnerContractLink) Validate() error {
	const op = "model.BusinessPartnerContractLink.Validate"

	if l.BusinessPartnerID.IsZero() || l.ContractID.IsZero() || l.MembershipID.IsZero() {
		return fmt.Errorf("%s: %w: identities are required", op, ErrInvalidBusinessPartnerContractLink)
	}

	if !l.MembershipStatus.IsValid() {
		return fmt.Errorf("%s: %w: membership status", op, ErrInvalidBusinessPartnerContractLink)
	}

	return nil
}
