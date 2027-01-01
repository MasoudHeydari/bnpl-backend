package decisionuc

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/test/support/financingplanfixture"
	"github.com/parstis/bnpl-backend/test/support/merchanttermsfixture"
)

// stubFinancingPlanCatalog returns ACTIVE published plans for the fixture
// codes seeded by managedpolicyfixture / 000_dev.sql so Create can resolve
// CurrentCheckoutWithPlan without regenerating mockery interfaces.
type stubFinancingPlanCatalog struct {
	plans    map[string]model.FinancingPlan
	versions map[model.FinancingPlanID]model.FinancingPlanVersion
}

func newStubFinancingPlanCatalog() *stubFinancingPlanCatalog {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	actor := model.SubjectID(financingplanfixture.SeedActorSubjectID)

	catalog := &stubFinancingPlanCatalog{
		plans:    map[string]model.FinancingPlan{},
		versions: map[model.FinancingPlanID]model.FinancingPlanVersion{},
	}

	seed := func(id, versionID uuid.UUID, code string, kind model.CreditKind, count int, initial bool) {
		planID := model.FinancingPlanID(id)
		verID := model.FinancingPlanVersionID(versionID)
		catalog.plans[code] = model.FinancingPlan{
			ID:             planID,
			Code:           code,
			Name:           code,
			CreditKind:     kind,
			Status:         model.ActiveFinancingPlanStatus,
			CurrentVersion: 1,
		}
		catalog.versions[planID] = model.FinancingPlanVersion{
			ID:                     verID,
			PlanID:                 planID,
			Version:                1,
			InstallmentCount:       count,
			InitialPaymentRequired: initial,
			ScheduleJSON:           merchanttermsfixture.ScheduleJSON(kind, count, initial),
			PublishedAt:            &now,
			PublishedBy:            &actor,
		}
	}

	seed(
		financingplanfixture.PayIn4UpfrontPlanID,
		financingplanfixture.PayIn4UpfrontVersionID,
		"pay_in_4_upfront",
		model.PayInInstallmentsCreditKind,
		4,
		true,
	)
	seed(
		financingplanfixture.PayIn3PlanID,
		financingplanfixture.PayIn3VersionID,
		"pay_in_3",
		model.PayInInstallmentsCreditKind,
		3,
		false,
	)
	seed(
		financingplanfixture.PayNextMonthPlanID,
		financingplanfixture.PayNextMonthVersionID,
		"pay_next_month",
		model.PayNextMonthCreditKind,
		1,
		false,
	)

	return catalog
}

func (s *stubFinancingPlanCatalog) Conn(repo.Conn) repo.FinancingPlanConnQueryer { return s }
func (s *stubFinancingPlanCatalog) Tx(repo.Tx) repo.FinancingPlanTxQueryer       { return s }

func (s *stubFinancingPlanCatalog) GetByID(_ context.Context, id model.FinancingPlanID) (model.FinancingPlan, error) {
	for _, plan := range s.plans {
		if plan.ID == id {
			return plan, nil
		}
	}

	return model.FinancingPlan{}, cerr.ResourceNotFound(fmt.Errorf("plan not found"))
}

func (s *stubFinancingPlanCatalog) GetByCode(_ context.Context, code string) (model.FinancingPlan, error) {
	plan, ok := s.plans[code]
	if !ok {
		return model.FinancingPlan{}, cerr.ResourceNotFound(fmt.Errorf("plan not found"))
	}

	return plan, nil
}

func (s *stubFinancingPlanCatalog) List(context.Context, repo.FinancingPlanListFilter) ([]model.FinancingPlan, error) {
	return nil, nil
}

func (s *stubFinancingPlanCatalog) GetVersion(
	_ context.Context,
	planID model.FinancingPlanID,
	versionID model.FinancingPlanVersionID,
) (model.FinancingPlanVersion, error) {
	version, ok := s.versions[planID]
	if !ok || version.ID != versionID {
		return model.FinancingPlanVersion{}, cerr.ResourceNotFound(fmt.Errorf("version not found"))
	}

	return version, nil
}

func (s *stubFinancingPlanCatalog) GetVersionByNumber(
	_ context.Context,
	planID model.FinancingPlanID,
	version int,
) (model.FinancingPlanVersion, error) {
	row, ok := s.versions[planID]
	if !ok || row.Version != version {
		return model.FinancingPlanVersion{}, cerr.ResourceNotFound(fmt.Errorf("version not found"))
	}

	return row, nil
}

func (s *stubFinancingPlanCatalog) ListVersions(context.Context, model.FinancingPlanID) ([]model.FinancingPlanVersion, error) {
	return nil, nil
}

func (s *stubFinancingPlanCatalog) Create(context.Context, string, string, model.CreditKind, model.FinancingPlanStatus, model.FinancingPlanCatalogRule, time.Time) (model.FinancingPlan, error) {
	return model.FinancingPlan{}, fmt.Errorf("stub: create not supported")
}

func (s *stubFinancingPlanCatalog) LockByID(context.Context, model.FinancingPlanID) (model.FinancingPlan, error) {
	return model.FinancingPlan{}, fmt.Errorf("stub: lock not supported")
}

func (s *stubFinancingPlanCatalog) UpdateLifecycle(context.Context, model.FinancingPlanID, model.FinancingPlanStatus, int, time.Time) (model.FinancingPlan, error) {
	return model.FinancingPlan{}, fmt.Errorf("stub: update not supported")
}

func (s *stubFinancingPlanCatalog) CreateVersion(context.Context, model.FinancingPlanID, int, bool, json.RawMessage, model.SubjectID, time.Time) (model.FinancingPlanVersion, error) {
	return model.FinancingPlanVersion{}, fmt.Errorf("stub: create version not supported")
}

func (s *stubFinancingPlanCatalog) LockVersion(context.Context, model.FinancingPlanID, model.FinancingPlanVersionID) (model.FinancingPlanVersion, error) {
	return model.FinancingPlanVersion{}, fmt.Errorf("stub: lock version not supported")
}

func (s *stubFinancingPlanCatalog) MarkVersionPublished(context.Context, model.FinancingPlanVersionID, time.Time, model.SubjectID) (model.FinancingPlanVersion, error) {
	return model.FinancingPlanVersion{}, fmt.Errorf("stub: publish not supported")
}

type stubMerchantFinancingEligibility struct{}

func (s stubMerchantFinancingEligibility) Conn(repo.Conn) repo.MerchantFinancingEligibilityConnQueryer {
	return s
}

func (s stubMerchantFinancingEligibility) Tx(repo.Tx) repo.MerchantFinancingEligibilityTxQueryer {
	return s
}

func (s stubMerchantFinancingEligibility) GetByID(context.Context, model.MerchantFinancingEligibilityID) (model.MerchantFinancingEligibility, error) {
	return model.MerchantFinancingEligibility{}, cerr.ResourceNotFound(fmt.Errorf("not found"))
}

func (s stubMerchantFinancingEligibility) GetByMerchantAndPlanVersion(
	_ context.Context,
	merchant model.MerchantProfileID,
	plan model.FinancingPlanID,
	version model.FinancingPlanVersionID,
) (model.MerchantFinancingEligibility, error) {
	return model.MerchantFinancingEligibility{
		ID:                     model.MerchantFinancingEligibilityID(uuid.New()),
		MerchantProfileID:      merchant,
		FinancingPlanID:        plan,
		FinancingPlanVersionID: version,
		Status:                 model.ApprovedEligibilityStatus,
	}, nil
}

func (s stubMerchantFinancingEligibility) ListByMerchantProfileID(
	_ context.Context,
	merchant model.MerchantProfileID,
	status model.EligibilityStatus,
) ([]model.MerchantFinancingEligibility, error) {
	if status != "" && status != model.ApprovedEligibilityStatus {
		return nil, nil
	}

	catalog := newStubFinancingPlanCatalog()
	out := make([]model.MerchantFinancingEligibility, 0, len(catalog.plans))
	for _, plan := range catalog.plans {
		out = append(out, model.MerchantFinancingEligibility{
			ID:                model.MerchantFinancingEligibilityID(uuid.New()),
			MerchantProfileID: merchant,
			FinancingPlanID:   plan.ID,
			Status:            model.ApprovedEligibilityStatus,
		})
	}

	return out, nil
}

func (s stubMerchantFinancingEligibility) Create(context.Context, model.MerchantProfileID, model.FinancingPlanID, model.FinancingPlanVersionID, model.EligibilityStatus, time.Time) (model.MerchantFinancingEligibility, error) {
	return model.MerchantFinancingEligibility{}, fmt.Errorf("stub: create not supported")
}

func (s stubMerchantFinancingEligibility) LockByMerchantAndPlanVersion(context.Context, model.MerchantProfileID, model.FinancingPlanID, model.FinancingPlanVersionID) (model.MerchantFinancingEligibility, error) {
	return model.MerchantFinancingEligibility{}, fmt.Errorf("stub: lock not supported")
}

func (s stubMerchantFinancingEligibility) UpdateStatus(context.Context, model.MerchantFinancingEligibilityID, model.EligibilityStatus, *model.DecisionID, *time.Time, time.Time) (model.MerchantFinancingEligibility, error) {
	return model.MerchantFinancingEligibility{}, fmt.Errorf("stub: update not supported")
}

type stubMerchantPurchaseChannelEligibility struct{}

func (s stubMerchantPurchaseChannelEligibility) Conn(repo.Conn) repo.MerchantPurchaseChannelEligibilityConnQueryer {
	return s
}

func (s stubMerchantPurchaseChannelEligibility) Tx(repo.Tx) repo.MerchantPurchaseChannelEligibilityTxQueryer {
	return s
}

func (s stubMerchantPurchaseChannelEligibility) GetByID(context.Context, model.MerchantPurchaseChannelEligibilityID) (model.MerchantPurchaseChannelEligibility, error) {
	return model.MerchantPurchaseChannelEligibility{}, cerr.ResourceNotFound(fmt.Errorf("not found"))
}

func (s stubMerchantPurchaseChannelEligibility) GetByMerchantAndChannel(
	_ context.Context,
	merchant model.MerchantProfileID,
	channel model.PurchaseChannel,
) (model.MerchantPurchaseChannelEligibility, error) {
	return model.MerchantPurchaseChannelEligibility{
		ID:                model.MerchantPurchaseChannelEligibilityID(uuid.New()),
		MerchantProfileID: merchant,
		Channel:           channel,
		Status:            model.ApprovedEligibilityStatus,
	}, nil
}

func (s stubMerchantPurchaseChannelEligibility) ListByMerchantProfileID(context.Context, model.MerchantProfileID, model.EligibilityStatus) ([]model.MerchantPurchaseChannelEligibility, error) {
	return nil, nil
}

func (s stubMerchantPurchaseChannelEligibility) Create(context.Context, model.MerchantProfileID, model.PurchaseChannel, model.EligibilityStatus, time.Time) (model.MerchantPurchaseChannelEligibility, error) {
	return model.MerchantPurchaseChannelEligibility{}, fmt.Errorf("stub: create not supported")
}

func (s stubMerchantPurchaseChannelEligibility) LockByMerchantAndChannel(context.Context, model.MerchantProfileID, model.PurchaseChannel) (model.MerchantPurchaseChannelEligibility, error) {
	return model.MerchantPurchaseChannelEligibility{}, fmt.Errorf("stub: lock not supported")
}

func (s stubMerchantPurchaseChannelEligibility) UpdateStatus(context.Context, model.MerchantPurchaseChannelEligibilityID, model.EligibilityStatus, *model.DecisionID, *time.Time, time.Time) (model.MerchantPurchaseChannelEligibility, error) {
	return model.MerchantPurchaseChannelEligibility{}, fmt.Errorf("stub: update not supported")
}

type stubAgreement struct{ repo.AgreementTxQueryer }

func (s stubAgreement) Conn(repo.Conn) repo.AgreementConnQueryer { return s }
func (s stubAgreement) Tx(repo.Tx) repo.AgreementTxQueryer       { return s }

func (s stubAgreement) GetTemplateByID(context.Context, model.AgreementTemplateID) (model.AgreementTemplate, error) {
	return model.AgreementTemplate{}, cerr.ResourceNotFound(fmt.Errorf("not found"))
}

func (s stubAgreement) GetTemplateByCode(context.Context, string) (model.AgreementTemplate, error) {
	return model.AgreementTemplate{}, cerr.ResourceNotFound(fmt.Errorf("not found"))
}

func (s stubAgreement) ListTemplates(context.Context, repo.AgreementTemplateListFilter) ([]model.AgreementTemplate, error) {
	return nil, nil
}

func (s stubAgreement) GetTemplateVersion(context.Context, model.AgreementTemplateID, int) (model.AgreementTemplateVersion, error) {
	return model.AgreementTemplateVersion{}, cerr.ResourceNotFound(fmt.Errorf("not found"))
}

func (s stubAgreement) ListTemplateVersions(context.Context, model.AgreementTemplateID) ([]model.AgreementTemplateVersion, error) {
	return nil, nil
}

var (
	stubMerchantCooperationAgreementID = model.AgreementID(uuid.MustParse("a1111111-1111-4111-8111-111111111201"))
	stubMerchantCooperationTemplateID  = model.AgreementTemplateID(uuid.MustParse("a1111111-1111-4111-8111-111111111101"))
)

func stubMerchantCooperationAgreement(merchant model.MerchantProfileID) model.Agreement {
	from := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	merchantID := merchant

	catalog := newStubFinancingPlanCatalog()
	var rows []model.MerchantAgreementCommercialRow
	for _, plan := range catalog.plans {
		for _, channel := range []model.PurchaseChannel{model.OnlinePurchaseChannel, model.POSPurchaseChannel, model.PaymentLinkPurchaseChannel} {
			rows = append(rows, merchanttermsfixture.Row(plan, catalog.versions[plan.ID], channel))
		}
	}

	return model.Agreement{
		TermsSnapshot:     merchanttermsfixture.TermsJSON(model.IRRCurrency, rows...),
		ID:                stubMerchantCooperationAgreementID,
		AgreementType:     model.MerchantCooperationAgreementType,
		TemplateID:        stubMerchantCooperationTemplateID,
		TemplateVersion:   1,
		Status:            model.ActiveAgreementStatus,
		PartyType:         model.MerchantAgreementPartyType,
		MerchantProfileID: &merchantID,
		ValidFrom:         &from,
	}
}

func (s stubAgreement) GetByID(_ context.Context, id model.AgreementID) (model.Agreement, error) {
	if id != stubMerchantCooperationAgreementID {
		return model.Agreement{}, cerr.ResourceNotFound(fmt.Errorf("not found"))
	}

	return stubMerchantCooperationAgreement(model.MerchantProfileID{}), nil
}

func (s stubAgreement) List(context.Context, repo.AgreementListFilter) ([]model.Agreement, error) {
	return nil, nil
}

func (s stubAgreement) FindEffectiveForMerchant(
	_ context.Context,
	merchant model.MerchantProfileID,
	agreementType model.AgreementType,
	_ time.Time,
) (model.Agreement, error) {
	if agreementType != model.MerchantCooperationAgreementType {
		return model.Agreement{}, cerr.ResourceNotFound(fmt.Errorf("not found"))
	}

	return stubMerchantCooperationAgreement(merchant), nil
}

func (s stubAgreement) ListEffectiveForBusinessPartner(context.Context, model.BusinessPartnerID, model.AgreementType, time.Time) ([]model.Agreement, error) {
	return nil, nil
}

func (s stubAgreement) ListAcceptances(context.Context, model.AgreementID) ([]model.AgreementAcceptance, error) {
	return nil, nil
}

func (s stubAgreement) CreateTemplate(context.Context, repo.CreateAgreementTemplateParams) (model.AgreementTemplate, error) {
	return model.AgreementTemplate{}, fmt.Errorf("stub: create template not supported")
}

func (s stubAgreement) LockTemplateByID(context.Context, model.AgreementTemplateID) (model.AgreementTemplate, error) {
	return model.AgreementTemplate{}, fmt.Errorf("stub: lock template not supported")
}

func (s stubAgreement) UpdateTemplateLifecycle(context.Context, model.AgreementTemplateID, string, model.AgreementTemplateStatus, int, time.Time) (model.AgreementTemplate, error) {
	return model.AgreementTemplate{}, fmt.Errorf("stub: update template not supported")
}

func (s stubAgreement) CreateTemplateVersion(context.Context, repo.CreateAgreementTemplateVersionParams) (model.AgreementTemplateVersion, error) {
	return model.AgreementTemplateVersion{}, fmt.Errorf("stub: create template version not supported")
}

func (s stubAgreement) LockTemplateVersion(context.Context, model.AgreementTemplateID, int) (model.AgreementTemplateVersion, error) {
	return model.AgreementTemplateVersion{}, fmt.Errorf("stub: lock template version not supported")
}

func (s stubAgreement) MarkTemplateVersionPublished(context.Context, model.AgreementTemplateVersionID, time.Time, model.SubjectID) (model.AgreementTemplateVersion, error) {
	return model.AgreementTemplateVersion{}, fmt.Errorf("stub: publish template version not supported")
}

func (s stubAgreement) Create(context.Context, repo.CreateAgreementParams) (model.Agreement, error) {
	return model.Agreement{}, fmt.Errorf("stub: create agreement not supported")
}

func (s stubAgreement) LockByID(context.Context, model.AgreementID) (model.Agreement, error) {
	return model.Agreement{}, fmt.Errorf("stub: lock agreement not supported")
}

func (s stubAgreement) UpdateTerms(context.Context, repo.UpdateAgreementTermsParams) (model.Agreement, error) {
	return model.Agreement{}, fmt.Errorf("stub: update terms not supported")
}

func (s stubAgreement) UpdateDocument(context.Context, repo.UpdateAgreementDocumentParams) (model.Agreement, error) {
	return model.Agreement{}, fmt.Errorf("stub: update document not supported")
}

func (s stubAgreement) UpdateStatus(context.Context, model.AgreementID, model.AgreementStatus, *model.DecisionID, time.Time) (model.Agreement, error) {
	return model.Agreement{}, fmt.Errorf("stub: update status not supported")
}

func (s stubAgreement) CreateAcceptance(context.Context, model.AgreementAcceptance) (model.AgreementAcceptance, error) {
	return model.AgreementAcceptance{}, fmt.Errorf("stub: create acceptance not supported")
}

func (s stubAgreement) FindGoverningHead(context.Context, model.Agreement) (model.Agreement, error) {
	return model.Agreement{}, cerr.ResourceNotFound(fmt.Errorf("not found"))
}

func (s stubAgreement) AppendMerchantOnboardingConsent(context.Context, model.MerchantMasterConsent) error {
	return fmt.Errorf("stub: append merchant master consent not supported")
}

func (s stubAgreement) GetGenerationByCommandID(context.Context, uuid.UUID) (model.Agreement, error) {
	return model.Agreement{}, cerr.ResourceNotFound(fmt.Errorf("not found"))
}

func (s stubAgreement) GetMerchantOnboardingConsent(context.Context, model.AgreementID) (model.MerchantOnboardingConsent, error) {
	return model.MerchantOnboardingConsent{}, nil
}

func (s *stubFinancingPlanCatalog) LockByIDs(context.Context, []model.FinancingPlanID) ([]model.FinancingPlan, error) {
	return nil, fmt.Errorf("stub: batch financing plan lock not supported")
}

func (s *stubFinancingPlanCatalog) GetVersionsByIDs(context.Context, []model.FinancingPlanVersionID) ([]model.FinancingPlanVersion, error) {
	return nil, fmt.Errorf("stub: batch exact financing versions not supported")
}

func (s *stubFinancingPlanCatalog) GetCurrentVersionsByPlanIDs(context.Context, []model.FinancingPlanID) ([]model.FinancingPlanVersion, error) {
	return nil, fmt.Errorf("stub: batch current financing versions not supported")
}
