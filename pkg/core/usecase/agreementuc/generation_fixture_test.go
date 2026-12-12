package agreementuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type fixtureGenerationSource struct{}

func (fixtureGenerationSource) ResolveParties(_ context.Context, in GenerateInput) (model.AgreementPartySnapshot, error) {
	name := "فروشگاه نمونه"
	counterparty := "merchant-fixture"
	source := "merchant_reference"
	if in.AgreementType == model.OrganizationalCreditGuaranteeAgreementType {
		name, counterparty, source = "نمونه سازمانی", "guarantor-fixture", "identity_organization"
	}

	return model.AgreementPartySnapshot{
		Schema: model.AgreementSnapshotVersion, Name: name,
		Counterparty: model.AgreementPartyFacts{LegalName: name, RegistrationID: "12345", ExternalID: counterparty, Source: source, SourceRevision: 2},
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
