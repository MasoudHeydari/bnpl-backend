package agreementuc

import (
	"context"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

var fixtureExternalMerchant = model.ExternalMerchantID(uuid.MustParse("1a367d8f-05e8-4074-a71f-99417efea242"))
var fixtureContractingSubject = model.ExternalSubjectID(uuid.MustParse("25eeaa74-4d8c-4c72-be54-d3e516b6d59f"))

type fixtureMerchantReference struct {
	merchant.ReferenceClient
}

func (fixtureMerchantReference) GetMerchant(_ context.Context, id model.ExternalMerchantID) (merchant.MerchantRef, error) {
	return merchant.MerchantRef{
		MerchantID: id, ContractingSubjectID: fixtureContractingSubject,
		ObservedAt: testNow, TradeName: "Fixture", CommercialStatus: merchant.OperationalStatusActive, AggregateVersion: 1,
	}, nil
}

type fixtureGenerationSource struct{}

func (fixtureGenerationSource) ResolveParties(_ context.Context, in GenerateInput) (model.AgreementPartySnapshot, error) {
	name := "فروشگاه نمونه"
	counterparty := "merchant-fixture"
	source := "merchant_reference"
	if in.AgreementType == model.OrganizationalCreditGuaranteeAgreementType {
		name, counterparty, source = "نمونه سازمانی", "guarantor-fixture", "identity_organization"
	}

	facts := model.AgreementPartyFacts{LegalName: name, RegistrationID: "12345", ExternalID: counterparty, Source: source, SourceRevision: 2}
	if in.AgreementType == model.MerchantCooperationAgreementType {
		facts = model.AgreementPartyFacts{
			LegalName: name, Source: "merchant_legal_reference_v1", MerchantVersion: 1,
			MerchantLegal: &model.MerchantAgreementLegalFacts{
				MerchantID: fixtureExternalMerchant, SubjectID: fixtureContractingSubject, Kind: "company",
				NationalIdentifier: "00123456789", LegalDataVersion: "fixture-r1",
				EvidenceReference: "fixture/provenance", VerifiedAt: testNow,
			},
		}
	}

	return model.AgreementPartySnapshot{
		Schema: model.AgreementSnapshotVersion, Name: name,
		Counterparty: facts,
		Issuer:       model.AgreementPartyFacts{LegalName: "پرداخت اعتباری آزمایشی", RegistrationID: "78910", ExternalID: "bnpl-fixture", Source: "bnpl_issuer_configuration", SourceRevision: 1},
	}, nil
}

func (fixtureGenerationSource) MerchantCommercialTerms(_ context.Context, _ repo.Tx, in GenerateInput, _ model.AgreementPartySnapshot) (model.MerchantAgreementTerms, error) {
	terms := model.MerchantAgreementTerms{Schema: model.AgreementSnapshotVersion, Currency: in.GuaranteedLimitCurrency}
	for _, id := range in.MerchantTerms.PlanIDs {
		for _, channel := range in.MerchantTerms.Channels {
			terms.Rows = append(terms.Rows, model.MerchantAgreementCommercialRow{
				PlanID: id, PlanVersionID: model.FinancingPlanVersionID{2}, PlanVersion: 1, PlanCode: "test_plan",
				InstallmentCount: 2, InitialPaymentRequired: true,
				Schedule: model.FinancingSchedule{Installments: []model.FinancingScheduleEntry{
					{Sequence: 1, DueKind: model.AtPurchaseFinancingDue}, {Sequence: 2, DueKind: model.MonthsAfterPurchaseFinancingDue, Months: 1},
				}},
				Channel: channel, CommissionAtIssueBPS: 250, CommissionMinBPS: 250, CommissionMaxBPS: 250,
				CommissionPolicy:   model.AgreementPolicyRef{ID: "test-commission", Version: "1"},
				SettlementPolicy:   model.AgreementPolicyRef{ID: "test-settlement", Version: "1"},
				SettlementSchedule: []model.AgreementSettlementTerm{{MonthOffset: 1, DayOfMonth: 5, ShareBPS: 10000}},
			})
		}
	}

	return terms, nil
}

// Test wiring: the fixture supplies deterministic immutable legal evidence.
func (fixtureGenerationSource) RevalidateMerchantLegalEvidence(context.Context, GenerateInput, model.AgreementPartySnapshot) (int64, error) {
	return 1, nil
}

func (fixtureGenerationSource) RequireCurrentMerchantIssuance(context.Context, repo.Tx, model.MerchantProfileID, model.AgreementPartySnapshot, int64) error {
	return nil
}
