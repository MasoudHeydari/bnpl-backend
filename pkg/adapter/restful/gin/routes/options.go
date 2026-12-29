package routes

import (
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/checkoutsessionrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/contractrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/creditallocationrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/customercreditrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/customerrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/decisionrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/healthrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/installmentpaymentrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/merchantparticipationrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/merchantpaymentlinkrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/merchantrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/merchantterminalrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/paymentlinkrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/swaggerrs"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartnermembershipuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartnerobligationuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartneruc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/creditallocationuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financingplanuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantcommercialtermsuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchanteligibilityuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantsettlementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// RegisterOptions groups registration options for HTTP resources.
//
// Each resource that exposes configurable registration options should add its
// own options here and receive them during route registration.
type RegisterOptions struct {
	PolicyManagement *policymanagementuc.UseCase

	// FinancingPlan configures administrative Financing Plan routes. A nil use
	// case registers no routes.
	FinancingPlan *financingplanuc.UseCase

	// BusinessPartner configures administrative business partner routes. A nil
	// use case registers no partner routes.
	BusinessPartner *businesspartneruc.UseCase

	// BusinessPartnerMembership configures administrative business partner
	// membership routes. A nil use case registers no membership routes.
	BusinessPartnerMembership *businesspartnermembershipuc.UseCase

	// BusinessPartnerObligation configures the business partner obligation
	// list and repayment routes. A nil use case registers no obligation routes.
	BusinessPartnerObligation *businesspartnerobligationuc.UseCase

	// MerchantParticipation configures merchant participation request routes.
	// A nil use case registers no routes.
	MerchantParticipation *merchantparticipationuc.UseCase

	// MerchantEligibility configures merchant financing and purchase channel
	// eligibility routes. A nil use case registers no routes.
	MerchantEligibility *merchanteligibilityuc.UseCase

	// MerchantCommercialTerms configures distinct operator command routes.
	MerchantCommercialTerms *merchantcommercialtermsuc.UseCase

	// Agreement configures administrator, business partner, and agreement
	// template routes. A nil use case registers no agreement routes.
	Agreement *agreementuc.UseCase

	// MerchantAgreement configures the merchant-scoped agreement routes. A nil
	// value registers no merchant agreement routes.
	MerchantAgreement *agreementuc.MerchantAccess

	// DevelopmentMasterDrafts enables the development-only Master workflow.
	DevelopmentMasterDrafts      repo.MerchantOnboardingDraft
	DevelopmentPointAnnexSources agreementuc.PointAnnexDraftSources

	// DevelopmentOnboardingDrafts enables private V1 draft commands.
	DevelopmentOnboardingDrafts *merchantparticipationuc.OnboardingDrafts
	DevelopmentOnboardingPoints merchantparticipationrs.DevelopmentPointRepositories
	OnboardingWizardStatus      *merchantparticipationuc.OnboardingWizardReader
	AutoPointActivation         merchantparticipationrs.AutoPointActivation
	ApplicationCommands         merchantparticipationrs.ApplicationCommandOptions

	// MerchantSettlement configures the admin and merchant commission and
	// settlement plan read routes. A nil reader registers no routes.
	MerchantSettlement *merchantsettlementuc.Reader

	RepaymentBatchProviderCode string
	RepaymentBatchReturnURL    string
	// Health configures registration of the health resources.
	Health healthrs.RegisterOptions

	// Swagger configures registration of the Swagger UI resource.
	Swagger swaggerrs.RegisterOptions

	// CheckoutSession configures registration of merchant checkout-session resources.
	CheckoutSession checkoutsessionrs.RegisterOptions

	// Decision configures registration of checkout decision resources.
	Decision decisionrs.RegisterOptions

	// Contract configures registration of checkout contract resources.
	Contract contractrs.RegisterOptions

	// InstallmentPayment configures registration of installment payment resources.
	InstallmentPayment installmentpaymentrs.RegisterOptions

	// Merchant configures registration of merchant resources.
	Merchant merchantrs.RegisterOptions

	// MerchantTerminal configures registration of partner terminal credential resources.
	MerchantTerminal merchantterminalrs.RegisterOptions

	// MerchantPaymentLink configures registration of merchant payment-link resources.
	MerchantPaymentLink merchantpaymentlinkrs.RegisterOptions

	// PaymentLink configures public/customer payment-link checkout resources.
	PaymentLink paymentlinkrs.RegisterOptions

	// Customer configures registration of customer read query resources.
	Customer customerrs.RegisterOptions

	// CustomerCredit configures registration of customer credit resources.
	CustomerCredit customercreditrs.RegisterOptions
	// CreditAllocation configures administrative credit allocation routes.
	CreditAllocation        *creditallocationuc.UseCase
	CreditAllocationOptions creditallocationrs.RegisterOptions
}
