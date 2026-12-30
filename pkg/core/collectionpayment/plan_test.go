package collectionpayment

import (
	"bytes"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestPlanRejectsPrincipalWaiverAndDuplicateItems(t *testing.T) {
	customer, err := model.ParseCustomerID(uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}

	external, err := model.ParseExternalCustomerID(uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}

	contract, err := model.ParseContractID(uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}

	installment, err := model.ParseInstallmentID(uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}

	account, err := model.ParseCreditAccountID(uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}

	merchant, err := model.ParseExternalMerchantID(uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}

	assessment := Assessment{
		SourceType: "bnpl_installment", SourceID: installment.String(),
		SourceVersion: 1, PolicyReference: "assessment-v1", PolicyVersion: "v1",
		AssessedAt: time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC),
	}
	share := uuid.New()
	plan := Plan{
		ID: uuid.New(), CustomerID: customer, ExternalCustomerID: external,
		Currency: model.IRRCurrency, TotalMinor: 1000, Description: "repayment",
		Items: []Item{{
			ID: uuid.New(), InstallmentID: installment, ContractID: contract,
			CreditAccountID: account, CreditKind: model.PayInInstallmentsCreditKind,
			MerchantID: merchant, MerchantEntitlementID: model.ExternalMerchantEntitlementID(uuid.MustParse("12c9e6f4-b30a-5c66-97c6-319ee4be8d7c")),
			FundingShares: []FundingShare{{
				ID: share, Model: FundingPlatform,
				Funder:                  Party{Type: "platform"},
				FinancialRelationshipID: "financial-relationship-registered",
			}},
			Components: []Component{{
				ID: uuid.New(), Kind: PrincipalComponent, Assessment: assessment,
				GrossMinor: 1000, NetMinor: 1000,
				Allocations: []Allocation{{
					ID: uuid.New(), Purpose: ReceivableRecoveryPurpose,
					BeneficiaryType: "merchant", BeneficiaryID: merchant.String(),
					AmountMinor: 1000, RuleReference: "distribution-rule-registered",
					RuleVersion: "v1", EntitlementReference: "12c9e6f4-b30a-5c66-97c6-319ee4be8d7c",
					FundingShareID: &share,
				}},
			}},
		}},
	}
	if err := plan.Validate(); err != nil {
		t.Fatalf("valid plan rejected: %v", err)
	}

	plan.Items[0].Components[0].Adjustments = []Adjustment{{
		ID: uuid.New(), Kind: "waiver", AmountMinor: 100, Assessment: assessment,
	}}
	if err := plan.Validate(); err == nil {
		t.Fatal("previously recognized principal was waived")
	}

	plan.Items[0].Components[0].Adjustments = nil
	plan.TotalMinor = 900
	if err := plan.Validate(); err == nil {
		t.Fatal("inconsistent total accepted")
	}

	plan.TotalMinor = 1000
	plan.Items = append(plan.Items, plan.Items[0])
	plan.Items[1].ID = uuid.New()
	if err := plan.Validate(); err == nil {
		t.Fatal("duplicated installment accepted")
	}
}

// The official FC V10 principal-collection agreement authorizes the persisted
// merchant entitlement as both claim and opaque recognition reference, with
// no funding share or invented financial relationship.
func TestPlanAcceptsOfficialPrincipalCollectionWithoutFundingShare(t *testing.T) {
	t.Parallel()

	installment := model.InstallmentID(uuid.New())
	entitlement := model.ExternalMerchantEntitlementID(uuid.New())
	plan := Plan{
		ID: uuid.New(), CustomerID: model.CustomerID(uuid.New()), ExternalCustomerID: model.ExternalCustomerID(uuid.New()),
		Currency: model.IRRCurrency, TotalMinor: 1000, Description: "repayment",
		Items: []Item{{
			ID: uuid.New(), InstallmentID: installment, ContractID: model.ContractID(uuid.New()),
			CreditAccountID: model.CreditAccountID(uuid.New()), CreditKind: model.PayInInstallmentsCreditKind,
			MerchantID: model.ExternalMerchantID(uuid.New()), MerchantEntitlementID: entitlement,
			Components: []Component{{
				ID: uuid.New(), Kind: PrincipalComponent, GrossMinor: 1000, NetMinor: 1000,
				FinancialClaimID: entitlement.String(),
				Assessment: Assessment{
					SourceType: "bnpl_installment", SourceID: installment.String(), SourceVersion: 1,
					PolicyReference: "bnpl.principal.receivable_recovery", PolicyVersion: "1",
					AssessedAt: time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC),
				},
				Allocations: []Allocation{{
					ID: uuid.New(), Purpose: ReceivableRecoveryPurpose, BeneficiaryType: "platform",
					AmountMinor: 1000, RuleReference: "bnpl.principal.receivable_recovery", RuleVersion: "1",
					EntitlementReference: entitlement.String(), RecognitionReference: entitlement.String(),
				}},
			}},
		}},
	}
	if err := plan.Validate(); err != nil {
		t.Fatalf("official principal-only collection rejected: %v", err)
	}

	absent, err := plan.CanonicalSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if plan.Items[0].FundingShares != nil {
		t.Fatal("canonical persistence mutated input")
	}
	plan.Items[0].FundingShares = []FundingShare{}
	empty, err := plan.CanonicalSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(absent, empty) || !bytes.Contains(empty, []byte(`"FundingShares":[]`)) {
		t.Fatal("nil and empty repeated funding shares are not canonical")
	}

	component := &plan.Items[0].Components[0]
	original := *component
	originalAllocation := component.Allocations[0]
	share := uuid.New()
	for name, mutate := range map[string]func(*Component, *Allocation){
		"wrong claim":        func(c *Component, _ *Allocation) { c.FinancialClaimID = uuid.NewString() },
		"wrong recognition":  func(_ *Component, a *Allocation) { a.RecognitionReference = uuid.NewString() },
		"wrong entitlement":  func(_ *Component, a *Allocation) { a.EntitlementReference = uuid.NewString() },
		"wrong beneficiary":  func(_ *Component, a *Allocation) { a.BeneficiaryType = "merchant" },
		"platform party id":  func(_ *Component, a *Allocation) { a.BeneficiaryID = uuid.NewString() },
		"unknown share":      func(_ *Component, a *Allocation) { a.FundingShareID = &share },
		"wrong amount":       func(_ *Component, a *Allocation) { a.AmountMinor-- },
		"missing rule":       func(_ *Component, a *Allocation) { a.RuleReference = "" },
		"missing version":    func(_ *Component, a *Allocation) { a.RuleVersion = "" },
		"unsupported charge": func(c *Component, _ *Allocation) { c.Kind = LateFeeComponent },
	} {
		t.Run(name, func(t *testing.T) {
			*component = original
			component.Allocations = []Allocation{originalAllocation}
			mutate(component, &component.Allocations[0])
			if err := plan.Validate(); err == nil {
				t.Fatal("invalid principal collection accepted")
			}
		})
	}
}
