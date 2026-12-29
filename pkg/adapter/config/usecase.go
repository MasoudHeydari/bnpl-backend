package config

import (
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections"

	corephonenumber "github.com/parstis/bnpl-backend/pkg/core/canonicalizer/phonenumber"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/domaincapability"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extcontractcancellation "github.com/parstis/bnpl-backend/pkg/core/external/contractcancellation"
	extcreditassessment "github.com/parstis/bnpl-backend/pkg/core/external/creditassessment"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	extnotification "github.com/parstis/bnpl-backend/pkg/core/external/notification"
	"github.com/parstis/bnpl-backend/pkg/core/fingerprint"
	corehealth "github.com/parstis/bnpl-backend/pkg/core/health"
	"github.com/parstis/bnpl-backend/pkg/core/identifier"
	"github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	coremetrics "github.com/parstis/bnpl-backend/pkg/core/metrics"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	otppolicy "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/otp"
	returndestination "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/returndestination"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/saga"
	"github.com/parstis/bnpl-backend/pkg/core/secretbox"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/customercredituc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentreconciliationuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentresultuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/healthcheckuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/installmentlifecycleuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/installmentrepaymentuc"
	otpusecase "github.com/parstis/bnpl-backend/pkg/core/usecase/otp"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/outboxpublisheruc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/paymentattemptexpirationuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/paymentattemptreconciliationuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// Usecases groups configuration sections used to build application-layer
// use cases.
type Usecases struct {
	// AgreementIssuer supplies deployment-controlled agreement identity.
	AgreementIssuer AgreementIssuer `yaml:"agreement_issuer"`

	// CreditAllocation bounds administrative eligibility imports.
	CreditAllocation CreditAllocation `yaml:"credit_allocation"`

	// OutboxPublisher configures outbox publishing use case settings.
	OutboxPublisher OutboxPublisher `yaml:"outbox_publisher"`

	// Health configures Kubernetes-compatible health probe settings.
	Health Health `yaml:"health"`

	// Decision configures the checkout decision use case.
	Decision Decision `yaml:"decision"`

	// CheckoutSession configures merchant checkout handoff lifetime and hosted URL.
	CheckoutSession CheckoutSession `yaml:"checkout_session"`

	// Installment configures installment lifecycle and repayment settings.
	Installment Installment `yaml:"installment"`

	// Contract configures the checkout contract use case.
	Contract Contract `yaml:"contract"`

	// CustomerCredit configures the customer credit use case.
	CustomerCredit CustomerCredit `yaml:"customer_credit_limit"`

	// PaymentAttemptReconciliation configures the payment attempt reconciliation job.
	PaymentAttemptReconciliation PaymentAttemptReconciliation `yaml:"payment_attempt_reconciliation"`

	// PaymentAttemptExpiration configures local session-creation expiration cleanup.
	PaymentAttemptExpiration PaymentAttemptExpiration `yaml:"payment_attempt_expiration"`

	// FinancialCorePaymentReconciliation configures inbound reconciliation result processing.
	FinancialCorePaymentReconciliation FinancialCorePaymentReconciliation `yaml:"financial_core_payment_reconciliation"`

	// MerchantTerminal configures external partner terminal authentication.
	MerchantTerminal MerchantTerminal `yaml:"merchant_terminal"`

	// MerchantPaymentLink configures merchant payment-link issuance and rotation.
	MerchantPaymentLink MerchantPaymentLink `yaml:"merchant_payment_link"`

	// Sagas centralizes durable Saga executor and domain-saga behavioral settings.
	Sagas Sagas `yaml:"sagas"`

	// ShortLink configures the modular URL shortener.
	ShortLink ShortLink `yaml:"short_link"`

	// RepaymentReminder configures repayment reminder dispatch.
	RepaymentReminder RepaymentReminder `yaml:"repayment_reminder"`

	// Collections configures collections default assessment.
	Collections Collections `yaml:"collections"`

	// MerchantSettlement configures commission assessment, the Financial Core
	// fee gate, and the settlement worker.
	MerchantSettlement MerchantSettlement `yaml:"merchant_settlement"`
}

// ShortLink configures the modular URL shortener use case and public redirects.
type ShortLink struct {
	// AllowedDestinationHosts is the HTTPS host allowlist for destinations.
	AllowedDestinationHosts []string `yaml:"allowed_destination_hosts"`

	// PublicHost is the shortener host used in SMS display URLs and for
	// host-scoped redirect routing. When non-empty, public redirect routes are
	// registered for that Host only.
	PublicHost string `yaml:"public_host"`

	// RepaymentDestinationURL is the HTTPS frontend repayment page destination
	// used by Reminder short links.
	RepaymentDestinationURL string `yaml:"repayment_destination_url"`
}

// RepaymentReminder configures repayment reminder dispatch operational settings.
type RepaymentReminder struct {
	// BatchSize bounds the number of distinct customers loaded per dispatch
	// page. Each page returns every eligible installment for those customers.
	BatchSize int `yaml:"batch_size"`

	// NotificationSchemaVersion is retained for config compatibility only.
	// Reminder/default SMS always publish Notification commands.v1 envelopes
	// to notification.commands.v1; this field is ignored at runtime.
	NotificationSchemaVersion int `yaml:"notification_schema_version"`
}

// Collections configures collections default assessment operational settings.
type Collections struct {
	// BatchSize bounds the number of distinct customers assessed per page.
	BatchSize int `yaml:"batch_size"`
}

// OutboxPublisher contains outbox publishing use case settings.
type OutboxPublisher struct {
	// WorkerID is the identity used when claiming outbox rows for publishing.
	WorkerID string `yaml:"worker_id"`

	// BatchSize configures how many outbox rows are claimed per publish cycle.
	BatchSize int `yaml:"batch_size"`

	// RetryBaseDelay configures the initial delay before retrying a failed publish.
	RetryBaseDelay time.Duration `yaml:"retry_base_delay"`

	// RetryMaxDelay configures the maximum delay between publish retries.
	RetryMaxDelay time.Duration `yaml:"retry_max_delay"`

	// ProcessingLeaseTimeout configures how long a claimed outbox row remains leased.
	ProcessingLeaseTimeout time.Duration `yaml:"processing_lease_timeout"`
}

func (obp OutboxPublisher) newUseCase(
	pool repo.Pool,
	outbox repo.Outbox,
	publisher messaging.Publisher,
	clock clock.Clock,
	logger log.Logger,
	observer outboxpublisheruc.Observer,
) *outboxpublisheruc.UseCase {
	return outboxpublisheruc.New(
		pool,
		outbox,
		publisher,
		clock,
		logger,
		observer,
		obp.WorkerID,
		obp.BatchSize,
		obp.RetryBaseDelay,
		obp.RetryMaxDelay,
		obp.ProcessingLeaseTimeout,
	)
}

// Health configures Kubernetes-compatible health probe endpoints.
type Health struct {
	// Enabled controls whether Kubernetes-compatible health probe endpoints are exposed.
	Enabled bool `yaml:"enabled"`
}

func (Health) newUseCase(
	lifecycleState corehealth.LifecycleState,
	dependencyChecker corehealth.DependencyChecker,
) *healthcheckuc.UseCase {
	return healthcheckuc.New(
		lifecycleState,
		dependencyChecker,
	)
}

// Decision configures the checkout decision use case.
type Decision struct{}

func (Decision) newUseCase(
	pool repo.Pool,
	decision repo.Decision,
	customerProfile repo.CustomerProfile,
	creditAccount repo.CreditAccount,
	merchantProfile repo.MerchantProfile,
	merchantOutlet repo.MerchantOutlet,
	merchantFinancingEligibility repo.MerchantFinancingEligibility,
	merchantPurchaseChannelEligibility repo.MerchantPurchaseChannelEligibility,
	financingPlan repo.FinancingPlan,
	agreement repo.Agreement,
	checkoutDecisionAllocation repo.CheckoutDecisionAllocation,
	installment repo.Installment,
	installmentCharge repo.InstallmentCharge,
	outbox repo.Outbox,
	clk clock.Clock,
	fingerprintHasher fingerprint.Hasher,
	checkoutPolicies *checkout.Registry,
	auditDestination string,
	idGenerator identifier.Generator,
	jurisdictions domaincapability.OriginationJurisdictions,
	businessMetrics coremetrics.BusinessMetrics,
	newCreditUsageGuard decisionuc.NewCreditUsageGuard,
	reference merchant.ReferenceClient,
	versions repo.MerchantReferenceVersions,
	observer decisionuc.Observer,
	managedRuntime *policymanagementuc.Runtime,
) (*decisionuc.UseCase, error) {
	return decisionuc.New(
		pool,
		decision,
		customerProfile,
		creditAccount,
		merchantProfile,
		merchantOutlet,
		merchantFinancingEligibility,
		merchantPurchaseChannelEligibility,
		financingPlan,
		agreement,
		checkoutDecisionAllocation,
		installment,
		installmentCharge,
		outbox,
		clk,
		fingerprintHasher,
		checkoutPolicies,
		auditDestination,
		idGenerator,
		jurisdictions,
		businessMetrics,
		newCreditUsageGuard,
		reference,
		versions,
		observer,
		managedRuntime,
	)
}

// CheckoutSession configures merchant checkout handoffs.
type CheckoutSession struct {
	// PublicOrigin is the externally reachable origin hosting the BNPL checkout
	// UI (scheme://host[:port]). It intentionally excludes paths, query strings,
	// and fragments. Path semantics stay in application code
	// (/checkout/{checkout_session_id}).
	PublicOrigin string `yaml:"public_origin"`

	// PublicOriginPolicy constrains which hosts PublicOrigin may use. Allowed
	// hosts are independent of the origin ENV value under validation.
	PublicOriginPolicy PublicOriginPolicyConfig `yaml:"public_origin_policy"`

	// TTL controls how long a newly-created open checkout session remains usable.
	TTL time.Duration `yaml:"ttl"`

	// ExpiryBatchSize bounds how many open sessions one expiry sweep processes.
	ExpiryBatchSize int `yaml:"expiry_batch_size"`

	// LifecycleEventsDestination is the Kafka topic for merchant checkout
	// lifecycle outbox events (completed/canceled/expired/unavailable).
	LifecycleEventsDestination string `yaml:"lifecycle_events_destination"`

	// CustomerPhoneEncryptionActiveKeyID selects the AES-GCM key that encrypts
	// the customer phone supplied on external partner checkout creation.
	CustomerPhoneEncryptionActiveKeyID string `yaml:"customer_phone_encryption_active_key_id"`

	// CustomerPhoneEncryptionKeys are all AES-256 keys (base64, 32 bytes) accepted
	// for decrypting stored customer phones, including the active one.
	CustomerPhoneEncryptionKeys KeyEntries `yaml:"customer_phone_encryption_keys"`

	// OTPTemplateID is the Identity Service templated-SMS template for OTP delivery.
	// Empty means DefaultCheckoutOTPTemplateID.
	OTPTemplateID string `yaml:"otp_template_id"`

	// OTPActivePepperKeyID selects the pepper used when hashing a newly issued OTP.
	OTPActivePepperKeyID string `yaml:"otp_active_pepper_key_id"`

	// OTPPepperKeys is the versioned pepper ring for OTP HMAC verifiers.
	OTPPepperKeys KeyEntries `yaml:"otp_pepper_keys"`
}

func (c CheckoutSession) newConfirmationSagaDefinition(
	pool repo.Pool,
	checkoutSession repo.CheckoutSession,
	merchantProfile repo.MerchantProfile,
	customerProfile repo.CustomerProfile,
	contract repo.Contract,
	paymentAttempt repo.PaymentAttempt,
	sagas repo.Saga,
	contractUC *contractuc.UseCase,
	outbox repo.Outbox,
	idGenerator identifier.Generator,
	clk clock.Clock,
	sagaConfig CheckoutConfirmationSaga,
) (*checkoutsessionuc.ConfirmationSagaDefinition, error) {
	const op = "config.CheckoutSession.newConfirmationSagaDefinition"

	lifecycle, err := checkoutsessionuc.NewLifecycleOutbox(
		merchantProfile,
		outbox,
		idGenerator,
		c.LifecycleEventsDestination,
	)
	if err != nil {
		return nil, fmt.Errorf("%s: create lifecycle outbox: %w", op, err)
	}

	sagaConfig.ApplyDefaults()

	return checkoutsessionuc.NewConfirmationSagaDefinition(
		pool,
		checkoutSession,
		customerProfile,
		contract,
		paymentAttempt,
		sagas,
		contractUC,
		lifecycle,
		clk,
		sagaConfig.RetryBaseDelay,
		sagaConfig.RetryMaxDelay,
		sagaConfig.MaxRetryAttempts,
		checkoutsessionuc.ConfirmationSagaHooks{},
	)
}

func (c CheckoutSession) newUseCase(
	pool repo.Pool,
	checkoutSession repo.CheckoutSession,
	merchantProfile repo.MerchantProfile,
	merchantOutlet repo.MerchantOutlet,
	customerProfile repo.CustomerProfile,
	creditAccount repo.CreditAccount,
	contract repo.Contract,
	paymentAttempt repo.PaymentAttempt,
	installment repo.Installment,
	installmentCharge repo.InstallmentCharge,
	decisionRepo repo.Decision,
	checkoutDecisionAllocation repo.CheckoutDecisionAllocation,
	checkoutPolicies *checkout.Registry,
	managedRuntime *policymanagementuc.Runtime,
	decision *decisionuc.UseCase,
	contractUC *contractuc.UseCase,
	outbox repo.Outbox,
	idGenerator identifier.Generator,
	customerPhoneBox secretbox.Box,
	returnURLPolicy returndestination.Policy,
	clk clock.Clock,
	customerResolver extcustomer.Resolver,
	customerSubjectResolver extcustomer.SubjectResolver,
	jurisdictions domaincapability.OriginationJurisdictions,
	phoneCanonicalizer corephonenumber.Canonicalizer,
	env model.RuntimeEnvironment,
	otpUC *otpusecase.UseCase,
	reference merchant.ReferenceClient,
	versions repo.MerchantReferenceVersions,
	paymentLinkAdmission *merchantadmission.PaymentLinkGuard,
	confirmationSagaRepo repo.Saga,
	confirmationSagaExecutor saga.Executor,
	confirmationSagaDefinition *checkoutsessionuc.ConfirmationSagaDefinition,
	purchaseGate purchasegate.Decider,
	observer checkoutsessionuc.Observer,
) (*checkoutsessionuc.UseCase, error) {
	const op = "config.CheckoutSession.newUseCase"

	_, checkoutURLs, err := c.resolvePublicOrigin(env)
	if err != nil {
		return nil, fmt.Errorf("%s: resolve checkout public origin: %w", op, err)
	}

	otpHasher, err := c.NewOTPHasher()
	if err != nil {
		return nil, fmt.Errorf("%s: create otp hasher: %w", op, err)
	}

	return checkoutsessionuc.New(
		pool,
		checkoutSession,
		merchantProfile,
		merchantOutlet,
		customerProfile,
		creditAccount,
		contract,
		paymentAttempt,
		installment,
		installmentCharge,
		decisionRepo,
		checkoutDecisionAllocation,
		checkoutPolicies,
		managedRuntime,
		decision,
		contractUC,
		outbox,
		idGenerator,
		c.LifecycleEventsDestination,
		customerPhoneBox,
		returnURLPolicy,
		clk,
		checkoutURLs,
		c.TTL,
		c.ExpiryBatchSize,
		otpHasher,
		customerResolver,
		customerSubjectResolver,
		jurisdictions,
		phoneCanonicalizer,
		otpUC,
		c.EffectiveOTPTemplateID(),
		reference,
		versions,
		paymentLinkAdmission,
		confirmationSagaRepo,
		confirmationSagaExecutor,
		confirmationSagaDefinition,
		purchaseGate,
		observer,
	)
}

// newOTPUseCase constructs the reusable OTP use case from checkout-session OTP
// pepper/template settings and shared infrastructure.
func (c CheckoutSession) newOTPUseCase(
	pool repo.Pool,
	challenges repo.OTP,
	notificationSubmitter extnotification.Submitter,
	clk clock.Clock,
	observer otpusecase.Observer,
) (*otpusecase.UseCase, error) {
	const op = "config.CheckoutSession.newOTPUseCase"

	otpHasher, err := c.NewOTPHasher()
	if err != nil {
		return nil, fmt.Errorf("%s: create otp hasher: %w", op, err)
	}

	return otpusecase.New(
		pool,
		challenges,
		otpHasher,
		notificationSubmitter,
		otppolicy.V1(),
		clk,
		nil,
		observer,
	)
}

// Installment configures installment lifecycle batch sizes and repayment
// outbox destination. Checkout installment offer creation is owned by
// decisionuc (POST /api/v1/checkout-decisions), not a standalone use case.
//
// YAML path was renamed from usecases.checkout_installment_offer to
// usecases.installment. Environment variable names are unchanged.
type Installment struct {
	// MarkDueBatchSize configures how many installments are marked due per batch.
	MarkDueBatchSize int `yaml:"mark_due_batch_size"`

	// MarkOverdueBatchSize configures how many installments are marked overdue per batch.
	MarkOverdueBatchSize int `yaml:"mark_overdue_batch_size"`

	// AssessLateFeeBatchSize configures how many overdue installments are assessed
	// for late fees per batch.
	AssessLateFeeBatchSize int `yaml:"assess_late_fee_batch_size"`

	// InstallmentPaymentRequestsDestination is the Kafka destination for installment
	// payment request outbox messages.
	InstallmentPaymentRequestsDestination string `yaml:"installment_payment_requests_destination"`
}

func (i Installment) newLifecycleUseCase(
	pool repo.Pool,
	installment repo.Installment,
	installmentCharge repo.InstallmentCharge,
	outbox repo.Outbox,
	clk clock.Clock,
	auditDestination string,
	idGenerator identifier.Generator,
	businessMetrics coremetrics.BusinessMetrics,
	observer installmentlifecycleuc.Observer,
	managedRuntime *policymanagementuc.Runtime,
) (*installmentlifecycleuc.UseCase, error) {
	return installmentlifecycleuc.New(
		pool,
		installment,
		installmentCharge,
		outbox,
		clk,
		auditDestination,
		idGenerator,
		i.MarkDueBatchSize,
		i.MarkOverdueBatchSize,
		i.AssessLateFeeBatchSize,
		businessMetrics,
		observer,
		managedRuntime,
	)
}

func (i Installment) newRepaymentUseCase(
	pool repo.Pool,
	customerProfile repo.CustomerProfile,
	merchantProfile repo.MerchantProfile,
	contractRepo repo.Contract,
	installment repo.Installment,
	installmentCharge repo.InstallmentCharge,
	paymentAttempt repo.PaymentAttempt,
	outbox repo.Outbox,
	businessPartnerObligation repo.BusinessPartnerObligation,
	paymentAttemptPayer repo.PaymentAttemptPayer,
	checkoutPaymentClient extcheckoutpayment.Client,
	clk clock.Clock,
	logger log.Logger,
	auditDestination string,
	idGenerator identifier.Generator,
	paymentReturnURL string,
	observer installmentrepaymentuc.Observer,
) (*installmentrepaymentuc.UseCase, error) {
	return installmentrepaymentuc.New(
		pool,
		customerProfile,
		merchantProfile,
		contractRepo,
		installment,
		installmentCharge,
		paymentAttempt,
		outbox,
		businessPartnerObligation,
		paymentAttemptPayer,
		checkoutPaymentClient,
		clk,
		logger,
		auditDestination,
		idGenerator,
		paymentReturnURL,
		observer,
	)
}

// Contract configures the checkout contract use case.
type Contract struct {
	// PaymentResultProcessingGracePeriod configures how long payment results may still be processed after expiry.
	PaymentResultProcessingGracePeriod time.Duration `yaml:"payment_result_processing_grace_period"`

	// ExpiryBatchSize configures how many contracts are expired per batch.
	ExpiryBatchSize int `yaml:"expiry_batch_size"`

	// CreditDebitedNotification gates SMS commands after definitive credit debit.
	CreditDebitedNotification CreditDebitedNotification `yaml:"credit_debited_notification"`
}

// CreditDebitedNotification configures credit-debited SMS command publication.
// Keep disabled until Notification confirms production consumption.
type CreditDebitedNotification struct {
	// Enabled controls whether activation exposure increases enqueue a command.
	Enabled bool `yaml:"enabled"`
}

func (c Contract) newUseCase(
	pool repo.Pool,
	customerProfile repo.CustomerProfile,
	customerSubjectResolver extcustomer.SubjectResolver,
	merchantProfile repo.MerchantProfile,
	creditAccount repo.CreditAccount,
	decision repo.Decision,
	contractRepo repo.Contract,
	checkoutDecisionAllocation repo.CheckoutDecisionAllocation,
	checkoutPolicies *checkout.Registry,
	installment repo.Installment,
	installmentCharge repo.InstallmentCharge,
	paymentAttempt repo.PaymentAttempt,
	checkoutPaymentClient extcheckoutpayment.Client,
	contractCancellationClient extcontractcancellation.Client,
	outbox repo.Outbox,
	checkoutSession repo.CheckoutSession,
	clk clock.Clock,
	auditDestination string,
	notificationCommandsTopic string,
	idGenerator identifier.Generator,
	paymentReturnURL string,
	checkoutProviderCode string,
	cancellationSagaRepo repo.Saga,
	cancellationSagaExecutor saga.Executor,
	cancellationSagaDefinition saga.Definition,
	jurisdictions domaincapability.OriginationJurisdictions,
	logger log.Logger,
	businessMetrics coremetrics.BusinessMetrics,
	sagaConfig ContractCancellationSaga,
	newCreditUsageGuard contractuc.NewCreditUsageGuard,
	observer contractuc.Observer,
	managedRuntime *policymanagementuc.Runtime,
	merchantAdmission contractuc.MerchantAdmission,
	paymentLinkAdmission *merchantadmission.PaymentLinkGuard,
	merchantSettlement contractuc.MerchantSettlementPlanner,
	hostedCheckoutSync contractuc.HostedCheckoutSync,
	financialExecutions repo.FinancialCommandExecutions,
) (*contractuc.UseCase, error) {
	sagaConfig.ApplyDefaults()

	return contractuc.New(
		pool,
		customerProfile,
		customerSubjectResolver,
		merchantProfile,
		creditAccount,
		decision,
		contractRepo,
		checkoutDecisionAllocation,
		checkoutPolicies,
		installment,
		installmentCharge,
		paymentAttempt,
		checkoutPaymentClient,
		contractCancellationClient,
		outbox,
		checkoutSession,
		clk,
		auditDestination,
		notificationCommandsTopic,
		idGenerator,
		paymentReturnURL,
		checkoutProviderCode,
		c.PaymentResultProcessingGracePeriod,
		c.ExpiryBatchSize,
		sagaConfig.ToUseCaseSettings(),
		cancellationSagaRepo,
		cancellationSagaExecutor,
		cancellationSagaDefinition,
		jurisdictions,
		logger,
		businessMetrics,
		c.CreditDebitedNotification.Enabled,
		newCreditUsageGuard,
		observer,
		managedRuntime,
		merchantAdmission,
		paymentLinkAdmission,
		merchantSettlement,
		hostedCheckoutSync,
		financialExecutions,
	)
}

func newCancellationSagaDefinition(
	pool repo.Pool,
	contractRepo repo.Contract,
	creditAccount repo.CreditAccount,
	client extcontractcancellation.Client,
	clk clock.Clock,
	sagaConfig ContractCancellationSaga,
	merchantSettlement contractuc.MerchantSettlementPlanner,
	customerProfile repo.CustomerProfile,
	financialExecutions repo.FinancialCommandExecutions,
	installments repo.Installment,
	charges repo.InstallmentCharge,
) (saga.Definition, error) {
	sagaConfig.ApplyDefaults()
	return contractuc.NewCancellationSagaDefinition(
		pool,
		contractRepo,
		creditAccount,
		client,
		clk,
		sagaConfig.RetryBaseDelay,
		sagaConfig.RetryMaxDelay,
		merchantSettlement,
		customerProfile,
		financialExecutions, installments, charges,
	)
}

func (c Contract) newFinancialCorePaymentResultUseCase(
	pool repo.Pool,
	contractUC *contractuc.UseCase,
	checkoutSessionUC *checkoutsessionuc.UseCase,
	checkoutPaymentClient extcheckoutpayment.Client,
	inbox repo.Inbox,
	outbox repo.Outbox,
	paymentAttempt repo.PaymentAttempt,
	contractRepo repo.Contract,
	installment repo.Installment,
	installmentCharge repo.InstallmentCharge,
	creditAccount repo.CreditAccount,
	idGenerator identifier.Generator,
	fingerprintHasher fingerprint.Hasher,
	paymentApplicationResultsDestination string,
	auditDestination string,
	clk clock.Clock,
	businessMetrics coremetrics.BusinessMetrics,
	observer financialcorepaymentresultuc.Observer,
) (*financialcorepaymentresultuc.UseCase, error) {
	return financialcorepaymentresultuc.New(
		pool,
		contractUC,
		checkoutSessionUC,
		checkoutPaymentClient,
		inbox,
		outbox,
		paymentAttempt,
		contractRepo,
		installment,
		installmentCharge,
		creditAccount,
		idGenerator,
		fingerprintHasher,
		paymentApplicationResultsDestination,
		auditDestination,
		clk,
		c.PaymentResultProcessingGracePeriod,
		businessMetrics,
		observer,
	)
}

// CustomerCredit configures the customer credit use case.
type CustomerCredit struct{}

func (CustomerCredit) newUseCase(
	pool repo.Pool,
	customerProfile repo.CustomerProfile,
	creditAccount repo.CreditAccount,
	decision repo.Decision,
	customerRestriction repo.CustomerRestriction,
	installment repo.Installment,
	defaultEpisode repo.DefaultEpisode,
	outbox repo.Outbox,
	clk clock.Clock,
	fingerprintHasher fingerprint.Hasher,
	creditAssessmentClient extcreditassessment.Client,
	customerResolver extcustomer.SubjectResolver,
	auditDestination string,
	idGenerator identifier.Generator,
	collectionsPolicy collections.Policy,
	observer customercredituc.Observer,
	sharedCredit repo.SharedCredit,
	creditAllocation repo.CreditAllocation,
	logger log.Logger,
	purchaseGate purchasegate.Decider,
	orgGuarantee purchasegate.OrganizationalGuarantee,
	creditOwners repo.CreditOwner,
	managedRuntime *policymanagementuc.Runtime,
) (*customercredituc.UseCase, error) {
	return customercredituc.New(
		pool,
		customerProfile,
		creditAccount,
		decision,
		customerRestriction,
		installment,
		defaultEpisode,
		outbox,
		clk,
		fingerprintHasher,
		creditAssessmentClient,
		customerResolver,
		auditDestination,
		idGenerator,
		collectionsPolicy,
		observer,
		sharedCredit,
		creditAllocation,
		logger,
		purchaseGate,
		orgGuarantee,
		creditOwners,
		managedRuntime,
	)
}

// PaymentAttemptReconciliation configures the payment attempt reconciliation job.
// It covers submitted-payment outcome uncertainty. Abandoned CreateCheckoutPayment
// cleanup belongs to payment_attempt_expiration, not automatic session rediscovery.
type PaymentAttemptReconciliation struct {
	// BatchSize configures how many payment attempts are reconciled per cycle.
	BatchSize int `yaml:"batch_size"`

	// SubmittedExpiryGrace configures the grace period after a submitted attempt expires.
	SubmittedExpiryGrace time.Duration `yaml:"submitted_expiry_grace"`

	// RetryBaseDelay configures the initial delay before retrying reconciliation.
	RetryBaseDelay time.Duration `yaml:"retry_base_delay"`

	// RetryMaxDelay configures the maximum delay between reconciliation retries.
	RetryMaxDelay time.Duration `yaml:"retry_max_delay"`

	// MaxAttempts configures the maximum number of reconciliation attempts per payment.
	MaxAttempts int `yaml:"max_attempts"`
}

// PaymentAttemptExpiration configures local CreateCheckoutPayment window expiration.
// The immutable session TTL remains model.InstallmentRepaymentPaymentSessionTTL.
type PaymentAttemptExpiration struct {
	// BatchSize configures how many attempts are expired per cycle.
	BatchSize int `yaml:"batch_size"`

	// SafetyAfterLease is added after FinancialSessionCreateLeaseUntil before
	// local expiration may run. Zero uses
	// model.FinancialSessionCreateExpirationSafetyInterval.
	SafetyAfterLease time.Duration `yaml:"safety_after_lease"`
}

func (p PaymentAttemptExpiration) newUseCase(
	pool repo.Pool,
	paymentAttempt repo.PaymentAttempt,
	outbox repo.Outbox,
	idGenerator identifier.Generator,
	auditDestination string,
	clk clock.Clock,
	observer paymentattemptexpirationuc.Observer,
) (*paymentattemptexpirationuc.UseCase, error) {
	return paymentattemptexpirationuc.New(
		pool,
		paymentAttempt,
		outbox,
		idGenerator,
		auditDestination,
		p.BatchSize,
		p.SafetyAfterLease,
		clk,
		observer,
	)
}

func (p PaymentAttemptReconciliation) newUseCase(
	pool repo.Pool,
	paymentAttempt repo.PaymentAttempt,
	contractRepo repo.Contract,
	outbox repo.Outbox,
	idGenerator identifier.Generator,
	paymentStatus paymentattemptreconciliationuc.PaymentStatusRecoverer,
	auditDestination string,
	clk clock.Clock,
	observer paymentattemptreconciliationuc.Observer,
) (*paymentattemptreconciliationuc.UseCase, error) {
	maxAttempts := p.MaxAttempts
	if maxAttempts == 0 {
		maxAttempts = 10
	}

	return paymentattemptreconciliationuc.New(
		pool,
		paymentAttempt,
		contractRepo,
		outbox,
		idGenerator,
		paymentStatus,
		auditDestination,
		p.BatchSize,
		p.SubmittedExpiryGrace,
		p.RetryBaseDelay,
		p.RetryMaxDelay,
		maxAttempts,
		clk,
		observer,
	)
}

// FinancialCorePaymentReconciliation configures inbound reconciliation result processing.
type FinancialCorePaymentReconciliation struct {
	// RetryBaseDelay configures the initial delay before retrying inbound reconciliation processing.
	RetryBaseDelay time.Duration `yaml:"retry_base_delay"`

	// RetryMaxDelay configures the maximum delay between inbound reconciliation retries.
	RetryMaxDelay time.Duration `yaml:"retry_max_delay"`
}

// effectiveRetryDelays returns this section's retry delays, falling back to
// fallback's delays when a value is not configured (<= 0).
//
// The fallback exists so that deployments which only configure
// payment_attempt_reconciliation retry timing do not need to duplicate the
// same values under financial_core_payment_reconciliation.
func (f FinancialCorePaymentReconciliation) effectiveRetryDelays(
	fallback PaymentAttemptReconciliation,
) (retryBaseDelay, retryMaxDelay time.Duration) {
	retryBaseDelay = f.RetryBaseDelay
	if retryBaseDelay <= 0 {
		retryBaseDelay = fallback.RetryBaseDelay
	}

	retryMaxDelay = f.RetryMaxDelay
	if retryMaxDelay <= 0 {
		retryMaxDelay = fallback.RetryMaxDelay
	}

	return retryBaseDelay, retryMaxDelay
}

func (FinancialCorePaymentReconciliation) newUseCase(
	pool repo.Pool,
	paymentResult *financialcorepaymentresultuc.UseCase,
	inbox repo.Inbox,
	outbox repo.Outbox,
	paymentAttempt repo.PaymentAttempt,
	contractRepo repo.Contract,
	installment repo.Installment,
	installmentCharge repo.InstallmentCharge,
	creditAccount repo.CreditAccount,
	fingerprintHasher fingerprint.Hasher,
	idGenerator identifier.Generator,
	installmentPaymentReconciliationAcknowledgement string,
	auditDestination string,
	retryBaseDelay time.Duration,
	retryMaxDelay time.Duration,
	clk clock.Clock,
	logger log.Logger,
	observer financialcorepaymentreconciliationuc.Observer,
) (*financialcorepaymentreconciliationuc.UseCase, error) {
	return financialcorepaymentreconciliationuc.New(
		pool,
		paymentResult,
		inbox,
		outbox,
		paymentAttempt,
		contractRepo,
		installment,
		installmentCharge,
		creditAccount,
		fingerprintHasher,
		idGenerator,
		installmentPaymentReconciliationAcknowledgement,
		auditDestination,
		retryBaseDelay,
		retryMaxDelay,
		clk,
		logger,
		observer,
	)
}

// CreditAllocation configures bounded administrative JSON imports. Zero uses the default.
type CreditAllocation struct {
	ImportMaxItems     int   `yaml:"import_max_items"`
	ImportMaxBodyBytes int64 `yaml:"import_max_body_bytes"`
}

func (c CreditAllocation) EffectiveMaxItems() int {
	if c.ImportMaxItems == 0 {
		return 1000
	}
	return c.ImportMaxItems
}
func (c CreditAllocation) EffectiveMaxBodyBytes() int64 {
	if c.ImportMaxBodyBytes == 0 {
		return 2 << 20
	}
	return c.ImportMaxBodyBytes
}
