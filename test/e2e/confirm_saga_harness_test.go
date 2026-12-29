//go:build e2e

package e2e_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/cmd/bnpl/bootstrap"
	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
	extcontractcancellationnoop "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/contractcancellation/noop"
	extsettlementnoop "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/merchantsettlement/noop"
	notificationfake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/notification/fake"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/observer"
	metricsnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/metrics/noop"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	coreclock "github.com/parstis/bnpl-backend/pkg/core/clock"
	extcontractcancellation "github.com/parstis/bnpl-backend/pkg/core/external/contractcancellation"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	extnotification "github.com/parstis/bnpl-backend/pkg/core/external/notification"
	"github.com/parstis/bnpl-backend/pkg/core/fingerprint"
	corelog "github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	checkoutcatalog "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/catalog"
	collectionsv3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v3"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/customerfinancingfee"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	settlementpolicy "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/saga"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/collectionsuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentresultuc"
	otpusecase "github.com/parstis/bnpl-backend/pkg/core/usecase/otp"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/sagaexecutoruc"
	"github.com/parstis/bnpl-backend/test/support/agreementfixture"
	"github.com/parstis/bnpl-backend/test/support/contractfixture"
	"github.com/parstis/bnpl-backend/test/support/managedpolicyfixture"
)

// allowNewCheckoutReference is a Merchant Reference stub that admits new
// checkout for every outlet so decision origination can run in e2e harnesses.
type allowNewCheckoutReference struct{}

func (allowNewCheckoutReference) GetMerchant(
	_ context.Context,
	merchantID model.ExternalMerchantID,
) (extmerchant.MerchantRef, error) {
	return extmerchant.MerchantRef{
		MerchantID:           merchantID,
		ContractingSubjectID: agreementfixture.ContractingSubjectID,
		TradeName:            "e2e",
		CommercialStatus:     extmerchant.OperationalStatusActive,
		AggregateVersion:     1,
	}, nil
}

func (allowNewCheckoutReference) GetOutlet(
	_ context.Context,
	merchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
) (extmerchant.OutletRef, error) {
	return extmerchant.OutletRef{
		OutletID:         outletID,
		MerchantID:       merchantID,
		DisplayName:      "e2e",
		Status:           extmerchant.OperationalStatusActive,
		AggregateVersion: 1,
		Presences:        []model.OutletPresence{model.OutletPresencePhysical, model.OutletPresenceVirtual},
		Versions: extmerchant.ReferenceVersions{
			MerchantAggregateVersion: 1,
			OutletAggregateVersion:   1,
		},
	}, nil
}

func (allowNewCheckoutReference) ListMerchantOutlets(
	context.Context,
	model.ExternalMerchantID,
	uint32,
	string,
) (extmerchant.ListOutletsResult, error) {
	return extmerchant.ListOutletsResult{}, nil
}

// fixedCustomerResolver returns a configured ExternalCustomerID for every mobile.
type fixedCustomerResolver struct {
	externalCustomerID model.ExternalCustomerID
}

func (f fixedCustomerResolver) ResolveByMobile(
	_ context.Context,
	_ extcustomer.ResolveByMobileInput,
) (extcustomer.ResolveByMobileOutput, error) {
	return extcustomer.ResolveByMobileOutput{
		ExternalCustomerID: f.externalCustomerID,
		Status:             extcustomer.ActiveStatus,
		NationalCode:       fixtureNationalCode(f.externalCustomerID),
	}, nil
}

type testSubjectResolver func(context.Context, extcustomer.ResolveBySubjectInput) (extcustomer.ResolveBySubjectOutput, error)

func (f testSubjectResolver) ResolveBySubject(ctx context.Context, input extcustomer.ResolveBySubjectInput) (extcustomer.ResolveBySubjectOutput, error) {
	return f(ctx, input)
}

func (f fixedCustomerResolver) ResolveBySubject(
	_ context.Context,
	_ extcustomer.ResolveBySubjectInput,
) (extcustomer.ResolveBySubjectOutput, error) {
	return extcustomer.ResolveBySubjectOutput{
		ExternalCustomerID: f.externalCustomerID,
		Status:             extcustomer.ActiveStatus,
		NationalCode:       new(fixtureNationalCode(f.externalCustomerID)),
	}, nil
}

// confirmSagaHarness wires real Postgres repositories and checkout confirmation
// saga execution with a controllable Financial Core client and optional barriers.
type confirmSagaHarness struct {
	t   *testing.T
	ctx context.Context

	pool                   repo.Pool
	fc                     *controllableCheckoutPaymentClient
	clock                  *adapterclock.Fixed
	logger                 corelog.Logger
	fingerprintHasher      fingerprint.Hasher
	repos                  bootstrap.Repos
	managedStore           *managedpolicyfixture.Store
	realPolicyApp          *bootstrap.App
	organizationalCapacity *agreementuc.OwnerCapacityChecker
	collections            *collectionsuc.UseCase

	CheckoutSession            *checkoutsessionuc.UseCase
	OTP                        *otpusecase.UseCase
	PaymentResult              *financialcorepaymentresultuc.UseCase
	SagaExecutor               *sagaexecutoruc.UseCase
	confirmationSagaDefinition *checkoutsessionuc.ConfirmationSagaDefinition
	cancellationSagaDefinition saga.Definition
	definitions                saga.DefinitionResolver
}

type paymentURLBarrierObserver struct {
	contractuc.Observer
	after func(context.Context, model.ContractID, model.PaymentAttemptID)
}

func (o paymentURLBarrierObserver) PaymentURLObtained(ctx context.Context, contract model.ContractID, attempt model.PaymentAttemptID) {
	o.Observer.PaymentURLObtained(ctx, contract, attempt)
	o.after(ctx, contract, attempt)
}

type confirmSagaHarnessOptions struct {
	pool                                     repo.Pool
	checkoutClock                            func(coreclock.Clock) coreclock.Clock
	customerSubjectResolver                  extcustomer.SubjectResolver
	organizationalCredit                     bool
	realCreditGuards                         bool
	hooks                                    checkoutsessionuc.ConfirmationSagaHooks
	externalCustomerID                       model.ExternalCustomerID
	beforeTerminalCheckoutPaymentReplacement func(context.Context) error
	afterPaymentURL                          func(context.Context, model.ContractID, model.PaymentAttemptID)
	notificationSubmitter                    extnotification.Submitter
	cancellationClient                       extcontractcancellation.Client
}

func newConfirmSagaHarness(t *testing.T, opts confirmSagaHarnessOptions) *confirmSagaHarness {
	t.Helper()

	if opts.externalCustomerID.IsZero() {
		opts.externalCustomerID = model.ExternalCustomerID(uuid.New())
	}

	root, err := repositoryRoot()
	require.NoError(t, err)

	t.Setenv("GIN_RESPONSE_LOGGING_ENABLED", "false")
	t.Setenv("TRACE_PROVIDER", "noop")

	cfg, err := config.Load(filepath.Join(root, "configs/runtime.yaml"))
	require.NoError(t, err)

	app := &bootstrap.App{Config: cfg, Repos: bootstrap.NewRepos()}
	infra, err := app.NewInfrastructures(context.Background())
	require.NoError(t, err)
	t.Cleanup(func() { _ = infra.Close() })

	now := time.Date(
		2026,
		10,
		18,
		9,
		0,
		0,
		0,
		time.UTC,
	)
	clk := adapterclock.NewFixed(now, time.UTC)
	fixedClock := &clk
	// Recognition evidence follows the synthetic timeline, including advances
	// after merchant terms are signed and during saga recovery.
	fc := newControllableCheckoutPaymentClientWithRecognitionClock(func() time.Time {
		return fixedClock.Now()
	})

	var pool repo.Pool = &postgres.Pool{Pool: testDB}
	if opts.pool != nil {
		pool = opts.pool
	}
	repos := app.Repos

	checkoutPolicies, err := checkoutcatalog.NewRegistry()
	require.NoError(t, err)

	jurisdictions, err := cfg.NewJurisdictionCapabilities()
	require.NoError(t, err)

	businessMetrics := metricsnoop.New()

	decisionObserver, err := observer.NewDecision(infra.Logger)
	require.NoError(t, err)

	// Dev/test uses an explicit fixture Runtime seeded with the compiled
	// terms; production wiring is database-backed and never falls back.
	managedStore := managedpolicyfixture.NewStore()
	for _, seed := range []managedpolicyfixture.Option{
		managedpolicyfixture.WithCheckout(checkoutPolicies, checkoutcatalog.DefaultRef()),
		managedpolicyfixture.WithCollections(fixedClock.BusinessLocation()),
		managedpolicyfixture.WithCustomerFinancingFee(0, 0),
		// Prefer a published fixture identity over the shorthand defaults:
		// activation resolves the exact pinned versions after origination.
		managedpolicyfixture.WithCandidate(managedpolicyfixture.Candidate{
			Family:        merchantcommission.FamilyCode,
			PolicyID:      uuid.NewString(),
			Version:       "1",
			Priority:      1,
			Configuration: json.RawMessage(`{"default_rate_bps":200,"channel_rates":{},"currency":"IRR"}`),
		}),
		managedpolicyfixture.WithCandidate(managedpolicyfixture.Candidate{
			Family:        settlementpolicy.FamilyCode,
			PolicyID:      uuid.NewString(),
			Version:       "1",
			Priority:      1,
			Configuration: json.RawMessage(`{"installments":[{"month_offset":1,"day_of_month":10,"share_bps":10000}],"business_day_adjustment":"none"}`),
		}),
	} {
		require.NoError(t, seed(managedStore))
	}

	policyRegistry, err := managedpolicyfixture.Registry()
	require.NoError(t, err)

	var runtimeStore repo.ManagedPolicy = managedStore
	var realPolicyApp *bootstrap.App
	if opts.realCreditGuards {
		// S5-03 uses the same durable policy repository as Bootstrap. The
		// policy management clock remains wall time so cleanup expires the
		// actual fixture interval even when the checkout clock simulates debt.
		management, managementErr := policymanagementuc.New(pool, repos.ManagedPolicy, repos.Decision, infra.Clock, policyRegistry)
		require.NoError(t, managementErr)
		app.Infrastructure = infra
		app.UseCases.PolicyManagement = management
		realPolicyApp = app
		runtimeStore = repos.ManagedPolicy
		rawCollections, marshalErr := json.Marshal(collectionsv3.New(fixedClock.BusinessLocation()).Configuration())
		require.NoError(t, marshalErr)
		publishGuardPolicy(t, app, collectionsv3.FamilyCode, "global", "*", string(rawCollections))
		publishGuardPolicy(t, app, customerfinancingfee.FamilyCode, "global", "*", `{"first_installment_rate_bps":0,"subsequent_installment_rate_bps":0,"currency":"IRR"}`)
		publishGuardPolicy(t, app, merchantcommission.FamilyCode, "global", "*", `{"default_rate_bps":200,"channel_rates":{},"currency":"IRR"}`)
		publishGuardPolicy(t, app, settlementpolicy.FamilyCode, "global", "*", `{"installments":[{"month_offset":1,"day_of_month":10,"share_bps":10000}],"business_day_adjustment":"none"}`)
	}

	managedRuntime, err := policymanagementuc.NewRuntime(
		runtimeStore,
		policyRegistry,
		fixedClock,
		repos.CheckoutDecisionAllocation,
		repos.FinancingPlan,
	)
	require.NoError(t, err)

	var decisionGuard decisionuc.NewCreditUsageGuard = decisionuc.AllowAllNewCreditUsage{}
	var contractGuard contractuc.NewCreditUsageGuard = contractfixture.PersonalCreditUsage{}
	var scopeGate purchasegate.Decider = purchasegate.AllowAll{}
	var organizationalCapacity *agreementuc.OwnerCapacityChecker
	var collectionsUC *collectionsuc.UseCase
	if opts.organizationalCredit || opts.realCreditGuards {
		gate, guard, capacity, realCollections := newOrganizationalCheckoutGuards(
			t,
			cfg,
			pool,
			repos,
			infra,
			fixedClock,
			managedRuntime,
		)
		decisionGuard, contractGuard, scopeGate, organizationalCapacity = guard, guard, gate, capacity
		collectionsUC = realCollections
	}

	decisionUC, err := cfg.NewDecisionUseCase(
		pool,
		repos.Decision,
		repos.CustomerProfile,
		repos.CreditAccount,
		repos.MerchantProfile,
		repos.MerchantOutlet,
		repos.MerchantFinancingEligibility,
		repos.MerchantPurchaseChannelEligibility,
		repos.FinancingPlan,
		repos.Agreement,
		repos.CheckoutDecisionAllocation,
		repos.Installment,
		repos.InstallmentCharge,
		repos.Outbox,
		fixedClock,
		infra.FingerprintHasher,
		checkoutPolicies,
		infra.IdentifierGenerator,
		jurisdictions,
		businessMetrics,
		decisionGuard,
		allowNewCheckoutReference{},
		repos.MerchantReferenceVersions,
		decisionObserver,
		managedRuntime,
	)
	require.NoError(t, err)

	// This harness keeps Financial Core synthetic but runs actual commission
	// quoting and settlement persistence. The fee capability applies only
	// to its controllable FC client; payout RPCs are deliberately disabled.
	cfg.Usecases.MerchantSettlement.FinancialCoreFeeEnabled = true
	settlement, err := cfg.NewMerchantSettlementUseCase(
		pool,
		repos.MerchantCommission,
		repos.MerchantSettlementPlan,
		repos.MerchantSettlementInstallment,
		repos.MerchantSettlementAdjustment,
		repos.Contract,
		repos.MerchantProfile,
		repos.CheckoutDecisionAllocation,
		repos.Agreement,
		managedRuntime,
		managedRuntime,
		managedRuntime,
		extsettlementnoop.New(),
		fixedClock,
		infra.Logger,
		infra.IdentifierGenerator,
	)
	require.NoError(t, err)
	cancellationClient := opts.cancellationClient
	if cancellationClient == nil {
		cancellationClient = extcontractcancellationnoop.New()
	}
	cancellationSagaDefinition, err := cfg.NewContractCancellationSagaDefinition(
		pool,
		repos.Contract,
		repos.CreditAccount,
		cancellationClient,
		fixedClock,
		settlement,
		repos.CustomerProfile,
		financialcommandexecutionrp.New(), repos.Installment, repos.InstallmentCharge,
	)
	require.NoError(t, err)

	cancellationExecutor, err := cfg.NewSagaExecutorUseCase(
		pool,
		repos.Saga,
		fixedClock,
		cancellationSagaDefinition,
	)
	require.NoError(t, err)

	baseContractObserver, err := observer.NewContract(infra.Logger)
	require.NoError(t, err)
	var contractObserver contractuc.Observer = baseContractObserver
	if opts.afterPaymentURL != nil {
		contractObserver = paymentURLBarrierObserver{Observer: baseContractObserver, after: opts.afterPaymentURL}
	}

	admission, err := merchantadmission.New(
		repos.MerchantProfile,
		repos.MerchantOutlet,
		repos.FinancingPlan,
		repos.MerchantFinancingEligibility,
		repos.MerchantPurchaseChannelEligibility,
		repos.Agreement,
		repos.MerchantReferenceVersions,
		allowNewCheckoutReference{},
		fixedClock,
		managedRuntime,
	)
	require.NoError(t, err)

	linkAdmission, err := merchantadmission.NewPaymentLinkGuard(
		repos.MerchantPaymentLink,
		repos.MerchantOutlet,
		repos.MerchantReferenceVersions,
		allowNewCheckoutReference{},
		fixedClock,
	)
	require.NoError(t, err)

	customerResolver := fixedCustomerResolver{externalCustomerID: opts.externalCustomerID}
	customerSubjectResolver := opts.customerSubjectResolver
	if customerSubjectResolver == nil {
		customerSubjectResolver = customerResolver
	}

	hostedExpiry := contractuc.NewHostedCheckoutExpiryLink()
	contractUC, err := cfg.NewContractUseCase(
		pool,
		repos.CustomerProfile,
		customerSubjectResolver,
		repos.MerchantProfile,
		repos.CreditAccount,
		repos.Decision,
		repos.Contract,
		repos.CheckoutDecisionAllocation,
		checkoutPolicies,
		repos.Installment,
		repos.InstallmentCharge,
		repos.PaymentAttempt,
		fc,
		cancellationClient,
		repos.Outbox,
		repos.CheckoutSession,
		fixedClock,
		infra.IdentifierGenerator,
		repos.Saga,
		cancellationExecutor,
		cancellationSagaDefinition,
		jurisdictions,
		infra.Logger,
		businessMetrics,
		contractGuard,
		contractObserver,
		managedRuntime,
		admission,
		linkAdmission,
		settlement,
		hostedExpiry,
		financialcommandexecutionrp.New(),
	)
	require.NoError(t, err)

	lifecycle, err := checkoutsessionuc.NewLifecycleOutbox(
		repos.MerchantProfile,
		repos.Outbox,
		infra.IdentifierGenerator,
		cfg.Usecases.CheckoutSession.LifecycleEventsDestination,
	)
	require.NoError(t, err)

	sagaRetry := cfg.Usecases.Sagas.CheckoutConfirmation
	sagaRetry.ApplyDefaults()

	if opts.beforeTerminalCheckoutPaymentReplacement != nil {
		contractUC.BeforeTerminalCheckoutPaymentReplacement = opts.beforeTerminalCheckoutPaymentReplacement
	}

	confirmationSagaDefinition, err := checkoutsessionuc.NewConfirmationSagaDefinition(
		pool,
		repos.CheckoutSession,
		repos.CustomerProfile,
		repos.Contract,
		repos.PaymentAttempt,
		repos.Saga,
		contractUC,
		lifecycle,
		fixedClock,
		sagaRetry.RetryBaseDelay,
		sagaRetry.RetryMaxDelay,
		sagaRetry.MaxRetryAttempts,
		opts.hooks,
	)
	require.NoError(t, err)

	sagaExecutor, err := cfg.NewSagaExecutorUseCase(
		pool,
		repos.Saga,
		fixedClock,
		cancellationSagaDefinition,
		confirmationSagaDefinition,
	)
	require.NoError(t, err)

	customerPhoneBox, err := cfg.Usecases.CheckoutSession.NewCustomerPhoneBox()
	require.NoError(t, err)

	notificationSubmitter := opts.notificationSubmitter
	if notificationSubmitter == nil {
		notificationSubmitter, err = notificationfake.New(fixedClock, notificationfake.Accepted)
		require.NoError(t, err)
	}

	otpObserver, err := observer.NewOTP(infra.Logger)
	require.NoError(t, err)

	otpUC, err := cfg.NewOTPUseCase(
		pool,
		repos.OTP,
		notificationSubmitter,
		fixedClock,
		otpObserver,
	)
	require.NoError(t, err)

	checkoutSessionObserver, err := observer.NewCheckoutSession(infra.Logger)
	require.NoError(t, err)

	var checkoutClock coreclock.Clock = fixedClock
	if opts.checkoutClock != nil {
		checkoutClock = opts.checkoutClock(fixedClock)
	}

	checkoutUC, err := cfg.NewCheckoutSessionUseCase(
		pool,
		repos.CheckoutSession,
		repos.MerchantProfile,
		repos.MerchantOutlet,
		repos.CustomerProfile,
		repos.CreditAccount,
		repos.Contract,
		repos.PaymentAttempt,
		repos.Installment,
		repos.InstallmentCharge,
		repos.Decision,
		repos.CheckoutDecisionAllocation,
		checkoutPolicies,
		managedRuntime,
		decisionUC,
		contractUC,
		repos.Outbox,
		infra.IdentifierGenerator,
		customerPhoneBox,
		checkoutClock,
		customerResolver,
		customerSubjectResolver,
		jurisdictions,
		otpUC,
		allowNewCheckoutReference{},
		repos.MerchantReferenceVersions,
		linkAdmission,
		repos.Saga,
		sagaExecutor,
		confirmationSagaDefinition,
		scopeGate,
		checkoutSessionObserver,
	)
	require.NoError(t, err)
	require.NoError(t, hostedExpiry.Bind(checkoutUC))
	require.NoError(t, hostedExpiry.Validate())

	paymentResultObserver, err := observer.NewFinancialCorePaymentResult(infra.Logger)
	require.NoError(t, err)

	paymentResultUC, err := cfg.NewFinancialCorePaymentResultUseCase(
		pool,
		contractUC,
		checkoutUC,
		fc,
		repos.Inbox,
		repos.Outbox,
		repos.PaymentAttempt,
		repos.Contract,
		repos.Installment,
		repos.InstallmentCharge,
		repos.CreditAccount,
		infra.IdentifierGenerator,
		infra.FingerprintHasher,
		fixedClock,
		businessMetrics,
		paymentResultObserver,
	)
	require.NoError(t, err)

	if opts.realCreditGuards {
		paymentResultUC.WithCollectionsCoordination(repos.CustomerProfile, func(ctx context.Context, id model.CustomerID) error {
			_, err := collectionsUC.AssessCustomer(ctx, id)
			return err
		})
	}

	ctx := trace.WithTraceID(context.Background(), uuid.NewString())
	ctx = trace.WithCorrelationID(ctx, uuid.NewString())

	registry, err := saga.NewRegistry(cancellationSagaDefinition, confirmationSagaDefinition)
	require.NoError(t, err)

	return &confirmSagaHarness{
		t:                          t,
		ctx:                        ctx,
		pool:                       pool,
		fc:                         fc,
		clock:                      fixedClock,
		logger:                     infra.Logger,
		fingerprintHasher:          infra.FingerprintHasher,
		repos:                      repos,
		organizationalCapacity:     organizationalCapacity,
		collections:                collectionsUC,
		managedStore:               managedStore,
		realPolicyApp:              realPolicyApp,
		CheckoutSession:            checkoutUC,
		OTP:                        otpUC,
		PaymentResult:              paymentResultUC,
		SagaExecutor:               sagaExecutor,
		confirmationSagaDefinition: confirmationSagaDefinition,
		cancellationSagaDefinition: cancellationSagaDefinition,
		definitions:                registry,
	}
}

// newWorkerExecutor returns a second saga executor with a distinct WorkerID that
// shares the harness clock, pool, and definition registry (lease fencing tests).
func (h *confirmSagaHarness) newWorkerExecutor(workerID string) *sagaexecutoruc.UseCase {
	h.t.Helper()

	sibling := sagaexecutoruc.New(
		h.pool,
		h.repos.Saga,
		h.definitions,
		h.clock,
		workerID,
		h.SagaExecutor.BatchSize,
		h.SagaExecutor.LeaseDuration,
		h.SagaExecutor.PersistenceTimeout,
	)
	require.NoError(h.t, sibling.Validate())

	return sibling
}

func (h *confirmSagaHarness) countContractsForDecision(decisionID model.DecisionID) int {
	h.t.Helper()

	var count int
	err := h.pool.Conn(h.ctx, func(ctx context.Context, conn repo.Conn) error {
		contractQ := h.repos.Contract.Conn(conn)
		_, getErr := contractQ.GetByDecisionID(ctx, decisionID)
		if getErr == nil {
			count = 1
			return nil
		}

		if cerr.IsCode(getErr, cerr.CodeResourceNotFound) || cerr.IsCode(getErr, cerr.CodeContractNotFound) {
			count = 0
			return nil
		}

		return getErr
	})
	require.NoError(h.t, err)

	return count
}

func (h *confirmSagaHarness) advanceClock(d time.Duration) {
	h.clock.Time = h.clock.Time.Add(d)
}

func (h *confirmSagaHarness) findSagaID(sessionID model.CheckoutSessionID) model.SagaID {
	h.t.Helper()

	session := h.querySession(sessionID)
	require.NotNil(h.t, session.ConfirmationAttemptID)
	require.False(h.t, session.ConfirmationAttemptID.IsZero())

	var sagaID model.SagaID
	err := h.pool.Conn(h.ctx, func(ctx context.Context, conn repo.Conn) error {
		sagaQ := h.repos.Saga.Conn(conn)
		instance, getErr := sagaQ.GetByTypeAndBusinessKey(
			ctx,
			model.SagaType("checkout_confirmation"),
			model.SagaBusinessKey(session.ConfirmationAttemptID.String()),
		)
		if getErr != nil {
			return getErr
		}

		sagaID = instance.ID
		return nil
	})
	require.NoError(h.t, err)

	return sagaID
}

func (h *confirmSagaHarness) loadSaga(id model.SagaID) model.SagaInstance {
	h.t.Helper()

	var instance model.SagaInstance
	err := h.pool.Conn(h.ctx, func(ctx context.Context, conn repo.Conn) error {
		sagaQ := h.repos.Saga.Conn(conn)
		row, getErr := sagaQ.GetByID(ctx, id)
		if getErr != nil {
			return getErr
		}

		instance = row
		return nil
	})
	require.NoError(h.t, err)

	return instance
}

func (h *confirmSagaHarness) driveSagaUntilIdle(sagaID model.SagaID) {
	h.t.Helper()
	h.driveWithExecutor(h.SagaExecutor, sagaID)
}

func (h *confirmSagaHarness) driveWithExecutor(executor *sagaexecutoruc.UseCase, sagaID model.SagaID) {
	h.t.Helper()

	const maxSteps = 24
	for i := 0; i < maxSteps; i++ {
		instance := h.loadSaga(sagaID)

		switch instance.Status {
		case model.CompletedSagaStatus,
			model.CompensatedSagaStatus,
			model.FailedSagaStatus,
			model.ReconciliationRequiredSagaStatus,
			model.ManualReviewRequiredSagaStatus:
			return

		case model.WaitingSagaStatus:
			if instance.NextAttemptAt != nil && instance.NextAttemptAt.After(h.clock.Now()) {
				h.advanceClock(instance.NextAttemptAt.Sub(h.clock.Now()) + time.Second)
			}

			err := executor.ProcessDue(h.ctx)
			if err != nil {
				require.NoError(h.t, err)
			}

			continue

		case model.RunningSagaStatus:
			if instance.NextAttemptAt != nil && instance.NextAttemptAt.After(h.clock.Now()) {
				h.advanceClock(instance.NextAttemptAt.Sub(h.clock.Now()) + time.Second)
			}

			err := executor.ExecuteByID(h.ctx, sagaID)
			if err != nil {
				if errors.Is(err, repo.ErrSagaNotRunnable) {
					instance = h.loadSaga(sagaID)
					if instance.NextAttemptAt != nil && instance.NextAttemptAt.After(h.clock.Now()) {
						h.advanceClock(instance.NextAttemptAt.Sub(h.clock.Now()) + time.Second)
						continue
					}

					return
				}

				if errors.Is(err, repo.ErrSagaVersionConflict) {
					return
				}

				require.NoError(h.t, err)
			}

		default:
			return
		}
	}

	h.t.Fatalf("saga %s did not become idle within step budget", sagaID)
}

func (h *confirmSagaHarness) querySession(id model.CheckoutSessionID) model.CheckoutSession {
	h.t.Helper()

	var session model.CheckoutSession
	err := h.pool.Conn(h.ctx, func(ctx context.Context, conn repo.Conn) error {
		sessionQ := h.repos.CheckoutSession.Conn(conn)
		row, getErr := sessionQ.GetByID(ctx, id)
		if getErr != nil {
			return getErr
		}

		session = row
		return nil
	})
	require.NoError(h.t, err)

	return session
}

func (h *confirmSagaHarness) queryOTPChallenge(sessionID model.CheckoutSessionID) model.OTPChallenge {
	h.t.Helper()

	var challenge model.OTPChallenge
	err := h.pool.Conn(h.ctx, func(ctx context.Context, conn repo.Conn) error {
		otpQ := h.repos.OTP.Conn(conn)
		row, getErr := otpQ.GetByPurposeSubject(
			ctx,
			model.OTPPurposeHostedCheckoutConfirm,
			sessionID.String(),
		)
		if getErr != nil {
			return getErr
		}

		challenge = row

		return nil
	})
	require.NoError(h.t, err)

	return challenge
}

func (h *confirmSagaHarness) queryContractBySession(session model.CheckoutSession) model.Contract {
	h.t.Helper()

	require.NotNil(h.t, session.ContractID)

	var contractRow model.Contract
	err := h.pool.Conn(h.ctx, func(ctx context.Context, conn repo.Conn) error {
		contractQ := h.repos.Contract.Conn(conn)
		row, getErr := contractQ.GetByID(ctx, *session.ContractID)
		if getErr != nil {
			return getErr
		}

		contractRow = row
		return nil
	})
	require.NoError(h.t, err)

	return contractRow
}

func (h *confirmSagaHarness) resumeUntilSessionCompleted(sessionID model.CheckoutSessionID) {
	h.t.Helper()

	session := h.querySession(sessionID)
	if session.Status == model.VerifyPendingCheckoutSessionStatus {
		return
	}

	// Simulated process restart: stale confirming recovery runs after the claim
	// timeout; partial saga steps release their executor lease after lease_duration.
	h.advanceClock(checkoutsessionuc.DefaultConfirmingClaimTimeout + time.Minute)
	h.recoverStale()

	const maxSteps = 16
	const sagaLeaseClear = 3 * time.Minute

	for step := 0; step < maxSteps; step++ {
		session = h.querySession(sessionID)
		if session.Status == model.VerifyPendingCheckoutSessionStatus {
			return
		}

		sagaID := h.findSagaID(sessionID)
		instance := h.loadSaga(sagaID)

		switch instance.Status {
		case model.WaitingSagaStatus:
			if instance.NextAttemptAt != nil && instance.NextAttemptAt.After(h.clock.Now()) {
				h.advanceClock(instance.NextAttemptAt.Sub(h.clock.Now()) + time.Second)
			}

			err := h.SagaExecutor.ProcessDue(h.ctx)
			if err != nil {
				require.NoError(h.t, err)
			}

		default:
			h.driveSagaUntilIdle(sagaID)
		}

		h.advanceClock(sagaLeaseClear)
	}

	session = h.querySession(sessionID)
	h.t.Fatalf("session %s did not complete, last status %s", sessionID, session.Status)
}

func (h *confirmSagaHarness) recoverStale() checkoutsessionuc.RecoverStaleConfirmingOutput {
	h.t.Helper()

	output, err := h.CheckoutSession.RecoverStaleConfirmingSessions(h.ctx)
	if err != nil && !cerr.IsCode(err, cerr.CodeServiceUnavailable) {
		require.NoError(h.t, err)
	}

	return output
}
