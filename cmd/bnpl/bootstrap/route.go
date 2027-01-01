package bootstrap

import (
	"context"
	"fmt"
	"strings"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantonboardingdraftrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/creditallocationrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/healthrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/merchantparticipationrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/merchantrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/paymentlinkrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/routes"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/shortlinkrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/swaggerrs"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

// RegisterRoutes registers the HTTP routes for App on the owned Gin engine.
//
// Metrics are not registered here. The Prometheus scrape endpoint runs on a
// dedicated operational HTTP server started from Run.
//
// e remains *gin.Engine here because bootstrap owns engine construction and
// global HTTP configuration; resource packages receive gin.IRouter instead.
func (a *App) RegisterRoutes(e *gin.Engine) error {
	const op = "bootstrap.App.RegisterRoutes"

	publicHost := strings.TrimSpace(a.Config.Usecases.ShortLink.PublicHost)
	if publicHost != "" {
		shortlinkrs.Register(
			e,
			a.UseCases.ShortLink,
			shortlinkrs.RegisterOptions{
				PublicHost:   publicHost,
				DynamicCodes: true,
			},
		)
	}

	var developmentMasterDrafts repo.MerchantOnboardingDraft
	var developmentPoints merchantparticipationrs.DevelopmentPointRepositories
	var wizardStatus *merchantparticipationuc.OnboardingWizardReader
	if a.UseCases.DevelopmentOnboardingDrafts != nil {
		developmentMasterDrafts = merchantonboardingdraftrp.New()
		developmentPoints = merchantparticipationrs.DevelopmentPointRepositories{
			Profiles:            a.Repos.MerchantProfile,
			Points:              merchantacceptancepointrp.New(),
			Plans:               a.Repos.FinancingPlan,
			SchedulePointResume: merchantonboardingdraftrp.SchedulePointResumeContinuation,
		}
		var err error
		wizardStatus, err = merchantparticipationuc.NewOnboardingWizardReader(
			a.Pool, a.Infrastructure.Clock, merchantonboardingdraftrp.ReadWizardSnapshot,
		)
		if err != nil {
			return fmt.Errorf("%s: initialize onboarding status: %w", op, err)
		}

		_ = a.pointPaymentLinkOptions()
		if a.UseCases.MerchantAgreement != nil {
			annex := agreementuc.PointAnnexDraftSources{Points: merchantacceptancepointrp.New(), Plans: a.Repos.FinancingPlan, Policies: a.UseCases.DevelopmentPointAnnexPolicies}
			wizardStatus.UseAnnexTermsEvaluator(func(ctx context.Context, inputs []agreementuc.EnsureOnboardingAnnexInput) (map[model.AgreementID]bool, map[model.FinancingPlanVersionID]bool, error) {
				return a.UseCases.MerchantAgreement.ReadOnboardingAnnexReusability(ctx, annex, inputs)
			})
		}
		if a.UseCases.MerchantPaymentLink != nil {
			wizardStatus.UsePublicationEvaluator(a.UseCases.MerchantPaymentLink.EvaluatePointPublicationCommercial)
		}

		if reader, ok := a.External.CheckoutPaymentClient.(pointSettlementReadinessReader); ok && a.requireNewPointConfirmationSettlement() == nil {
			wizardStatus.UseSettlementReadinessEvaluator(reader.ReadSettlementDestination)
		}
	}

	if err := routes.Register(
		e,
		a.UseCases.Health,
		a.UseCases.CheckoutSession,
		a.UseCases.Decision,
		a.UseCases.Contract,
		a.UseCases.Merchant,
		a.UseCases.CustomerAccount,
		a.UseCases.CustomerCredit,
		a.UseCases.MerchantTerminal,
		a.UseCases.MerchantPaymentLink,
		routes.RegisterOptions{
			PolicyManagement:          a.UseCases.PolicyManagement,
			FinancingPlan:             a.UseCases.FinancingPlan,
			BusinessPartner:           a.UseCases.BusinessPartner,
			BusinessPartnerMembership: a.UseCases.BusinessPartnerMembership,
			BusinessPartnerObligation: a.UseCases.BusinessPartnerObligation,
			MerchantParticipation:     a.UseCases.MerchantParticipation,
			MerchantEligibility:       a.UseCases.MerchantEligibility,
			MerchantCommercialTerms:   a.UseCases.MerchantCommercialTerms,
			Agreement:                 a.UseCases.Agreement,
			MerchantAgreement:         a.UseCases.MerchantAgreement,
			DevelopmentMasterDrafts:   developmentMasterDrafts,
			DevelopmentPointAnnexSources: agreementuc.PointAnnexDraftSources{
				Points: developmentPoints.Points, Plans: developmentPoints.Plans,
				Policies: a.UseCases.DevelopmentPointAnnexPolicies,
			},
			DevelopmentOnboardingDrafts: a.UseCases.DevelopmentOnboardingDrafts,
			DevelopmentOnboardingPoints: developmentPoints,
			OnboardingWizardStatus:      wizardStatus,
			AutoPointActivation:         a.AutoActivateMerchantPoint,
			ApplicationCommands: merchantparticipationrs.ApplicationCommandOptions{
				Advance:     a.AdvanceMerchantOnboardingApplication,
				SelectPlans: a.SelectMerchantOnboardingPlans,
				Review:      a.ReviewMerchantOnboardingApplication,
				List: func(ctx context.Context, auth permission.AuthContext, in merchantparticipationuc.AdminListOnboardingInput) (merchantparticipationuc.AdminListOnboardingOutput, error) {
					return wizardStatus.AdminListApplications(ctx, auth, in, merchantonboardingdraftrp.ListWizardCandidates)
				},
			},
			MerchantSettlement:         a.UseCases.MerchantSettlementReader,
			CreditAllocation:           a.UseCases.CreditAllocation,
			CreditAllocationOptions:    creditallocationrs.RegisterOptions{ImportMaxItems: a.Config.Usecases.CreditAllocation.EffectiveMaxItems(), ImportMaxBodyBytes: a.Config.Usecases.CreditAllocation.EffectiveMaxBodyBytes()},
			RepaymentBatchProviderCode: a.Config.External.FinancialCore.CheckoutPaymentProviderCode,
			RepaymentBatchReturnURL:    a.Config.External.FinancialCore.PaymentReturnURL,
			Merchant:                   merchantrs.RegisterOptions{},
			MerchantPaymentLink:        a.pointPaymentLinkOptions(),
			PaymentLink: paymentlinkrs.RegisterOptions{
				ResolvePointAware: a.resolvePublicPaymentLink,
				PointCheckout:     pointBuyerHTTP{app: a},
			},
			Health: healthrs.RegisterOptions{
				Enabled: a.Config.Usecases.Health.Enabled,
			},
			Swagger: swaggerrs.RegisterOptions{
				Enabled: a.Config.Gin.Swagger.Enabled,
			},
		},
		a.UseCases.RepaymentBatch,
	); err != nil {
		return fmt.Errorf("%s: register api routes: %w", op, err)
	}

	return nil
}
