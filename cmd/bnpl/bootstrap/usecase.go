package bootstrap

import (
	"context"
	"fmt"
	"strings"

	"github.com/parstis/bnpl-backend/internal/buildprofile"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantonboardingdraftrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/observer"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	corelog "github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	checkoutcatalog "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/catalog"
	configuredcheckout "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections"
	collectionsv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v1"
	collectionsv2 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v2"
	collectionsv3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v3"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/customerfinancingfee"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	merchantprovisioningv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantprovisioning/v1"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	reminderv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/repaymentreminder/v1"
	"github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/shortlinkdestination"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartnermembershipuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartnerobligationuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartneruc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/collectionsuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/creditallocationuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/customeraccountuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/customercredituc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentreconciliationuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentresultuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financingplanuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/healthcheckuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/installmentlifecycleuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/installmentrepaymentuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantcommercialtermsuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchanteligibilityuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantpaymentlinkuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantreferenceuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantsettlementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantterminaluc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantuc"
	otpusecase "github.com/parstis/bnpl-backend/pkg/core/usecase/otp"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/outboxpublisheruc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/paymentattemptexpirationuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/paymentattemptreconciliationuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentbatchuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentreminderuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/sagaexecutoruc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/shortlinkuc"
)

// UseCases holds the application use cases assembled for App.
//
// Each field is a core use-case port wired with repositories, external clients,
// and infrastructure from this composition root. HTTP handlers and background
// jobs depend on these instances; they must not construct use cases themselves.
type UseCases struct {

	// OutboxPublisher publishes due outbox messages.
	OutboxPublisher *outboxpublisheruc.UseCase

	// Health serves liveness/readiness probes.
	Health *healthcheckuc.UseCase

	// Decision creates checkout financing decisions.
	Decision *decisionuc.UseCase

	// CheckoutSession coordinates merchant checkout handoffs and identity binding.
	CheckoutSession *checkoutsessionuc.UseCase

	// OTP issues and verifies reusable phone OTP challenges.
	OTP *otpusecase.UseCase

	// InstallmentLifecycle advances installment due/overdue state.
	InstallmentLifecycle *installmentlifecycleuc.UseCase

	// InstallmentRepayment starts customer installment repayment attempts.
	InstallmentRepayment *installmentrepaymentuc.UseCase

	// RepaymentBatch coordinates FC-v2 aggregate repayment and durable polls.
	RepaymentBatch *repaymentbatchuc.UseCase

	// FinancialCorePaymentResult applies inbound payment-result messages.
	FinancialCorePaymentResult *financialcorepaymentresultuc.UseCase

	// FinancialCorePaymentReconciliation applies inbound reconciliation results.
	FinancialCorePaymentReconciliation *financialcorepaymentreconciliationuc.UseCase

	// PaymentAttemptReconciliation schedules and processes attempt reconciliation.
	PaymentAttemptReconciliation *paymentattemptreconciliationuc.UseCase

	// PaymentAttemptExpiration expires local CreateCheckoutPayment windows.
	PaymentAttemptExpiration *paymentattemptexpirationuc.UseCase

	// SagaExecutor resumes durable Saga instances from the background job.
	SagaExecutor *sagaexecutoruc.UseCase

	// Contract creates, activates, and cancels BNPL contracts.
	Contract *contractuc.UseCase

	// MerchantReference materializes Merchant/Outlet projections from lifecycle.
	MerchantReference *merchantreferenceuc.UseCase

	// Merchant serves merchant-facing queries.
	Merchant *merchantuc.UseCase

	// MerchantTerminal authenticates external partner terminals and manages
	// their credentials.
	MerchantTerminal *merchantterminaluc.UseCase

	// MerchantPaymentLink manages merchant payment-link issuance and rotation.
	MerchantPaymentLink *merchantpaymentlinkuc.UseCase

	// CustomerAccount serves customer account views.
	CustomerAccount *customeraccountuc.UseCase

	// CustomerCredit assigns and summarizes customer credit limits.
	CustomerCredit *customercredituc.UseCase

	// CreditAllocation manages named and public credit allocation.
	CreditAllocation *creditallocationuc.UseCase
	// PolicyManagement owns published business policy administration.
	PolicyManagement *policymanagementuc.UseCase

	// FinancingPlan administers Financing Plans and their immutable versions.
	FinancingPlan *financingplanuc.UseCase

	// BusinessPartner validates and reads organizational credit sponsors.
	BusinessPartner *businesspartneruc.UseCase

	// BusinessPartnerMembership runs the organizational credit membership
	// lifecycle and credit scope transfers.
	BusinessPartnerMembership *businesspartnermembershipuc.UseCase

	// BusinessPartnerObligation lists and pays the obligations a business
	// partner historically stood behind.
	BusinessPartnerObligation *businesspartnerobligationuc.UseCase

	// MerchantParticipation runs the merchant participation request lifecycle.
	MerchantParticipation *merchantparticipationuc.UseCase

	// DevelopmentOnboardingDrafts drives private V1 progress in Development.
	DevelopmentOnboardingDrafts   *merchantparticipationuc.OnboardingDrafts
	DevelopmentPointAnnexPolicies agreementuc.PointAnnexPolicies

	// MerchantEligibility administers per-plan financing and per-channel
	// purchase channel eligibility of merchants.
	MerchantEligibility *merchanteligibilityuc.UseCase

	// MerchantCommercialTerms records independent operator proposals and reviews.
	MerchantCommercialTerms *merchantcommercialtermsuc.UseCase

	// Agreement manages agreement templates, generation, documents, and
	// signer acceptance.
	Agreement *agreementuc.UseCase

	// MerchantAgreement is the merchant-scoped view of Agreement.
	MerchantAgreement *agreementuc.MerchantAccess

	// ShortLink creates and resolves modular opaque URL short links.
	ShortLink *shortlinkuc.UseCase

	// RepaymentReminder dispatches repayment reminder SMS requests via outbox.
	RepaymentReminder *repaymentreminderuc.UseCase

	// Collections assesses default entry/recovery and credit-usage restrictions.
	Collections *collectionsuc.UseCase

	// MerchantSettlement assesses merchant commission and pays settlement.
	MerchantSettlement *merchantsettlementuc.UseCase

	// SettlementLifecycle is the shared official payout engine used by the
	// scheduled settlement worker. Position eligibility is always read from FC.
	SettlementLifecycle *merchantsettlementuc.SettlementLifecycle

	// MerchantSettlementReader serves read-only merchant commission and
	// settlement plan queries for the admin and merchant HTTP APIs.
	MerchantSettlementReader *merchantsettlementuc.Reader
}

// NewUseCases constructs the use cases required by App.
//
// Domain-owned Saga definitions are created here and injected both into the
// generic Saga executor and into the use cases that start them, so start-path
// and resume-path share one definition instance.
func (a *App) NewUseCases() (UseCases, error) {
	const op = "bootstrap.App.NewUseCases"

	outboxPublisherObserver, err := observer.NewOutboxPublisher(a.Infrastructure.Logger)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize outbox publisher observer: %w", op, err)
	}

	// OutboxPublisher consumes the already-constructed messaging.Publisher.
	outboxPublisherUseCase := a.Config.NewOutboxPublisherUseCase(
		a.Pool,
		a.Repos.Outbox,
		a.Infrastructure.Publisher,
		a.Infrastructure.Clock,
		a.Infrastructure.Logger,
		outboxPublisherObserver,
	)
	if err := outboxPublisherUseCase.Validate(); err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize outbox publisher use case: %w", op, err)
	}

	healthUseCase := a.Config.NewHealthUseCase(
		a.Infrastructure.LifecycleState,
		a.Infrastructure.DependencyChecker,
	)

	policyRegistry, err := dynamicpolicy.NewRegistry(
		merchantprovisioningv1.Family(),
		initialcreditlimit.Family(),
		reminderv1.Family(),
		configuredcheckout.Family(),
		collectionsv3.Family(),
		merchantcommission.Family(),
		customerfinancingfee.Family(),
		merchantsettlement.Family(),
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: build managed policy registry: %w", op, err)
	}

	policyManagement, err := policymanagementuc.New(
		a.Pool,
		a.Repos.ManagedPolicy,
		a.Repos.Decision,
		a.Infrastructure.Clock,
		policyRegistry,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: construct policy management: %w", op, err)
	}

	managedRuntime, err := policymanagementuc.NewRuntime(
		a.Repos.ManagedPolicy,
		policyRegistry,
		a.Infrastructure.Clock,
		a.Repos.CheckoutDecisionAllocation,
		a.Repos.FinancingPlan,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: construct managed runtime: %w", op, err)
	}

	checkoutPolicies, err := checkoutcatalog.NewRegistry()
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize checkout policy registry: %w", op, err)
	}

	// One immutable origination-capability instance for Decision, Contract,
	// CheckoutSession, and Phone Registry. Factories must not reconstruct it.
	jurisdictions, err := a.Config.NewJurisdictionCapabilities()
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize jurisdiction capabilities: %w", op, err)
	}

	// Both use cases share one stateless Adapter implementation of the required
	// Core legal-person locking/enrollment port.
	sharedCreditRepo := creditaccountrp.NewSharedCredit()

	collectionsBatchSize := a.Config.Usecases.Collections.BatchSize
	if collectionsBatchSize <= 0 {
		collectionsBatchSize = 100
	}

	collectionsLocation := a.Infrastructure.Clock.BusinessLocation()
	collectionsPolicies, err := collections.NewRegistry(
		collectionsv3.New(collectionsLocation),
		collectionsv1.New(),
		collectionsv2.New(collectionsLocation),
	)
	if err != nil {
		return UseCases{}, err
	}

	collectionsUseCase, err := collectionsuc.New(
		a.Pool,
		a.Repos.CustomerProfile,
		a.Repos.Installment,
		a.Repos.Decision,
		a.Repos.DefaultEpisode,
		a.Repos.CustomerRestriction,
		a.Repos.CollectionsCase,
		a.Repos.Outbox,
		a.Infrastructure.Clock,
		a.Infrastructure.DomainUUIDGenerator,
		a.Infrastructure.FingerprintHasher,
		a.Infrastructure.Metrics,
		a.Config.AuditEventsTopic(),
		collectionsBatchSize,
		collectionsPolicies,
		sharedCreditRepo,
		managedRuntime,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize collections use case: %w", op, err)
	}

	collectionsUseCase.WithAssessmentFailureObserver(func(ctx context.Context, customerID model.CustomerID, err error) {
		a.Infrastructure.Logger.With("customer_id", customerID.String(), "error", err.Error()).Error(corelog.Msg("collections customer assessment failed"))
	})

	// Agreement-backed guarantee capacity is required before organizational
	// checkout and limit grants. Construct it before the purchase usage guard.
	guaranteeValidator, err := agreementuc.NewGuaranteeValidator(
		a.Pool,
		a.Repos.Agreement,
		a.Repos.GuaranteeCreditAccount,
		a.Infrastructure.Clock,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: construct guarantee validator: %w", op, err)
	}

	ownerCapacityChecker, err := agreementuc.NewOwnerCapacityChecker(
		a.Repos.CreditOwner,
		a.Repos.BusinessPartnerMembership,
		guaranteeValidator,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: construct owner capacity checker: %w", op, err)
	}

	// The purchase gate enforces the credit scope (membership lifecycle) on
	// every new-credit path; the guard layers it in front of collections and
	// organizational guarantee capacity.
	purchaseGate, err := purchasegate.New(a.Repos.CreditOwner)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize purchase gate: %w", op, err)
	}

	usageGuard, err := purchasegate.NewGuard(
		purchaseGate,
		collectionsUseCase,
		a.Repos.CreditOwner,
		a.Repos.CustomerProfile,
		ownerCapacityChecker,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize purchase usage guard: %w", op, err)
	}

	decisionObserver, err := observer.NewDecision(a.Infrastructure.Logger)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize decision observer: %w", op, err)
	}

	admissionReference, err := merchant.NewTrackingReference(
		a.External.MerchantReferenceClient,
		a.Pool,
		a.Repos.MerchantReferenceVersions,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: construct tracking reference: %w", op, err)
	}

	finalMerchantAdmission, err := merchantadmission.New(
		a.Repos.MerchantProfile,
		a.Repos.MerchantOutlet,
		a.Repos.FinancingPlan,
		a.Repos.MerchantFinancingEligibility,
		a.Repos.MerchantPurchaseChannelEligibility,
		a.Repos.Agreement,
		a.Repos.MerchantReferenceVersions,
		admissionReference,
		a.Infrastructure.Clock,
		managedRuntime,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: configure final merchant admission: %w", op, err)
	}

	paymentLinkAdmission, err := merchantadmission.NewPaymentLinkGuard(
		a.Repos.MerchantPaymentLink,
		a.Repos.MerchantOutlet,
		a.Repos.MerchantReferenceVersions,
		admissionReference,
		a.Infrastructure.Clock,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: configure payment link admission: %w", op, err)
	}

	merchantSettlementUseCase, err := a.Config.NewMerchantSettlementUseCase(
		a.Pool,
		a.Repos.MerchantCommission,
		a.Repos.MerchantSettlementPlan,
		a.Repos.MerchantSettlementInstallment,
		a.Repos.MerchantSettlementAdjustment,
		a.Repos.Contract,
		a.Repos.MerchantProfile,
		a.Repos.CheckoutDecisionAllocation,
		a.Repos.Agreement,
		managedRuntime,
		managedRuntime,
		managedRuntime,
		a.External.MerchantSettlementClient,
		a.Infrastructure.Clock,
		a.Infrastructure.Logger,
		a.Infrastructure.IdentifierGenerator,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: construct merchant settlement use case: %w", op, err)
	}

	var settlementLifecycle *merchantsettlementuc.SettlementLifecycle
	settlementCode := a.Config.External.FinancialCore.SettlementProviderCode
	// The development fake has an explicit local success scenario. Never
	// use this synthetic code or the checkout provider for a real FC.
	if settlementCode == "" && a.Config.External.FinancialCore.Provider == "fake" {
		settlementCode = "bnpl-local-settlement-success"
	}
	if code := settlementCode; code != "" {
		client, ok := a.External.CheckoutPaymentClient.(extmerchantsettlement.BusinessSettlementClient)
		if !ok {
			return UseCases{}, fmt.Errorf("%s: configured settlement provider requires the official Financial Core client", op)
		}

		settlementLifecycle, err = merchantsettlementuc.NewSettlementLifecycle(
			a.Pool,
			commandreceiptrp.New(),
			financialcommandexecutionrp.New(),
			a.Infrastructure.Clock,
			client,
			code,
		)
		if err != nil {
			return UseCases{}, fmt.Errorf("%s: configure shared settlement: %w", op, err)
		}
	}

	decisionUseCase, err := a.Config.NewDecisionUseCase(
		a.Pool,
		a.Repos.Decision,
		a.Repos.CustomerProfile,
		a.Repos.CreditAccount,
		a.Repos.MerchantProfile,
		a.Repos.MerchantOutlet,
		a.Repos.MerchantFinancingEligibility,
		a.Repos.MerchantPurchaseChannelEligibility,
		a.Repos.FinancingPlan,
		a.Repos.Agreement,
		a.Repos.CheckoutDecisionAllocation,
		a.Repos.Installment,
		a.Repos.InstallmentCharge,
		a.Repos.Outbox,
		a.Infrastructure.Clock,
		a.Infrastructure.FingerprintHasher,
		checkoutPolicies,
		a.Infrastructure.IdentifierGenerator,
		jurisdictions,
		a.Infrastructure.Metrics,
		usageGuard,
		admissionReference,
		a.Repos.MerchantReferenceVersions,
		decisionObserver,
		managedRuntime,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize decision use case: %w", op, err)
	}

	installmentLifecycleObserver, err := observer.NewInstallmentLifecycle(a.Infrastructure.Logger)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize installment lifecycle observer: %w", op, err)
	}

	installmentLifecycleUseCase, err := a.Config.NewInstallmentLifecycleUseCase(
		a.Pool,
		a.Repos.Installment,
		a.Repos.InstallmentCharge,
		a.Repos.Outbox,
		a.Infrastructure.Clock,
		a.Infrastructure.IdentifierGenerator,
		a.Infrastructure.Metrics,
		installmentLifecycleObserver,
		managedRuntime,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize installment lifecycle use case: %w", op, err)
	}

	installmentRepaymentObserver, err := observer.NewInstallmentRepayment(a.Infrastructure.Logger)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize installment repayment observer: %w", op, err)
	}

	installmentRepaymentUseCase, err := a.Config.NewInstallmentRepaymentUseCase(
		a.Pool,
		a.Repos.CustomerProfile,
		a.Repos.MerchantProfile,
		a.Repos.Contract,
		a.Repos.Installment,
		a.Repos.InstallmentCharge,
		a.Repos.PaymentAttempt,
		a.Repos.Outbox,
		a.Repos.BusinessPartnerObligation,
		a.Repos.PaymentAttemptPayer,
		a.External.CheckoutPaymentClient,
		a.Infrastructure.Clock,
		a.Infrastructure.Logger,
		a.Infrastructure.IdentifierGenerator,
		installmentRepaymentObserver,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize installment repayment use case: %w", op, err)
	}

	// Saga definitions are owned by their domains and collected here into one
	// registry for the generic durable executor.
	//
	// To add a new Saga:
	//  1. Add Domain.newXxxSagaDefinition(...) (or Config.NewXxxSagaDefinition)
	//     that returns saga.Definition.
	//  2. Construct that definition in this composition root.
	//  3. Pass it to Config.NewSagaExecutorUseCase together with the existing
	//     definitions so the background executor can resume it.
	//  4. If a use case starts that Saga, inject the same definition instance
	//     plus repo.Saga and saga.Executor into that use case.
	// Do not teach NewSagaExecutorUseCase about domain-specific dependencies.
	cancellationSagaDefinition, err := a.Config.NewContractCancellationSagaDefinition(
		a.Pool,
		a.Repos.Contract,
		a.Repos.CreditAccount,
		a.External.ContractCancellationClient,
		a.Infrastructure.Clock,
		merchantSettlementUseCase,
		a.Repos.CustomerProfile,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize contract cancellation saga definition: %w", op, err)
	}

	// Temporary executor covers cancellation until the confirmation definition
	// is constructed (it depends on contractUC). Both definitions share the
	// final registry used by background jobs and checkout Confirm.
	cancellationOnlyExecutor, err := a.Config.NewSagaExecutorUseCase(
		a.Pool,
		a.Repos.Saga,
		a.Infrastructure.Clock,
		cancellationSagaDefinition,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize cancellation saga executor: %w", op, err)
	}

	contractObserver, err := observer.NewContract(a.Infrastructure.Logger)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize contract observer: %w", op, err)
	}

	hostedExpiry := contractuc.NewHostedCheckoutExpiryLink()
	contractUseCase, err := a.Config.NewContractUseCase(
		a.Pool,
		a.Repos.CustomerProfile,
		a.External.CustomerResolver,
		a.Repos.MerchantProfile,
		a.Repos.CreditAccount,
		a.Repos.Decision,
		a.Repos.Contract,
		a.Repos.CheckoutDecisionAllocation,
		checkoutPolicies,
		a.Repos.Installment,
		a.Repos.InstallmentCharge,
		a.Repos.PaymentAttempt,
		a.External.CheckoutPaymentClient,
		a.External.ContractCancellationClient,
		a.Repos.Outbox,
		a.Repos.CheckoutSession,
		a.Infrastructure.Clock,
		a.Infrastructure.IdentifierGenerator,
		a.Repos.Saga,
		cancellationOnlyExecutor,
		cancellationSagaDefinition,
		jurisdictions,
		a.Infrastructure.Logger,
		a.Infrastructure.Metrics,
		usageGuard,
		contractObserver,
		managedRuntime,
		finalMerchantAdmission,
		paymentLinkAdmission,
		merchantSettlementUseCase,
		hostedExpiry,
		financialcommandexecutionrp.New(),
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize contract use case: %w", op, err)
	}

	customerPhoneBox, err := a.Config.Usecases.CheckoutSession.NewCustomerPhoneBox()
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize customer phone box: %w", op, err)
	}

	confirmationSagaDefinition, err := a.Config.NewCheckoutConfirmationSagaDefinition(
		a.Pool,
		a.Repos.CheckoutSession,
		a.Repos.MerchantProfile,
		a.Repos.CustomerProfile,
		a.Repos.Contract,
		a.Repos.PaymentAttempt,
		a.Repos.Saga,
		contractUseCase,
		a.Repos.Outbox,
		a.Infrastructure.IdentifierGenerator,
		a.Infrastructure.Clock,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize checkout confirmation saga definition: %w", op, err)
	}

	sagaExecutorUseCase, err := a.Config.NewSagaExecutorUseCase(
		a.Pool,
		a.Repos.Saga,
		a.Infrastructure.Clock,
		cancellationSagaDefinition,
		confirmationSagaDefinition,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize saga executor use case: %w", op, err)
	}

	otpObserver, err := observer.NewOTP(a.Infrastructure.Logger)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize otp observer: %w", op, err)
	}

	otpUseCase, err := a.Config.NewOTPUseCase(
		a.Pool,
		a.Repos.OTP,
		a.External.NotificationSubmitter,
		a.Infrastructure.Clock,
		otpObserver,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize otp use case: %w", op, err)
	}

	checkoutSessionObserver, err := observer.NewCheckoutSession(a.Infrastructure.Logger)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize checkout session observer: %w", op, err)
	}

	checkoutSessionUseCase, err := a.Config.NewCheckoutSessionUseCase(
		a.Pool,
		a.Repos.CheckoutSession,
		a.Repos.MerchantProfile,
		a.Repos.MerchantOutlet,
		a.Repos.CustomerProfile,
		a.Repos.CreditAccount,
		a.Repos.Contract,
		a.Repos.PaymentAttempt,
		a.Repos.Installment,
		a.Repos.InstallmentCharge,
		a.Repos.Decision,
		a.Repos.CheckoutDecisionAllocation,
		checkoutPolicies,
		managedRuntime,
		decisionUseCase,
		contractUseCase,
		a.Repos.Outbox,
		a.Infrastructure.IdentifierGenerator,
		customerPhoneBox,
		a.Infrastructure.Clock,
		a.External.CustomerResolver,
		a.External.CustomerResolver,
		jurisdictions,
		otpUseCase,
		admissionReference,
		a.Repos.MerchantReferenceVersions,
		paymentLinkAdmission,
		a.Repos.Saga,
		sagaExecutorUseCase,
		confirmationSagaDefinition,
		purchaseGate,
		checkoutSessionObserver,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize checkout session use case: %w", op, err)
	}

	// Contract expiry and hosted checkout cleanup share one transaction.
	// Complete the one-shot composition link before publishing either use case.
	err = hostedExpiry.Bind(checkoutSessionUseCase)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: bind hosted checkout expiry: %w", op, err)
	}

	err = hostedExpiry.Validate()
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: validate hosted checkout expiry: %w", op, err)
	}

	paymentResultObserver, err := observer.NewFinancialCorePaymentResult(a.Infrastructure.Logger)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize financial core payment result observer: %w", op, err)
	}

	financialCorePaymentResultUseCase, err := a.Config.NewFinancialCorePaymentResultUseCase(
		a.Pool,
		contractUseCase,
		checkoutSessionUseCase,
		a.External.CheckoutPaymentClient,
		a.Repos.Inbox,
		a.Repos.Outbox,
		a.Repos.PaymentAttempt,
		a.Repos.Contract,
		a.Repos.Installment,
		a.Repos.InstallmentCharge,
		a.Repos.CreditAccount,
		a.Infrastructure.IdentifierGenerator,
		a.Infrastructure.FingerprintHasher,
		a.Infrastructure.Clock,
		a.Infrastructure.Metrics,
		paymentResultObserver,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize financial core payment result use case: %w", op, err)
	}

	financialCorePaymentResultUseCase.WithCollectionsCoordination(a.Repos.CustomerProfile, func(ctx context.Context, id model.CustomerID) error {
		_, err := collectionsUseCase.AssessCustomer(ctx, id)
		return err
	})
	if err = financialCorePaymentResultUseCase.ValidateCollectionsCoordination(); err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize financial core payment collections coordination: %w", op, err)
	}

	paymentReconciliationObserver, err := observer.NewFinancialCorePaymentReconciliation(a.Infrastructure.Logger)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize financial core payment reconciliation observer: %w", op, err)
	}

	financialCorePaymentReconciliationUseCase, err := a.Config.NewFinancialCorePaymentReconciliationUseCase(
		a.Pool,
		financialCorePaymentResultUseCase,
		a.Repos.Inbox,
		a.Repos.Outbox,
		a.Repos.PaymentAttempt,
		a.Repos.Contract,
		a.Repos.Installment,
		a.Repos.InstallmentCharge,
		a.Repos.CreditAccount,
		a.Infrastructure.FingerprintHasher,
		a.Infrastructure.IdentifierGenerator,
		a.Infrastructure.Clock,
		a.Infrastructure.Logger,
		paymentReconciliationObserver,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize financial core payment reconciliation use case: %w", op, err)
	}

	paymentAttemptReconciliationObserver, err := observer.NewPaymentAttemptReconciliation(a.Infrastructure.Logger)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize payment attempt reconciliation observer: %w", op, err)
	}

	paymentAttemptReconciliationUseCase, err := a.Config.NewPaymentAttemptReconciliationUseCase(
		a.Pool,
		a.Repos.PaymentAttempt,
		a.Repos.Contract,
		a.Repos.Outbox,
		a.Infrastructure.IdentifierGenerator,
		financialCorePaymentResultUseCase,
		a.Infrastructure.Clock,
		paymentAttemptReconciliationObserver,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize payment attempt reconciliation use case: %w", op, err)
	}

	paymentAttemptExpirationObserver, err := observer.NewPaymentAttemptExpiration(a.Infrastructure.Logger)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize payment attempt expiration observer: %w", op, err)
	}

	paymentAttemptExpirationUseCase, err := a.Config.NewPaymentAttemptExpirationUseCase(
		a.Pool,
		a.Repos.PaymentAttempt,
		a.Repos.Outbox,
		a.Infrastructure.IdentifierGenerator,
		a.Infrastructure.Clock,
		paymentAttemptExpirationObserver,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize payment attempt expiration use case: %w", op, err)
	}

	customerCreditObserver, err := observer.NewCustomerCredit(a.Infrastructure.Logger)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize customer credit observer: %w", op, err)
	}

	customerCreditUseCase, err := a.Config.NewCustomerCreditUseCase(
		a.Pool,
		a.Repos.CustomerProfile,
		a.Repos.CreditAccount,
		a.Repos.Decision,
		a.Repos.CustomerRestriction,
		a.Repos.Installment,
		a.Repos.DefaultEpisode,
		a.Repos.Outbox,
		a.Infrastructure.Clock,
		a.Infrastructure.FingerprintHasher,
		a.External.CreditAssessmentClient,
		a.External.CustomerResolver,
		a.Infrastructure.IdentifierGenerator,
		collectionsPolicies.Current,
		customerCreditObserver,
		sharedCreditRepo,
		a.Repos.CreditAllocation,
		a.Infrastructure.Logger,
		purchaseGate,
		ownerCapacityChecker,
		a.Repos.CreditOwner,
		managedRuntime,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize customer credit use case: %w", op, err)
	}

	creditAllocationUseCase, err := creditallocationuc.New(
		a.Pool,
		a.Repos.CreditAllocation,
		a.Infrastructure.Clock,
		a.Repos.Outbox,
		a.Infrastructure.IdentifierGenerator,
		a.Config.AuditEventsTopic(),
		a.Config.Usecases.CreditAllocation.EffectiveMaxItems(),
		commandreceiptrp.New(),
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize credit allocation: %w", op, err)
	}

	merchantUseCase := merchantuc.New(
		a.Pool,
		a.Repos.MerchantProfile,
		a.Repos.MerchantOutlet,
		a.Repos.Contract,
	)
	if err = merchantUseCase.Validate(); err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize merchant use case: %w", op, err)
	}

	merchantTerminalHasher, err := a.Config.NewMerchantTerminalHasher()
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize merchant terminal hasher: %w", op, err)
	}

	merchantTerminalSecretBox, err := a.Config.NewMerchantTerminalSecretBox()
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize merchant terminal secret box: %w", op, err)
	}

	merchantTerminalUseCase, err := a.Config.NewMerchantTerminalUseCase(
		a.Pool,
		a.Repos.MerchantProfile,
		a.Repos.MerchantOutlet,
		a.Repos.MerchantPurchaseChannelEligibility,
		a.Repos.MerchantTerminal,
		admissionReference,
		a.Repos.MerchantReferenceVersions,
		merchantTerminalHasher,
		merchantTerminalSecretBox,
		a.Infrastructure.Clock,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize merchant terminal use case: %w", op, err)
	}

	merchantPaymentLinkUseCase, err := a.Config.NewMerchantPaymentLinkUseCase(
		a.Pool,
		a.Repos.MerchantProfile,
		a.Repos.MerchantOutlet,
		a.Repos.MerchantReferenceVersions,
		a.Repos.MerchantPaymentLink,
		admissionReference,
		a.Infrastructure.Clock,
		a.Infrastructure.Cache,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize merchant payment link use case: %w", op, err)
	}

	customerAccountUseCase, err := customeraccountuc.New(
		a.Pool,
		a.Repos.CustomerProfile,
		a.Repos.Contract,
		a.Repos.Installment,
		a.Repos.InstallmentCharge,
		a.Repos.PaymentAttempt,
		a.Infrastructure.Clock,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize customer account use case: %w", op, err)
	}

	destinationPolicy, err := shortlinkdestination.New(
		nonEmptyHosts(a.Config.Usecases.ShortLink.AllowedDestinationHosts),
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize short link destination policy: %w", op, err)
	}

	shortLinkUseCase, err := shortlinkuc.New(
		a.Pool,
		a.Repos.ShortLink,
		destinationPolicy,
		a.Infrastructure.Clock,
		a.Infrastructure.DomainUUIDGenerator,
		a.Infrastructure.Metrics,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize short link use case: %w", op, err)
	}

	repaymentBatchSize := a.Config.Usecases.RepaymentReminder.BatchSize
	if repaymentBatchSize <= 0 {
		repaymentBatchSize = 200
	}

	publicHost := strings.TrimSpace(a.Config.Usecases.ShortLink.PublicHost)
	repaymentDestination := strings.TrimSpace(a.Config.Usecases.ShortLink.RepaymentDestinationURL)

	notificationTopic := a.Config.Infrastructure.Messaging.Kafka.Topics.NotificationCommands
	if notificationTopic == "" {
		notificationTopic = "notification.commands.v1"
	}

	repaymentReminderUseCase, err := repaymentreminderuc.New(
		a.Pool,
		a.Repos.Installment,
		a.Repos.Contract,
		a.Repos.RepaymentReminder,
		a.Repos.PaymentAttempt,
		a.Repos.Decision,
		checkoutPolicies,
		a.Repos.Outbox,
		shortLinkUseCase,
		a.Infrastructure.Clock,
		a.Infrastructure.DomainUUIDGenerator,
		a.Infrastructure.Metrics,
		notificationTopic,
		publicHost,
		repaymentDestination,
		repaymentBatchSize,
		managedRuntime,
		collectionsUseCase,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize repayment reminder use case: %w", op, err)
	}

	postedApplier, err := repaymentbatchuc.NewDefaultPostedApplier(
		a.Repos.CustomerProfile,
		a.Repos.Contract,
		a.Repos.Installment,
		a.Repos.InstallmentCharge,
		a.Repos.CreditAccount,
		a.Repos.PaymentAttempt,
		a.Repos.RepaymentBatch,
		a.Infrastructure.DomainUUIDGenerator,
		a.Infrastructure.Clock,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize batch posted applier: %w", op, err)
	}

	repaymentBatchUseCase, err := repaymentbatchuc.New(
		a.Pool,
		a.Repos.RepaymentBatch,
		a.External.CollectionPaymentClient,
		a.Repos.CustomerProfile,
		a.Repos.Installment,
		a.Repos.Contract,
		a.Repos.CreditAccount,
		a.Repos.MerchantProfile,
		a.Repos.InstallmentCharge,
		a.Infrastructure.DomainUUIDGenerator,
		postedApplier,
		a.Infrastructure.Clock,
		func(ctx context.Context, id model.CustomerID) error {
			_, err := collectionsUseCase.AssessCustomer(ctx, id)
			return err
		},
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize repayment batch use case: %w", op, err)
	}

	// TODO(FC_REPAYMENT_BATCH): Wire the authoritative Financial Core financial instructions resolver.
	// FinancialInstructionsResolver remains unset (fail-closed ServiceUnavailable).
	//
	// Evidence from FC CollectionPayment PrepareCollectionPaymentRequest:
	// each item requires CollectionFundingShare (funding_share_id,
	// financial_relationship_id, funder) and CollectionComponent allocations
	// with distribution_rule_reference/version plus recognition_reference for
	// RECEIVABLE_RECOVERY. BNPL durably stores only
	// contracts.financial_merchant_entitlement_id (RecordMerchantEntitlement).
	// Merchant entitlement RPCs do not return funding shares, recognition
	// references, or distribution rules. Single-installment repayment uses
	// PrepareCollectionObligation (ExistingReceivable + entitlement id) and
	// does not supply those CollectionPayment fields either.
	//
	// Do not invent funding-share IDs, recognition references, or distribution
	// rules from merchant entitlement presence alone. Wire
	// WithFinancialInstructionsResolver only after FC publishes an
	// authoritative BNPL-facing provisioning contract that returns those
	// fields for an existing entitlement.

	financingPlanUseCase, err := financingplanuc.New(a.Pool, a.Repos.FinancingPlan, a.Infrastructure.Clock, commandreceiptrp.New())
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: construct financing plan use case: %w", op, err)
	}

	runtimeEnvironment, err := a.Config.Runtime.ParsedEnvironment()
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: parse runtime environment: %w", op, err)
	}

	agreementPDFRenderer, err := newAgreementPDFRenderer(
		a.Config,
		a.Infrastructure.CircuitBreaker,
		a.Infrastructure.Logger,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: initialize agreement pdf renderer: %w", op, err)
	}

	generationSource, err := agreementuc.NewAuthoritativeGenerationSource(
		a.Pool,
		a.Repos.MerchantProfile,
		a.Repos.MerchantReferenceVersions,
		a.Repos.BusinessPartner,
		a.Repos.FinancingPlan,
		admissionReference,
		a.External.MerchantLegalReferenceClient,
		a.External.IdentityOrganizationClient,
		managedRuntime,
		a.Config.Usecases.AgreementIssuer.PartyFacts(),
		a.Infrastructure.Clock,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: construct agreement generation source: %w", op, err)
	}

	// agreementuc.New rejects a disabled object store in production, so
	// agreement documents can never be generated without durable storage.
	agreementUseCase, err := agreementuc.New(
		a.Pool,
		a.Repos.Agreement,
		a.Repos.GuaranteeCreditAccount,
		a.Repos.SigningAuthority,
		a.Repos.Decision,
		a.Infrastructure.ObjectStorage,
		agreementPDFRenderer,
		a.Infrastructure.DomainUUIDGenerator,
		a.Infrastructure.FingerprintHasher,
		a.Infrastructure.Clock,
		runtimeEnvironment,
		a.Repos.MerchantProfile,
		commandreceiptrp.New(),
		generationSource,
		admissionReference,
		a.Repos.MerchantReferenceVersions,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: construct agreement use case: %w", op, err)
	}

	merchantAgreementAccess, err := agreementuc.NewMerchantAccess(
		agreementUseCase,
		a.Pool,
		a.Repos.MerchantProfile,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: construct merchant agreement access: %w", op, err)
	}

	// Activation and credit scope transfer require an effective, fully
	// accepted guarantee Agreement with remaining capacity.
	businessPartnerUseCase, err := businesspartneruc.New(
		a.Pool,
		a.Repos.BusinessPartner,
		a.External.IdentityOrganizationClient,
		guaranteeValidator,
		a.Infrastructure.Clock,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: construct business partner use case: %w", op, err)
	}

	businessPartnerMembershipUseCase, err := businesspartnermembershipuc.New(
		a.Pool,
		a.Repos.BusinessPartner,
		a.Repos.BusinessPartnerMembership,
		a.Repos.CreditOwner,
		a.Repos.Decision,
		businessPartnerUseCase,
		commandreceiptrp.New(),
		a.Infrastructure.Clock,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: construct business partner membership use case: %w", op, err)
	}

	// The partner is the payer; operator authority comes from approved
	// signing authorities, and payment reuses installment repayment.
	businessPartnerObligationUseCase, err := businesspartnerobligationuc.New(
		a.Pool,
		a.Repos.BusinessPartner,
		a.Repos.BusinessPartnerObligation,
		a.Repos.Installment,
		a.Repos.InstallmentCharge,
		a.Repos.SigningAuthority,
		installmentRepaymentUseCase,
		a.Infrastructure.Clock,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: construct business partner obligation use case: %w", op, err)
	}

	merchantSettlementReader, err := merchantsettlementuc.NewReader(
		a.Pool,
		a.Repos.MerchantCommission,
		a.Repos.MerchantSettlementPlan,
		a.Repos.MerchantSettlementInstallment,
		a.Repos.MerchantSettlementAdjustment,
		a.Repos.Contract,
		a.Repos.MerchantProfile,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: construct merchant settlement reader: %w", op, err)
	}

	merchantReferenceUseCase, err := merchantreferenceuc.New(
		a.Pool,
		a.Repos.Inbox,
		a.Repos.MerchantProfile,
		a.Repos.MerchantOutlet,
		a.External.MerchantReferenceClient,
		a.Repos.MerchantReferenceVersions,
		a.Infrastructure.Clock,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: construct merchant reference use case: %w", op, err)
	}

	merchantParticipationUseCase, err := merchantparticipationuc.New(
		a.Pool,
		a.Repos.MerchantParticipationRequest,
		a.Repos.MerchantProfile,
		a.Repos.Decision,
		a.Repos.Outbox,
		a.External.MerchantReferenceClient,
		a.Infrastructure.FingerprintHasher,
		a.Infrastructure.DomainUUIDGenerator,
		a.Infrastructure.Clock,
		"",
		commandreceiptrp.New(),
		a.Repos.MerchantReferenceVersions,
		a.Repos.ManagedPolicy,
		a.Repos.Agreement,
		merchantprofilerp.New(),
		merchantparticipationuc.StatusRepositories{
			Outlets:   a.Repos.MerchantOutlet,
			Financing: a.Repos.MerchantFinancingEligibility,
			Channels:  a.Repos.MerchantPurchaseChannelEligibility,
			Plans:     a.Repos.FinancingPlan,
		},
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: construct merchant participation use case: %w", op, err)
	}

	merchantEligibilityUseCase, err := merchanteligibilityuc.New(
		a.Pool,
		a.Repos.MerchantProfile,
		a.Repos.FinancingPlan,
		a.Repos.MerchantFinancingEligibility,
		a.Repos.MerchantPurchaseChannelEligibility,
		a.Repos.Decision,
		a.Infrastructure.FingerprintHasher,
		a.Infrastructure.Clock,
		a.Repos.Agreement,
		commandreceiptrp.New(),
		a.Repos.ManagedPolicy,
		a.Repos.MerchantReferenceVersions,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: construct merchant eligibility use case: %w", op, err)
	}

	merchantCommercialTerms, err := merchantcommercialtermsuc.New(
		a.Pool,
		a.Repos.MerchantProfile,
		a.Repos.MerchantCommercialTerms,
		a.Repos.Agreement,
		a.Repos.MerchantPurchaseChannelEligibility,
		a.Repos.Decision,
		a.Repos.ManagedPolicy,
		commandreceiptrp.New(),
		a.Repos.FinancingPlan,
		a.Repos.MerchantFinancingEligibility,
		a.Repos.MerchantReferenceVersions,
		managedRuntime,
		a.Infrastructure.Clock,
	)
	if err != nil {
		return UseCases{}, fmt.Errorf("%s: construct merchant commercial terms use case: %w", op, err)
	}

	var onboardingDrafts *merchantparticipationuc.OnboardingDrafts
	if buildprofile.IsDevelopment() {
		reference, ok := a.External.MerchantReferenceClient.(merchantparticipationuc.OnboardingReference)
		if !ok {
			return UseCases{}, fmt.Errorf("%s: Merchant adapter lacks the onboarding reference contract", op)
		}

		onboardingDrafts, err = merchantparticipationuc.NewOnboardingDrafts(
			a.Pool,
			merchantonboardingdraftrp.New(),
			merchantprofilerp.New(),
			commandreceiptrp.New(),
			a.Infrastructure.Clock,
			reference,
		)
		if err != nil {
			return UseCases{}, fmt.Errorf("%s: construct development onboarding drafts: %w", op, err)
		}
	}

	return UseCases{
		OutboxPublisher:                    outboxPublisherUseCase,
		Health:                             healthUseCase,
		Decision:                           decisionUseCase,
		CheckoutSession:                    checkoutSessionUseCase,
		OTP:                                otpUseCase,
		InstallmentLifecycle:               installmentLifecycleUseCase,
		InstallmentRepayment:               installmentRepaymentUseCase,
		RepaymentBatch:                     repaymentBatchUseCase,
		FinancialCorePaymentResult:         financialCorePaymentResultUseCase,
		FinancialCorePaymentReconciliation: financialCorePaymentReconciliationUseCase,
		PaymentAttemptReconciliation:       paymentAttemptReconciliationUseCase,
		PaymentAttemptExpiration:           paymentAttemptExpirationUseCase,
		SagaExecutor:                       sagaExecutorUseCase,
		Contract:                           contractUseCase,
		Merchant:                           merchantUseCase,
		MerchantReference:                  merchantReferenceUseCase,
		MerchantTerminal:                   merchantTerminalUseCase,
		MerchantPaymentLink:                merchantPaymentLinkUseCase,
		CustomerAccount:                    customerAccountUseCase,
		CustomerCredit:                     customerCreditUseCase,
		CreditAllocation:                   creditAllocationUseCase,
		PolicyManagement:                   policyManagement,
		FinancingPlan:                      financingPlanUseCase,
		BusinessPartner:                    businessPartnerUseCase,
		BusinessPartnerMembership:          businessPartnerMembershipUseCase,
		BusinessPartnerObligation:          businessPartnerObligationUseCase,
		MerchantParticipation:              merchantParticipationUseCase,
		DevelopmentOnboardingDrafts:        onboardingDrafts,
		DevelopmentPointAnnexPolicies:      managedRuntime,
		MerchantEligibility:                merchantEligibilityUseCase,
		MerchantCommercialTerms:            merchantCommercialTerms,
		Agreement:                          agreementUseCase,
		MerchantAgreement:                  merchantAgreementAccess,
		ShortLink:                          shortLinkUseCase,
		RepaymentReminder:                  repaymentReminderUseCase,
		Collections:                        collectionsUseCase,
		MerchantSettlement:                 merchantSettlementUseCase,
		SettlementLifecycle:                settlementLifecycle,
		MerchantSettlementReader:           merchantSettlementReader,
	}, nil
}

func nonEmptyHosts(hosts []string) []string {
	out := make([]string, 0, len(hosts))
	for _, host := range hosts {
		if trimmed := strings.TrimSpace(host); trimmed != "" {
			out = append(out, trimmed)
		}
	}

	return out
}
