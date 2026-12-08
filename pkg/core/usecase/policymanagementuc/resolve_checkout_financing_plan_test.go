package policymanagementuc_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	configured "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
	"github.com/parstis/bnpl-backend/test/support/merchanttermsfixture"
)

func TestResolveCheckoutFinancingPlan_OrderedPick(t *testing.T) {
	t.Parallel()

	merchant := model.MerchantProfileID(uuid.New())
	first := activePlan(t, "pay_in_3", model.PayInInstallmentsCreditKind, 3, false)
	second := activePlan(t, "pay_in_4_upfront", model.PayInInstallmentsCreditKind, 4, true)

	plans := &fakeFinancingPlans{byCode: map[string]model.FinancingPlan{
		first.plan.Code:  first.plan,
		second.plan.Code: second.plan,
	}, versions: map[model.FinancingPlanVersionID]model.FinancingPlanVersion{
		first.version.ID:  first.version,
		second.version.ID: second.version,
	}}
	financing := &fakeMerchantFinancing{
		rows: map[planKey]model.MerchantFinancingEligibility{
			{merchant, second.plan.ID}: approvedFinancing(merchant, second.plan.ID),
		},
	}
	channels := &fakeChannels{rows: map[channelKey]model.MerchantPurchaseChannelEligibility{
		{merchant, model.OnlinePurchaseChannel}: approvedChannel(merchant, model.OnlinePurchaseChannel),
	}}
	agreements := &fakeAgreements{effective: map[model.MerchantProfileID]model.Agreement{
		merchant: effectiveCooperation(merchant, plans),
	}}

	query := baseQuery(merchant, []string{first.plan.Code, second.plan.Code})
	// A gross amount above the principal cap must still reach the selected
	// plan's financing evaluator; merchant/plan eligibility remains enforced.
	query.AmountMinor = query.Configuration.MaxFinancedAmountMinor + 1
	resolution, err := policymanagementuc.ResolveCheckoutFinancingPlan(
		context.Background(),
		policymanagementuc.CheckoutFinancingPlanRepos{
			Plans:             plans,
			MerchantFinancing: financing,
			PurchaseChannels:  channels,
			Agreements:        agreements,
		},
		query,
	)
	require.NoError(t, err)
	require.Equal(t, second.plan.Code, resolution.Freeze.FinancingPlanCode)
	require.Equal(t, second.version.ID, resolution.Freeze.FinancingPlanVersionID)
	require.Equal(t, 4, resolution.Terms.InstallmentCount)
	require.True(t, resolution.Freeze.InitialPaymentRequired)
}

func TestResolveCheckoutFinancingPlan_SkipIneligibleContinue(t *testing.T) {
	t.Parallel()

	merchant := model.MerchantProfileID(uuid.New())
	missing := "missing_plan"
	inactive := activePlan(t, "inactive_plan", model.PayInInstallmentsCreditKind, 3, false)
	inactive.plan.Status = model.DraftFinancingPlanStatus
	inactive.plan.CurrentVersion = 0
	winner := activePlan(t, "pay_in_4_upfront", model.PayInInstallmentsCreditKind, 4, true)

	plans := &fakeFinancingPlans{byCode: map[string]model.FinancingPlan{
		inactive.plan.Code: inactive.plan,
		winner.plan.Code:   winner.plan,
	}, versions: map[model.FinancingPlanVersionID]model.FinancingPlanVersion{
		inactive.version.ID: inactive.version,
		winner.version.ID:   winner.version,
	}}
	financing := &fakeMerchantFinancing{rows: map[planKey]model.MerchantFinancingEligibility{
		{merchant, winner.plan.ID}: approvedFinancing(merchant, winner.plan.ID),
	}}
	channels := &fakeChannels{rows: map[channelKey]model.MerchantPurchaseChannelEligibility{
		{merchant, model.OnlinePurchaseChannel}: approvedChannel(merchant, model.OnlinePurchaseChannel),
	}}
	agreements := &fakeAgreements{effective: map[model.MerchantProfileID]model.Agreement{
		merchant: effectiveCooperation(merchant, plans),
	}}

	resolution, err := policymanagementuc.ResolveCheckoutFinancingPlan(
		context.Background(),
		policymanagementuc.CheckoutFinancingPlanRepos{
			Plans:             plans,
			MerchantFinancing: financing,
			PurchaseChannels:  channels,
			Agreements:        agreements,
		},
		baseQuery(merchant, []string{missing, inactive.plan.Code, winner.plan.Code}),
	)
	require.NoError(t, err)
	require.Equal(t, winner.plan.Code, resolution.Freeze.FinancingPlanCode)
}

func TestResolveCheckoutFinancingPlan_GetByCodeStorageErrorFailsClosed(t *testing.T) {
	t.Parallel()

	merchant := model.MerchantProfileID(uuid.New())
	winner := activePlan(t, "pay_in_4_upfront", model.PayInInstallmentsCreditKind, 4, true)
	storageErr := errors.New("disk full")

	plans := &fakeFinancingPlans{
		byCode: map[string]model.FinancingPlan{winner.plan.Code: winner.plan},
		versions: map[model.FinancingPlanVersionID]model.FinancingPlanVersion{
			winner.version.ID: winner.version,
		},
		getByCodeErr: map[string]error{"boom": storageErr},
	}
	financing := &fakeMerchantFinancing{rows: map[planKey]model.MerchantFinancingEligibility{
		{merchant, winner.plan.ID}: approvedFinancing(merchant, winner.plan.ID),
	}}
	channels := &fakeChannels{rows: map[channelKey]model.MerchantPurchaseChannelEligibility{
		{merchant, model.OnlinePurchaseChannel}: approvedChannel(merchant, model.OnlinePurchaseChannel),
	}}
	agreements := &fakeAgreements{effective: map[model.MerchantProfileID]model.Agreement{
		merchant: effectiveCooperation(merchant, plans),
	}}

	_, err := policymanagementuc.ResolveCheckoutFinancingPlan(
		context.Background(),
		policymanagementuc.CheckoutFinancingPlanRepos{
			Plans:             plans,
			MerchantFinancing: financing,
			PurchaseChannels:  channels,
			Agreements:        agreements,
		},
		baseQuery(merchant, []string{"boom", winner.plan.Code}),
	)
	require.Error(t, err)
	require.ErrorIs(t, err, storageErr)
	require.False(t, policymanagementuc.IsCheckoutFinancingPlanUnavailable(err))
}

func TestResolveCheckoutFinancingPlan_NoneEligible(t *testing.T) {
	t.Parallel()

	merchant := model.MerchantProfileID(uuid.New())
	plan := activePlan(t, "pay_in_4_upfront", model.PayInInstallmentsCreditKind, 4, true)

	plans := &fakeFinancingPlans{byCode: map[string]model.FinancingPlan{
		plan.plan.Code: plan.plan,
	}, versions: map[model.FinancingPlanVersionID]model.FinancingPlanVersion{
		plan.version.ID: plan.version,
	}}
	financing := &fakeMerchantFinancing{rows: map[planKey]model.MerchantFinancingEligibility{}}
	channels := &fakeChannels{rows: map[channelKey]model.MerchantPurchaseChannelEligibility{
		{merchant, model.OnlinePurchaseChannel}: approvedChannel(merchant, model.OnlinePurchaseChannel),
	}}
	agreements := &fakeAgreements{effective: map[model.MerchantProfileID]model.Agreement{
		merchant: effectiveCooperation(merchant, plans),
	}}

	_, err := policymanagementuc.ResolveCheckoutFinancingPlan(
		context.Background(),
		policymanagementuc.CheckoutFinancingPlanRepos{
			Plans:             plans,
			MerchantFinancing: financing,
			PurchaseChannels:  channels,
			Agreements:        agreements,
		},
		baseQuery(merchant, []string{plan.plan.Code}),
	)
	require.Error(t, err)
	require.ErrorIs(t, err, policymanagementuc.ErrNoEligibleCheckoutFinancingPlan)
	require.True(t, policymanagementuc.IsCheckoutFinancingPlanUnavailable(err))
}

func baseQuery(merchant model.MerchantProfileID, codes []string) policymanagementuc.CheckoutFinancingPlanQuery {
	return policymanagementuc.CheckoutFinancingPlanQuery{
		Configuration: configured.Configuration{
			CreditKind:                  model.PayInInstallmentsCreditKind,
			FinancingPlanCodes:          codes,
			DecisionTTLSeconds:          600,
			InitialPaymentWindowSeconds: 300,
			MaxFinancedAmountMinor:      5_000_000,
			GracePeriodDays:             3,
			ReminderLeadDays:            2,
		},
		MerchantProfileID:           merchant,
		Channel:                     model.OnlinePurchaseChannel,
		CreditKind:                  model.PayInInstallmentsCreditKind,
		AmountMinor:                 100_000,
		Currency:                    model.IRRCurrency,
		At:                          time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC),
		RequireCooperationAgreement: true,
	}
}

type seededPlan struct {
	plan    model.FinancingPlan
	version model.FinancingPlanVersion
}

func activePlan(
	t *testing.T,
	code string,
	kind model.CreditKind,
	count int,
	initial bool,
) seededPlan {
	t.Helper()

	planID := model.FinancingPlanID(uuid.New())
	versionID := model.FinancingPlanVersionID(uuid.New())
	published := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	actor := model.SubjectID(uuid.New())

	return seededPlan{
		plan: model.FinancingPlan{
			ID:             planID,
			Code:           code,
			Name:           code,
			CreditKind:     kind,
			Status:         model.ActiveFinancingPlanStatus,
			CurrentVersion: 1,
		},
		version: model.FinancingPlanVersion{
			ID:                     versionID,
			PlanID:                 planID,
			Version:                1,
			InstallmentCount:       count,
			InitialPaymentRequired: initial,
			ScheduleJSON:           merchanttermsfixture.ScheduleJSON(kind, count, initial),
			PublishedAt:            &published,
			PublishedBy:            &actor,
		},
	}
}

func approvedFinancing(merchant model.MerchantProfileID, plan model.FinancingPlanID) model.MerchantFinancingEligibility {
	return model.MerchantFinancingEligibility{
		ID:                model.MerchantFinancingEligibilityID(uuid.New()),
		MerchantProfileID: merchant,
		FinancingPlanID:   plan,
		Status:            model.ApprovedEligibilityStatus,
	}
}

func approvedChannel(merchant model.MerchantProfileID, channel model.PurchaseChannel) model.MerchantPurchaseChannelEligibility {
	return model.MerchantPurchaseChannelEligibility{
		ID:                model.MerchantPurchaseChannelEligibilityID(uuid.New()),
		MerchantProfileID: merchant,
		Channel:           channel,
		Status:            model.ApprovedEligibilityStatus,
	}
}

func effectiveCooperation(merchant model.MerchantProfileID, plans *fakeFinancingPlans) model.Agreement {
	from := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	merchantID := merchant

	var rows []model.MerchantAgreementCommercialRow
	for _, version := range plans.versions {
		for _, plan := range plans.byCode {
			if plan.ID == version.PlanID {
				rows = append(rows, merchanttermsfixture.Row(plan, version, model.OnlinePurchaseChannel))
			}
		}
	}

	return model.Agreement{
		TermsSnapshot:     merchanttermsfixture.TermsJSON(model.IRRCurrency, rows...),
		ID:                model.AgreementID(uuid.New()),
		AgreementType:     model.MerchantCooperationAgreementType,
		Status:            model.ActiveAgreementStatus,
		PartyType:         model.MerchantAgreementPartyType,
		MerchantProfileID: &merchantID,
		ValidFrom:         &from,
	}
}

type planKey struct {
	merchant model.MerchantProfileID
	plan     model.FinancingPlanID
}

type channelKey struct {
	merchant model.MerchantProfileID
	channel  model.PurchaseChannel
}

type fakeFinancingPlans struct {
	byCode       map[string]model.FinancingPlan
	versions     map[model.FinancingPlanVersionID]model.FinancingPlanVersion
	getByCodeErr map[string]error
}

func (f *fakeFinancingPlans) GetByID(context.Context, model.FinancingPlanID) (model.FinancingPlan, error) {
	return model.FinancingPlan{}, notFound()
}

func (f *fakeFinancingPlans) GetByCode(_ context.Context, code string) (model.FinancingPlan, error) {
	if err, ok := f.getByCodeErr[code]; ok {
		return model.FinancingPlan{}, err
	}

	plan, ok := f.byCode[code]
	if !ok {
		return model.FinancingPlan{}, notFound()
	}

	return plan, nil
}

func (f *fakeFinancingPlans) List(context.Context, repo.FinancingPlanListFilter) ([]model.FinancingPlan, error) {
	return nil, nil
}

func (f *fakeFinancingPlans) GetVersion(
	_ context.Context,
	_ model.FinancingPlanID,
	versionID model.FinancingPlanVersionID,
) (model.FinancingPlanVersion, error) {
	version, ok := f.versions[versionID]
	if !ok {
		return model.FinancingPlanVersion{}, notFound()
	}

	return version, nil
}

func (f *fakeFinancingPlans) GetVersionByNumber(
	_ context.Context,
	planID model.FinancingPlanID,
	version int,
) (model.FinancingPlanVersion, error) {
	for _, row := range f.versions {
		if row.PlanID == planID && row.Version == version {
			return row, nil
		}
	}

	return model.FinancingPlanVersion{}, notFound()
}

func (f *fakeFinancingPlans) ListVersions(context.Context, model.FinancingPlanID) ([]model.FinancingPlanVersion, error) {
	return nil, nil
}

type fakeMerchantFinancing struct {
	rows map[planKey]model.MerchantFinancingEligibility
}

func (f *fakeMerchantFinancing) GetByID(
	context.Context,
	model.MerchantFinancingEligibilityID,
) (model.MerchantFinancingEligibility, error) {
	return model.MerchantFinancingEligibility{}, notFound()
}

func (f *fakeMerchantFinancing) GetByMerchantAndPlanVersion(
	_ context.Context,
	merchant model.MerchantProfileID,
	plan model.FinancingPlanID,
	version model.FinancingPlanVersionID,
) (model.MerchantFinancingEligibility, error) {
	row, ok := f.rows[planKey{merchant, plan}]
	if !ok {
		return model.MerchantFinancingEligibility{}, notFound()
	}

	row.FinancingPlanVersionID = version
	return row, nil
}

func (f *fakeMerchantFinancing) ListByMerchantProfileID(
	context.Context,
	model.MerchantProfileID,
	model.EligibilityStatus,
) ([]model.MerchantFinancingEligibility, error) {
	return nil, nil
}

type fakeChannels struct {
	rows map[channelKey]model.MerchantPurchaseChannelEligibility
}

func (f *fakeChannels) GetByID(
	context.Context,
	model.MerchantPurchaseChannelEligibilityID,
) (model.MerchantPurchaseChannelEligibility, error) {
	return model.MerchantPurchaseChannelEligibility{}, notFound()
}

func (f *fakeChannels) GetByMerchantAndChannel(
	_ context.Context,
	merchant model.MerchantProfileID,
	channel model.PurchaseChannel,
) (model.MerchantPurchaseChannelEligibility, error) {
	row, ok := f.rows[channelKey{merchant, channel}]
	if !ok {
		return model.MerchantPurchaseChannelEligibility{}, notFound()
	}

	return row, nil
}

func (f *fakeChannels) ListByMerchantProfileID(
	context.Context,
	model.MerchantProfileID,
	model.EligibilityStatus,
) ([]model.MerchantPurchaseChannelEligibility, error) {
	return nil, nil
}

type fakeAgreements struct {
	effective map[model.MerchantProfileID]model.Agreement
}

func (f *fakeAgreements) GetTemplateByID(context.Context, model.AgreementTemplateID) (model.AgreementTemplate, error) {
	return model.AgreementTemplate{}, notFound()
}

func (f *fakeAgreements) GetTemplateByCode(context.Context, string) (model.AgreementTemplate, error) {
	return model.AgreementTemplate{}, notFound()
}

func (f *fakeAgreements) ListTemplates(context.Context, repo.AgreementTemplateListFilter) ([]model.AgreementTemplate, error) {
	return nil, nil
}

func (f *fakeAgreements) GetTemplateVersion(context.Context, model.AgreementTemplateID, int) (model.AgreementTemplateVersion, error) {
	return model.AgreementTemplateVersion{}, notFound()
}

func (f *fakeAgreements) ListTemplateVersions(context.Context, model.AgreementTemplateID) ([]model.AgreementTemplateVersion, error) {
	return nil, nil
}

func (f *fakeAgreements) GetByID(context.Context, model.AgreementID) (model.Agreement, error) {
	return model.Agreement{}, notFound()
}

func (f *fakeAgreements) List(context.Context, repo.AgreementListFilter) ([]model.Agreement, error) {
	return nil, nil
}

func (f *fakeAgreements) FindEffectiveForMerchant(
	_ context.Context,
	merchant model.MerchantProfileID,
	agreementType model.AgreementType,
	_ time.Time,
) (model.Agreement, error) {
	if agreementType != model.MerchantCooperationAgreementType {
		return model.Agreement{}, notFound()
	}

	row, ok := f.effective[merchant]
	if !ok {
		return model.Agreement{}, notFound()
	}

	return row, nil
}

func (f *fakeAgreements) ListEffectiveForBusinessPartner(
	context.Context,
	model.BusinessPartnerID,
	model.AgreementType,
	time.Time,
) ([]model.Agreement, error) {
	return nil, nil
}

func (f *fakeAgreements) ListAcceptances(context.Context, model.AgreementID) ([]model.AgreementAcceptance, error) {
	return nil, nil
}

func notFound() error {
	return cerr.ResourceNotFound(fmt.Errorf("not found"))
}
