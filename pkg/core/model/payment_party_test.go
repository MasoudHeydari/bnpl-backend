package model_test

import (
	"testing"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestPayerRef_Validate_Customer(t *testing.T) {
	customerID := model.CustomerID(uuid.New())

	ref := model.CustomerPayerRef(customerID)
	if err := ref.Validate(); err != nil {
		t.Fatalf("valid customer payer: %v", err)
	}
}

func TestPayerRef_Validate_BusinessPartner(t *testing.T) {
	partnerID := model.BusinessPartnerID(uuid.New())

	ref := model.BusinessPartnerPayerRef(partnerID)
	if err := ref.Validate(); err != nil {
		t.Fatalf("valid business partner payer: %v", err)
	}
}

func TestPayerRef_Validate_RejectsInvalidCombos(t *testing.T) {
	customerID := model.CustomerID(uuid.New())
	partnerID := model.BusinessPartnerID(uuid.New())

	cases := []model.PayerRef{
		{Type: model.CustomerPayerType},
		{Type: model.CustomerPayerType, BusinessPartnerID: &partnerID},
		{Type: model.CustomerPayerType, CustomerID: &customerID, BusinessPartnerID: &partnerID},
		{Type: model.BusinessPartnerPayerType},
		{Type: model.BusinessPartnerPayerType, CustomerID: &customerID},
		{Type: model.BusinessPartnerPayerType, CustomerID: &customerID, BusinessPartnerID: &partnerID},
		{Type: model.PayerType("merchant")},
	}

	for i, ref := range cases {
		if err := ref.Validate(); err == nil {
			t.Fatalf("case %d: expected validation error", i)
		}
	}
}

func TestResolvePayer_DefaultsToDebtorCustomer(t *testing.T) {
	debtor := model.CustomerID(uuid.New())

	resolved, err := model.ResolvePayer(nil, debtor)
	if err != nil {
		t.Fatalf("resolve default: %v", err)
	}

	if resolved.Type != model.CustomerPayerType {
		t.Fatalf("type %q", resolved.Type)
	}

	if resolved.CustomerID == nil || *resolved.CustomerID != debtor {
		t.Fatal("expected debtor customer id")
	}
}

func TestResolvePayer_RejectsInvalidExplicit(t *testing.T) {
	debtor := model.CustomerID(uuid.New())
	invalid := model.PayerRef{Type: model.CustomerPayerType}

	_, err := model.ResolvePayer(&invalid, debtor)
	if err == nil {
		t.Fatal("expected error")
	}
}