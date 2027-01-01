package model

import (
	"fmt"
)

// PayerType identifies who funds a repayment or collection payment session.
//
// Debtor is always the contract / customer-credit obligor (the customer whose
// exposure is reduced when FC authoritatively settles). Payer may be that same
// customer (self-pay) or a BusinessPartner organization on their behalf.
// Operator identity (panel user, agent) is separate from Payer.
type PayerType string

const (
	// CustomerPayerType means the payer is a CustomerProfile (typically the debtor).
	CustomerPayerType PayerType = "customer"

	// BusinessPartnerPayerType means the payer is a BNPL BusinessPartner
	// organization (Identity external_organization_id resolved separately).
	BusinessPartnerPayerType PayerType = "business_partner"
)

// IsValid reports whether the payer type is known to the domain.
func (t PayerType) IsValid() bool {
	switch t {
	case CustomerPayerType, BusinessPartnerPayerType:
		return true

	default:
		return false
	}
}

// String returns the wire/database payer type value.
func (t PayerType) String() string { return string(t) }

// PayerRef points at exactly one funding party for a payment session.
type PayerRef struct {
	Type PayerType

	// CustomerID is set when Type is CustomerPayerType.
	CustomerID *CustomerID

	// BusinessPartnerID is set when Type is BusinessPartnerPayerType.
	BusinessPartnerID *BusinessPartnerID
}

// CustomerPayerRef builds a customer self-payer reference.
func CustomerPayerRef(customerID CustomerID) PayerRef {
	id := customerID

	return PayerRef{
		Type:       CustomerPayerType,
		CustomerID: &id,
	}
}

// BusinessPartnerPayerRef builds an organizational payer reference.
func BusinessPartnerPayerRef(partnerID BusinessPartnerID) PayerRef {
	id := partnerID

	return PayerRef{
		Type:              BusinessPartnerPayerType,
		BusinessPartnerID: &id,
	}
}

// Validate checks that Type and identity pointers are consistent.
func (p PayerRef) Validate() error {
	const op = "model.PayerRef.Validate"

	if !p.Type.IsValid() {
		return fmt.Errorf("%s: invalid payer type %q", op, p.Type)
	}

	hasCustomer := p.CustomerID != nil && !p.CustomerID.IsZero()
	hasPartner := p.BusinessPartnerID != nil && !p.BusinessPartnerID.IsZero()

	switch p.Type {
	case CustomerPayerType:
		if !hasCustomer || hasPartner {
			return fmt.Errorf("%s: customer payer requires exactly one customer_id", op)
		}

	case BusinessPartnerPayerType:
		if !hasPartner || hasCustomer {
			return fmt.Errorf("%s: business_partner payer requires exactly one business_partner_id", op)
		}
	}

	return nil
}

// ResolvePayer returns an explicit payer or defaults to the debtor customer.
func ResolvePayer(explicit *PayerRef, debtorCustomerID CustomerID) (PayerRef, error) {
	const op = "model.ResolvePayer"

	if explicit == nil {
		return CustomerPayerRef(debtorCustomerID), nil
	}

	if err := explicit.Validate(); err != nil {
		return PayerRef{}, fmt.Errorf("%s: %w", op, err)
	}

	return *explicit, nil
}