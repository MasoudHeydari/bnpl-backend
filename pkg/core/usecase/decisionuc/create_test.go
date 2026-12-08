package decisionuc_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	metricsnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/metrics/noop"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	sha256fingerprint "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/fingerprint/sha256"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/domaincapability"
	"github.com/parstis/bnpl-backend/pkg/core/event/audit"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	checkoutcatalog "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/catalog"
	checkoutv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v1"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
	"github.com/parstis/bnpl-backend/test/support/managedpolicyfixture"
	"github.com/parstis/bnpl-backend/test/support/merchantversions"
)

func testRequestContext() context.Context {
	ctx := context.Background()
	ctx = trace.WithTraceID(ctx, "trace-test")
	ctx = trace.WithCorrelationID(ctx, "corr-test")
	return ctx
}

type createDeps struct {
	pool                *mock.Pool
	conn                *mock.Conn
	tx                  *mock.Tx
	decision            *mock.Decision
	decisionTx          *mock.DecisionTxQueryer
	customerProfile     *mock.CustomerProfile
	customerProfileTx   *mock.CustomerProfileTxQueryer
	creditAccount       *mock.CreditAccount
	creditAccountTx     *mock.CreditAccountProductTxQueryer
	merchantProfile     *mock.MerchantProfile
	merchantProfileTx   *mock.MerchantProfileTxQueryer
	merchantOutlet      *mock.MerchantOutlet
	merchantOutletTx    *mock.MerchantOutletTxQueryer
	allocation          *mock.CheckoutDecisionAllocation
	allocationTx        *mock.CheckoutDecisionAllocationTxQueryer
	policyAssignment    *mock.PolicyAssignment
	policyStore         *managedpolicyfixture.Store
	policyRuntime       *policymanagementuc.Runtime
	installment         *mock.Installment
	installmentTx       *mock.InstallmentTxQueryer
	installmentCharge   *mock.InstallmentCharge
	installmentChargeTx *mock.InstallmentChargeTxQueryer
	outbox              *mock.Outbox
	outboxTx            *mock.OutboxTxQueryer
	idGenerator         *mock.IdentifierGenerator
	clock               adapterclock.Fixed
	jurisdictions       domaincapability.OriginationJurisdictions
	// reference overrides the default allow-all Merchant Reference stub.
	reference extmerchant.ReferenceClient
	// customerFee overrides the default explicit-zero customer_financing_fee
	// assignment seeded for every create harness. New purchases fail closed
	// without a configured fee policy.
	customerFee *customerFeeRates
}

type customerFeeRates struct {
	first      model.RateBPS
	subsequent model.RateBPS
}

func newCreateDeps(t *testing.T, now time.Time) createDeps {
	t.Helper()

	return createDeps{
		pool:                mock.NewPool(t),
		conn:                mock.NewConn(t),
		tx:                  mock.NewTx(t),
		decision:            mock.NewDecision(t),
		decisionTx:          mock.NewDecisionTxQueryer(t),
		customerProfile:     mock.NewCustomerProfile(t),
		customerProfileTx:   mock.NewCustomerProfileTxQueryer(t),
		creditAccount:       mock.NewCreditAccount(t),
		creditAccountTx:     mock.NewCreditAccountProductTxQueryer(t),
		merchantProfile:     mock.NewMerchantProfile(t),
		merchantProfileTx:   mock.NewMerchantProfileTxQueryer(t),
		merchantOutlet:      mock.NewMerchantOutlet(t),
		merchantOutletTx:    mock.NewMerchantOutletTxQueryer(t),
		allocation:          mock.NewCheckoutDecisionAllocation(t),
		allocationTx:        mock.NewCheckoutDecisionAllocationTxQueryer(t),
		policyAssignment:    mock.NewPolicyAssignment(t),
		installment:         mock.NewInstallment(t),
		installmentTx:       mock.NewInstallmentTxQueryer(t),
		installmentCharge:   mock.NewInstallmentCharge(t),
		installmentChargeTx: mock.NewInstallmentChargeTxQueryer(t),
		outbox:              mock.NewOutbox(t),
		outboxTx:            mock.NewOutboxTxQueryer(t),
		idGenerator:         mock.NewIdentifierGenerator(t),
		clock:               adapterclock.NewFixed(now, time.UTC),
	}
}

func (d *createDeps) newUseCase(t *testing.T) *decisionuc.UseCase {
	t.Helper()

	return d.newUseCaseWithCreditGuard(t, decisionuc.AllowAllNewCreditUsage{})
}

func (d *createDeps) newUseCaseWithCreditGuard(t *testing.T, guard decisionuc.NewCreditUsageGuard) *decisionuc.UseCase {
	t.Helper()

	registry, err := checkoutcatalog.NewRegistry()
	if err != nil {
		panic(err)
	}

	jurisdictions := d.jurisdictions
	if jurisdictions == nil {
		jurisdictions = mustTestJurisdictions(t)
	}

	var reference extmerchant.ReferenceClient = decisionuc.AllowNewCheckoutReference{}
	if d.reference != nil {
		reference = d.reference
	}

	uc, err := decisionuc.New(
		d.pool,
		d.decision,
		d.customerProfile,
		d.creditAccount,
		d.merchantProfile,
		d.merchantOutlet,
		decisionuc.StubMerchantFinancingEligibility(),
		decisionuc.StubMerchantPurchaseChannelEligibility(),
		decisionuc.StubFinancingPlanCatalog(),
		decisionuc.StubAgreementRepo(),
		d.allocation,
		d.policyAssignment,
		d.installment,
		d.installmentCharge,
		d.outbox,
		d.clock,
		sha256fingerprint.New(),
		registry,
		checkoutcatalog.DefaultRef(),
		"bnpl.audit.events.v1",
		d.idGenerator,
		jurisdictions,
		metricsnoop.New(),
		guard,
		reference,
		merchantversions.New(),
		newTestObserver(t),
	)
	if err != nil {
		panic(err)
	}

	firstFee := model.RateBPS(0)
	subsequentFee := model.RateBPS(0)
	if d.customerFee != nil {
		firstFee = d.customerFee.first
		subsequentFee = d.customerFee.subsequent
	}

	managedOptions := []managedpolicyfixture.Option{
		managedpolicyfixture.WithCheckout(registry, checkoutcatalog.DefaultRef()),
		managedpolicyfixture.WithCollections(d.clock.BusinessLocation()),
		managedpolicyfixture.WithCustomerFinancingFee(firstFee, subsequentFee),
	}

	runtime, store := managedpolicyfixture.NewRuntimeWithStore(t, d.clock, managedOptions...)
	d.policyStore = store
	d.policyRuntime = runtime
	err = uc.WithManagedPolicies(runtime)
	if err != nil {
		panic(err)
	}

	return uc
}

// expectPeekReplay stubs the pre-Tx admission peek finding an existing
// Decision for the idempotency key. A replay never calls Merchant Reference.
func (d createDeps) expectPeekReplay(t *testing.T, ctx context.Context) {
	t.Helper()

	d.pool.EXPECT().Conn(ctx, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, d.conn)
		},
	).Once()

	decisionConn := mock.NewDecisionConnQueryer(t)
	d.decision.EXPECT().Conn(d.conn).Return(decisionConn).Once()
	decisionConn.EXPECT().GetByIdempotencyKey(ctx, testifymock.Anything).
		Return(model.Decision{}, nil).Once()
}

// expectPeekOutlet stubs the pre-Tx admission peek finding no Decision and
// resolving the POS outlet (or the given error) without a lock.
func (d createDeps) expectPeekOutlet(
	t *testing.T,
	ctx context.Context,
	posGpsID model.ExternalPosGpsID,
	outlet model.MerchantOutlet,
	outletErr error,
) {
	t.Helper()

	d.pool.EXPECT().Conn(ctx, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, d.conn)
		},
	).Once()

	decisionConn := mock.NewDecisionConnQueryer(t)
	d.decision.EXPECT().Conn(d.conn).Return(decisionConn).Once()
	decisionConn.EXPECT().GetByIdempotencyKey(ctx, testifymock.Anything).
		Return(model.Decision{}, cerr.ResourceNotFound(errors.New("missing"))).Once()

	outletConn := mock.NewMerchantOutletConnQueryer(t)
	d.merchantOutlet.EXPECT().Conn(d.conn).Return(outletConn).Once()
	outletConn.EXPECT().GetByPosGpsID(ctx, posGpsID).Return(outlet, outletErr).Once()
}

func (d createDeps) expectConnTx(ctx context.Context) {
	d.pool.EXPECT().Conn(ctx, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, d.conn)
		},
	).Once()
	d.conn.EXPECT().Tx(ctx, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.TxHandler) error {
			return handler(ctx, d.tx)
		},
	).Once()
}

func (d createDeps) expectTxBindings() {
	d.decision.EXPECT().Tx(d.tx).Return(d.decisionTx).Once()
	d.allocation.EXPECT().Tx(d.tx).Return(d.allocationTx).Once()
	d.customerProfile.EXPECT().Tx(d.tx).Return(d.customerProfileTx).Once()
	d.creditAccount.EXPECT().Tx(d.tx).Return(d.creditAccountTx).Once()
	d.merchantProfile.EXPECT().Tx(d.tx).Return(d.merchantProfileTx).Once()
	d.merchantOutlet.EXPECT().Tx(d.tx).Return(d.merchantOutletTx).Once()
	d.installment.EXPECT().Tx(d.tx).Return(d.installmentTx).Once()
	d.installmentCharge.EXPECT().Tx(d.tx).Return(d.installmentChargeTx).Once()
	d.outbox.EXPECT().Tx(d.tx).Return(d.outboxTx).Once()
}

// expectMerchantCreditKindEnabled stubs product eligibility after the
// merchant profile lock. Default path authorizes the requested kind.
func (d createDeps) expectMerchantCreditKindEnabled(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
	kind model.CreditKind,
) {
	_ = ctx
	_ = merchantProfileID
	_ = kind
}

func (d createDeps) expectAuditOutbox(
	t *testing.T,
	ctx context.Context,
	eventID string,
	decisionID model.DecisionID,
	externalSubjectID model.ExternalSubjectID,
	outcome audit.Outcome,
) *audit.Event {
	t.Helper()

	captured := new(audit.Event)
	d.idGenerator.EXPECT().Generate().Return(eventID).Once()
	d.outboxTx.EXPECT().Create(
		ctx,
		testifymock.MatchedBy(func(message repo.CreateOutboxMessage) bool {
			if message.Destination != "bnpl.audit.events.v1" ||
				message.MessageKey != decisionID.String() ||
				message.EventType != audit.EventType {
				return false
			}

			var event audit.Event
			if err := json.Unmarshal(message.Payload, &event); err != nil {
				return false
			}

			if event.Data.Actor.Type != audit.CustomerActorType ||
				event.Data.Actor.ID == nil ||
				*event.Data.Actor.ID != externalSubjectID.String() ||
				event.Data.Actor.Service != nil {
				return false
			}

			if event.TraceID != trace.ID(ctx) ||
				event.CorrelationID != trace.CorrelationID(ctx) {
				return false
			}

			if event.EventID != eventID ||
				event.Data.Action != "checkout_decision.create" ||
				event.Data.Resource.ID != decisionID.String() ||
				event.Data.Outcome != outcome {
				return false
			}

			if err := audit.ValidateEvent(event); err != nil {
				return false
			}

			*captured = event
			return true
		}),
	).Return(model.OutboxMessage{}, nil).Once()

	return captured
}

func eligibleFixtures(now time.Time) (
	externalSubjectID model.ExternalSubjectID,
	posGpsID model.ExternalPosGpsID,
	customerProfile model.CustomerProfile,
	merchantProfile model.MerchantProfile,
	branch model.MerchantOutlet,
	creditAccount model.CreditAccount,
) {
	externalSubjectID = model.ExternalSubjectID(uuid.New())
	posGpsID = model.ExternalPosGpsID(uuid.New())
	merchantIdentityID := model.ExternalMerchantID(uuid.New())

	customerProfile = model.CustomerProfile{
		ID:                 model.CustomerID(uuid.New()),
		ExternalSubjectID:  externalSubjectID,
		ExternalCustomerID: model.ExternalCustomerID(externalSubjectID.UUID()),
		Jurisdiction:       model.IRJurisdiction,
		Status:             model.ActiveCustomerStatus,
	}

	merchantProfile = model.MerchantProfile{
		ID:                 model.MerchantProfileID(uuid.New()),
		ExternalMerchantID: merchantIdentityID,
		Status:             model.ActiveMerchantStatus,
		Currencies:         []model.Currency{model.IRRCurrency},
		MaxAmountMinor:     1_000_000,
		Currency:           model.IRRCurrency,
		MaxTenureMonths:    12,
		Jurisdiction:       model.IRJurisdiction,
	}
	branch = model.MerchantOutlet{
		ID:                 model.MerchantOutletID(uuid.New()),
		ExternalMerchantID: merchantIdentityID,
		ExternalOutletID:   model.ExternalOutletID(uuid.New()),
		Presences:          []model.OutletPresence{model.OutletPresencePhysical},
		Status:             model.ActiveOutletStatus,
	}
	expiresAt := now.Add(365 * 24 * time.Hour)
	creditAccount = model.CreditAccount{
		LimitAmountMinor: 500_000,
		Currency:         model.IRRCurrency,
		Status:           model.ActiveCreditAccountStatus,
		ExpiresAt:        &expiresAt,
	}

	return externalSubjectID, posGpsID, customerProfile, merchantProfile, branch, creditAccount
}

func expectOfferedInstallments(
	t *testing.T,
	deps createDeps,
	ctx context.Context,
	decisionID model.DecisionID,
	allocation model.CheckoutDecisionAllocation,
	now time.Time,
) []model.Installment {
	t.Helper()

	installments := make([]model.Installment, 0, allocation.InstallmentCount)
	for order := 1; order <= allocation.InstallmentCount; order++ {
		row := model.Installment{
			ID:                   model.InstallmentID(uuid.New()),
			DecisionID:           decisionID,
			CustomerID:           allocation.CustomerID,
			MerchantProfileID:    allocation.MerchantProfileID,
			MerchantOutletID:     allocation.MerchantOutletID,
			InstallmentOrder:     order,
			Currency:             allocation.Currency,
			PrincipalAmountMinor: 25_000,
			UpfrontAmountMinor:   0,
			BaseFeeAmountMinor:   0,
			TotalAmountMinor:     25_000,
			DueAt:                now.Add(time.Duration(order) * time.Hour),
			Status:               model.OfferedInstallmentStatus,
		}

		if order == 1 {
			row.PrincipalAmountMinor = 25_000
			row.TotalAmountMinor = 25_000
		}

		deps.installmentTx.EXPECT().Create(
			ctx,
			decisionID,
			(*model.ContractID)(nil),
			allocation.CustomerID,
			allocation.MerchantProfileID,
			allocation.MerchantOutletID,
			order,
			allocation.Currency,
			testifymock.Anything,
			testifymock.Anything,
			testifymock.Anything,
			testifymock.Anything,
			testifymock.Anything,
			testifymock.Anything,
			testifymock.Anything,
			testifymock.Anything,
			testifymock.Anything,
			model.OfferedInstallmentStatus,
			uint64(0),
			(*time.Time)(nil),
			now,
			now,
		).Return(row, nil).Once()
		installments = append(installments, row)
	}

	return installments
}

func TestCreate_NilBranchIdentity_Rejected(t *testing.T) {
	t.Parallel()

	ctx := testRequestContext()
	now := time.Date(
		2026,
		7,
		30,
		12,
		0,
		0,
		0,
		time.UTC,
	)
	deps := newCreateDeps(t, now)

	_, err := deps.newUseCase(t).Create(ctx, decisionuc.CreateInput{
		CheckoutKey:       "checkout-key",
		ExternalSubjectID: model.ExternalSubjectID(uuid.New()),
		PurchaseContext: decisionuc.PurchaseContext{
			Channel:          model.POSPurchaseChannel,
			ExternalPosGpsID: model.ExternalPosGpsID{},
		},
		RequestedAmountMinor: 100_000,
		Currency:             model.IRRCurrency,
	})
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument))
}

func TestCreate_MissingBranch_ReturnsNotFound(t *testing.T) {
	t.Parallel()

	ctx := testRequestContext()
	now := time.Date(
		2026,
		7,
		30,
		12,
		0,
		0,
		0,
		time.UTC,
	)
	deps := newCreateDeps(t, now)
	externalSubjectID, posGpsID, customerProfile, _, _, _ := eligibleFixtures(now)

	deps.expectPeekOutlet(t, ctx, posGpsID, model.MerchantOutlet{}, cerr.ResourceNotFound(errors.New("branch missing")))
	deps.expectConnTx(ctx)
	deps.expectTxBindings()
	// Outlet lookup fails before checkout-policy resolution.
	deps.decisionTx.EXPECT().GetByIdempotencyKey(ctx, testifymock.Anything).
		Return(model.Decision{}, cerr.ResourceNotFound(errors.New("missing"))).Once()
	deps.customerProfileTx.EXPECT().LockByExternalSubjectID(ctx, externalSubjectID).Return(customerProfile, nil).Once()
	deps.merchantOutletTx.EXPECT().LockByPosGpsID(ctx, posGpsID).
		Return(model.MerchantOutlet{}, cerr.ResourceNotFound(errors.New("branch missing"))).Once()

	_, err := deps.newUseCase(t).Create(ctx, decisionuc.CreateInput{
		CheckoutKey:       "checkout-key",
		ExternalSubjectID: externalSubjectID,
		PurchaseContext: decisionuc.PurchaseContext{
			Channel:          model.POSPurchaseChannel,
			ExternalPosGpsID: posGpsID,
		},
		CreditKind:           model.PayInInstallmentsCreditKind,
		RequestedAmountMinor: 100_000,
		Currency:             model.IRRCurrency,
	})
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound))
}

func TestCreate_Denied_NoInstallments_ReturnsReasonCodes(t *testing.T) {
	t.Parallel()

	ctx := testRequestContext()
	now := time.Date(
		2026,
		7,
		30,
		12,
		0,
		0,
		0,
		time.UTC,
	)
	deps := newCreateDeps(t, now)
	externalSubjectID, posGpsID, customerProfile, merchantProfile, branch, _ := eligibleFixtures(now)
	branch.Status = model.SuspendedOutletStatus
	decisionID := model.DecisionID(uuid.New())
	expiresAt := now.Add(checkoutv1.New().Terms().DecisionTTL)

	deps.expectPeekOutlet(t, ctx, posGpsID, branch, nil)
	deps.expectConnTx(ctx)
	deps.expectTxBindings()
	deps.decisionTx.EXPECT().GetByIdempotencyKey(ctx, testifymock.Anything).
		Return(model.Decision{}, cerr.ResourceNotFound(errors.New("missing"))).Once()
	deps.customerProfileTx.EXPECT().LockByExternalSubjectID(ctx, externalSubjectID).Return(customerProfile, nil).Once()
	deps.merchantOutletTx.EXPECT().LockByPosGpsID(ctx, posGpsID).Return(branch, nil).Once()
	deps.merchantProfileTx.EXPECT().LockByMerchantID(ctx, branch.ExternalMerchantID).Return(merchantProfile, nil).Once()
	deps.expectMerchantCreditKindEnabled(ctx, merchantProfile.ID, model.PayInInstallmentsCreditKind)
	deps.creditAccountTx.EXPECT().GetByCustomerIDAndCurrency(
		ctx, customerProfile.ID, model.IRRCurrency,
	).Return(model.CreditAccount{}, cerr.ResourceNotFound(errors.New("no credit account"))).Once()

	deps.decisionTx.EXPECT().Create(
		ctx,
		model.ContractApprovalDecisionType,
		model.CheckoutKeyDecisionTargetType,
		testifymock.Anything,
		model.DeniedDecisionOutcome,
		[]string{model.MerchantOutletNotActiveDecisionReason},
		"checkout_contract_approval",
		"v1",
		model.IRJurisdiction,
		model.SystemDecisionActorType,
		(*uuid.UUID)(nil),
		(*model.DecisionID)(nil),
		(*time.Time)(nil),
		testifymock.Anything,
		now,
		now,
		testifymock.Anything,
		testifymock.Anything,
	).Return(model.Decision{
		ID:             decisionID,
		Type:           model.ContractApprovalDecisionType,
		Outcome:        model.DeniedDecisionOutcome,
		ReasonCodes:    []string{model.MerchantOutletNotActiveDecisionReason},
		DecidedAt:      now,
		PolicyID:       "checkout_contract_approval",
		PolicyVersion:  "v1",
		ActorType:      model.SystemDecisionActorType,
		IdempotencyKey: "checkout-key",
		ExpiresAt:      &expiresAt,
	}, nil).Once()
	deps.allocationTx.EXPECT().Create(
		ctx,
		decisionID,
		"checkout-key",
		customerProfile.ID,
		merchantProfile.ID,
		&branch.ID,
		model.POSPurchaseChannel,
		posGpsID.UUID(),
		(*string)(nil),
		uint64(100_000),
		uint64(0),
		uint64(0),
		uint64(0),
		model.IRRCurrency,
		4,
		testifymock.Anything,
		testifymock.Anything,
		"checkout_full_financing_only",
		"v1",
		expiresAt,
		now,
	).Return(model.CheckoutDecisionAllocation{
		DecisionID:           decisionID,
		CheckoutKey:          "checkout-key",
		CustomerID:           customerProfile.ID,
		MerchantProfileID:    merchantProfile.ID,
		MerchantOutletID:     &branch.ID,
		PurchaseChannel:      model.POSPurchaseChannel,
		PurchaseSourceID:     posGpsID.UUID(),
		RequestedAmountMinor: 100_000,
		AvailableCreditMinor: 0,
		Currency:             model.IRRCurrency,
		InstallmentCount:     4,
		FinancingPlanCode:    "pay_in_4_upfront",
		ExpiresAt:            expiresAt,
	}, nil).Once()
	auditEvent := deps.expectAuditOutbox(
		t,
		ctx,
		"audit-denied",
		decisionID,
		externalSubjectID,
		audit.DeniedOutcome,
	)

	output, err := deps.newUseCase(t).Create(ctx, decisionuc.CreateInput{
		CheckoutKey:       "checkout-key",
		ExternalSubjectID: externalSubjectID,
		PurchaseContext: decisionuc.PurchaseContext{
			Channel:          model.POSPurchaseChannel,
			ExternalPosGpsID: posGpsID,
		},
		CreditKind:           model.PayInInstallmentsCreditKind,
		RequestedAmountMinor: 100_000,
		Currency:             model.IRRCurrency,
	})
	require.NoError(t, err)
	require.Equal(t, model.DeniedDecisionOutcome, output.Decision.Outcome)
	require.Equal(t, []string{model.MerchantOutletNotActiveDecisionReason}, output.Decision.ReasonCodes)
	require.Equal(t, uint64(100_000), output.RequestedAmountMinor)
	require.Equal(t, uint64(0), output.AvailableCreditMinor)
	require.Equal(t, model.IRRCurrency, output.Currency)
	require.Nil(t, output.InstallmentOffer)
	reasons := deps.policyStore.Reasons()
	require.Len(t, reasons, 1)
	require.Equal(t, "failed", reasons[0].Outcome)
	assertCheckoutProvenance(
		t,
		deps.policyStore,
		reasons[0],
		now,
		1,
	)

	require.Equal(t, model.MerchantOutletNotActiveDecisionReason, *auditEvent.Data.ReasonCode)
	require.Equal(t, []any{model.MerchantOutletNotActiveDecisionReason}, auditEvent.Data.Metadata["reason_codes"])
	require.Equal(t, customerProfile.ID.String(), auditEvent.Data.Metadata["customer_id"])
	require.Equal(t, externalSubjectID.String(), auditEvent.Data.Metadata["identity_subject_id"])
	require.Equal(t, merchantProfile.ID.String(), auditEvent.Data.Metadata["merchant_profile_id"])
	require.Equal(t, merchantProfile.ExternalMerchantID.String(), auditEvent.Data.Metadata["external_merchant_id"])
	require.Equal(t, branch.ID.String(), auditEvent.Data.Metadata["merchant_outlet_id"])
	require.Equal(t, branch.ExternalOutletID.String(), auditEvent.Data.Metadata["external_outlet_id"])
	require.Equal(t, string(model.SystemDecisionActorType), fmt.Sprint(auditEvent.Data.Metadata["decision_actor_type"]))
	_, hasInstallmentIDs := auditEvent.Data.Metadata["installment_ids"]
	require.False(t, hasInstallmentIDs)
	_, hasInstallmentCount := auditEvent.Data.Metadata["installment_count"]
	require.False(t, hasInstallmentCount)
	for _, change := range auditEvent.Data.Changes {
		require.NotEqual(t, "installments.status", change.Field)
	}
}

func TestCreate_Approved_CreatesInstallmentsAndAudit(t *testing.T) {
	t.Parallel()

	ctx := testRequestContext()
	now := time.Date(
		2026,
		7,
		30,
		12,
		0,
		0,
		0,
		time.UTC,
	)
	deps := newCreateDeps(t, now)
	externalSubjectID, posGpsID, customerProfile, merchantProfile, branch, creditAccount := eligibleFixtures(now)
	decisionID := model.DecisionID(uuid.New())
	expiresAt := now.Add(checkoutv1.New().Terms().DecisionTTL)

	deps.expectPeekOutlet(t, ctx, posGpsID, branch, nil)
	deps.expectConnTx(ctx)
	deps.expectTxBindings()
	deps.decisionTx.EXPECT().GetByIdempotencyKey(ctx, testifymock.Anything).
		Return(model.Decision{}, cerr.ResourceNotFound(errors.New("missing"))).Once()
	deps.customerProfileTx.EXPECT().LockByExternalSubjectID(ctx, externalSubjectID).Return(customerProfile, nil).Once()
	deps.merchantOutletTx.EXPECT().LockByPosGpsID(ctx, posGpsID).Return(branch, nil).Once()
	deps.merchantProfileTx.EXPECT().LockByMerchantID(ctx, branch.ExternalMerchantID).Return(merchantProfile, nil).Once()
	deps.expectMerchantCreditKindEnabled(ctx, merchantProfile.ID, model.PayInInstallmentsCreditKind)
	deps.creditAccountTx.EXPECT().GetByCustomerIDAndCurrency(
		ctx, customerProfile.ID, model.IRRCurrency,
	).Return(creditAccount, nil).Once()

	deps.decisionTx.EXPECT().Create(
		ctx,
		model.ContractApprovalDecisionType,
		model.CheckoutKeyDecisionTargetType,
		testifymock.Anything,
		model.ApprovedDecisionOutcome,
		[]string{model.ApprovedFullFinancingDecisionReason},
		"checkout_contract_approval",
		"v1",
		model.IRJurisdiction,
		model.SystemDecisionActorType,
		(*uuid.UUID)(nil),
		(*model.DecisionID)(nil),
		(*time.Time)(nil),
		testifymock.Anything,
		now,
		now,
		testifymock.Anything,
		testifymock.Anything,
	).Return(model.Decision{
		ID:             decisionID,
		Type:           model.ContractApprovalDecisionType,
		Outcome:        model.ApprovedDecisionOutcome,
		ReasonCodes:    []string{model.ApprovedFullFinancingDecisionReason},
		DecidedAt:      now,
		PolicyID:       "checkout_contract_approval",
		PolicyVersion:  "v1",
		ActorType:      model.SystemDecisionActorType,
		IdempotencyKey: "checkout-key",
		ExpiresAt:      &expiresAt,
	}, nil).Once()

	allocation := model.CheckoutDecisionAllocation{
		DecisionID:                  decisionID,
		CheckoutKey:                 "checkout-key",
		CustomerID:                  customerProfile.ID,
		MerchantProfileID:           merchantProfile.ID,
		MerchantOutletID:            &branch.ID,
		RequestedAmountMinor:        100_000,
		ApprovedFinancedAmountMinor: 100_000,
		UpfrontAmountMinor:          0,
		AvailableCreditMinor:        500_000,
		Currency:                    model.IRRCurrency,
		InstallmentCount:            4,
		FinancingPlanCode:           "pay_in_4_upfront",
		ExpiresAt:                   expiresAt,
	}
	deps.allocationTx.EXPECT().Create(
		ctx,
		decisionID,
		"checkout-key",
		customerProfile.ID,
		merchantProfile.ID,
		&branch.ID,
		model.POSPurchaseChannel,
		posGpsID.UUID(),
		(*string)(nil),
		uint64(100_000),
		uint64(100_000),
		uint64(0),
		uint64(500_000),
		model.IRRCurrency,
		4,
		testifymock.Anything,
		testifymock.Anything,
		"checkout_full_financing_only",
		"v1",
		testifymock.Anything,
		now,
	).Return(allocation, nil).Once()

	installments := expectOfferedInstallments(
		t,
		deps,
		ctx,
		decisionID,
		allocation,
		now,
	)
	auditEvent := deps.expectAuditOutbox(
		t,
		ctx,
		"audit-approved",
		decisionID,
		externalSubjectID,
		audit.SucceededOutcome,
	)

	output, err := deps.newUseCase(t).Create(ctx, decisionuc.CreateInput{
		CheckoutKey:       "checkout-key",
		ExternalSubjectID: externalSubjectID,
		PurchaseContext: decisionuc.PurchaseContext{
			Channel:          model.POSPurchaseChannel,
			ExternalPosGpsID: posGpsID,
		},
		CreditKind:           model.PayInInstallmentsCreditKind,
		RequestedAmountMinor: 100_000,
		Currency:             model.IRRCurrency,
	})
	require.NoError(t, err)
	require.Equal(t, decisionuc.CreateResultCreated, output.Result)
	require.Equal(t, model.ApprovedDecisionOutcome, output.Decision.Outcome)
	require.NotNil(t, output.InstallmentOffer)
	require.Equal(t, 4, output.InstallmentOffer.InstallmentCount)
	require.Len(t, output.InstallmentOffer.Installments, 4)
	require.Equal(t, installments[0].ID, output.InstallmentOffer.Installments[0].ID)
	require.Equal(t, model.OfferedInstallmentStatus, output.InstallmentOffer.Installments[0].Status)
	require.Equal(t, installments[0].TotalAmountMinor, output.InstallmentOffer.PayableNowAmountMinor)
	reasons := deps.policyStore.Reasons()
	require.Len(t, reasons, 1)
	require.Equal(t, "passed", reasons[0].Outcome)
	assertCheckoutProvenance(
		t,
		deps.policyStore,
		reasons[0],
		now,
		6,
	)

	require.Equal(t, model.ApprovedFullFinancingDecisionReason, *auditEvent.Data.ReasonCode)
	require.Equal(t, []any{model.ApprovedFullFinancingDecisionReason}, auditEvent.Data.Metadata["reason_codes"])
	require.Equal(t, customerProfile.ID.String(), auditEvent.Data.Metadata["customer_id"])
	require.Equal(t, externalSubjectID.String(), auditEvent.Data.Metadata["identity_subject_id"])
	require.Equal(t, merchantProfile.ID.String(), auditEvent.Data.Metadata["merchant_profile_id"])
	require.Equal(t, merchantProfile.ExternalMerchantID.String(), auditEvent.Data.Metadata["external_merchant_id"])
	require.Equal(t, branch.ID.String(), auditEvent.Data.Metadata["merchant_outlet_id"])
	require.Equal(t, branch.ExternalOutletID.String(), auditEvent.Data.Metadata["external_outlet_id"])
	require.Equal(t, string(model.SystemDecisionActorType), fmt.Sprint(auditEvent.Data.Metadata["decision_actor_type"]))
	require.EqualValues(t, 4, auditEvent.Data.Metadata["installment_count"])
	ids, ok := auditEvent.Data.Metadata["installment_ids"].([]any)
	require.True(t, ok)
	require.Len(t, ids, 4)
	require.Equal(t, installments[0].ID.String(), ids[0])
	require.Equal(t, installments[0].ID.String(), auditEvent.Data.Metadata["first_installment_id"])
	require.Equal(t, string(model.OfferedInstallmentStatus), fmt.Sprint(auditEvent.Data.Metadata["offered_installment_status"]))
	require.Len(t, auditEvent.Data.Changes, 4)
	require.Equal(t, "decision.outcome", auditEvent.Data.Changes[0].Field)
	require.Equal(t, "decision.approved_financed_amount_minor", auditEvent.Data.Changes[1].Field)
	require.Equal(t, "decision.upfront_amount_minor", auditEvent.Data.Changes[2].Field)
	require.Equal(t, "installments.status", auditEvent.Data.Changes[3].Field)
	require.Equal(t, string(model.OfferedInstallmentStatus), fmt.Sprint(auditEvent.Data.Changes[3].After))
}

func TestCreate_InstallmentCreateFailure_RollsBack(t *testing.T) {
	t.Parallel()

	ctx := testRequestContext()
	now := time.Date(
		2026,
		7,
		30,
		12,
		0,
		0,
		0,
		time.UTC,
	)
	deps := newCreateDeps(t, now)
	externalSubjectID, posGpsID, customerProfile, merchantProfile, branch, creditAccount := eligibleFixtures(now)
	decisionID := model.DecisionID(uuid.New())

	deps.expectPeekOutlet(t, ctx, posGpsID, branch, nil)
	deps.expectConnTx(ctx)
	deps.expectTxBindings()
	deps.decisionTx.EXPECT().GetByIdempotencyKey(ctx, testifymock.Anything).
		Return(model.Decision{}, cerr.ResourceNotFound(errors.New("missing"))).Once()
	deps.customerProfileTx.EXPECT().LockByExternalSubjectID(ctx, externalSubjectID).Return(customerProfile, nil).Once()
	deps.merchantOutletTx.EXPECT().LockByPosGpsID(ctx, posGpsID).Return(branch, nil).Once()
	deps.merchantProfileTx.EXPECT().LockByMerchantID(ctx, branch.ExternalMerchantID).Return(merchantProfile, nil).Once()
	deps.expectMerchantCreditKindEnabled(ctx, merchantProfile.ID, model.PayInInstallmentsCreditKind)
	deps.creditAccountTx.EXPECT().GetByCustomerIDAndCurrency(
		ctx, customerProfile.ID, model.IRRCurrency,
	).Return(creditAccount, nil).Once()

	deps.decisionTx.EXPECT().Create(
		ctx,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		model.ApprovedDecisionOutcome,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
	).Return(model.Decision{
		ID: decisionID, Outcome: model.ApprovedDecisionOutcome,
		ReasonCodes: []string{model.ApprovedFullFinancingDecisionReason},
		PolicyID:    "checkout_contract_approval", PolicyVersion: "v1",
	}, nil).Once()

	deps.allocationTx.EXPECT().Create(
		ctx,
		decisionID,
		"checkout-key",
		customerProfile.ID,
		merchantProfile.ID,
		&branch.ID,
		model.POSPurchaseChannel,
		posGpsID.UUID(),
		(*string)(nil),
		uint64(100_000),
		uint64(100_000),
		uint64(0),
		uint64(500_000),
		model.IRRCurrency,
		4,
		testifymock.Anything,
		testifymock.Anything,
		"checkout_full_financing_only",
		"v1",
		testifymock.Anything,
		now,
	).Return(model.CheckoutDecisionAllocation{
		DecisionID: decisionID, CustomerID: customerProfile.ID,
		MerchantProfileID: merchantProfile.ID, MerchantOutletID: &branch.ID,
		PurchaseChannel:      model.POSPurchaseChannel,
		PurchaseSourceID:     posGpsID.UUID(),
		RequestedAmountMinor: 100_000, ApprovedFinancedAmountMinor: 100_000,
		Currency: model.IRRCurrency, InstallmentCount: 4,
		FinancingPlanCode: "pay_in_4_upfront",
	}, nil).Once()

	deps.installmentTx.EXPECT().Create(
		ctx,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
	).Return(model.Installment{}, cerr.InternalError(errors.New("installment insert failed"))).Once()

	_, err := deps.newUseCase(t).Create(ctx, decisionuc.CreateInput{
		CheckoutKey:       "checkout-key",
		ExternalSubjectID: externalSubjectID,
		PurchaseContext: decisionuc.PurchaseContext{
			Channel:          model.POSPurchaseChannel,
			ExternalPosGpsID: posGpsID,
		},
		CreditKind:           model.PayInInstallmentsCreditKind,
		RequestedAmountMinor: 100_000,
		Currency:             model.IRRCurrency,
	})
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeInternalError))
}

func TestCreate_IdempotentReplay_ReturnsPersistedInstallments(t *testing.T) {
	t.Parallel()

	ctx := testRequestContext()
	now := time.Date(
		2026,
		7,
		30,
		12,
		0,
		0,
		0,
		time.UTC,
	)
	deps := newCreateDeps(t, now)
	externalSubjectID, posGpsID, customerProfile, merchantProfile, branch, _ := eligibleFixtures(now)
	decisionID := model.DecisionID(uuid.New())
	expiresAt := now.Add(15 * time.Minute)

	uc := deps.newUseCase(t)
	fingerprint, err := decisionuc.CheckoutFingerprintForTest(
		uc,
		"checkout-key",
		externalSubjectID,
		decisionuc.PurchaseContext{Channel: model.POSPurchaseChannel, ExternalPosGpsID: posGpsID},
		100_000,
		"IRR",
		"checkout_contract_approval",
		"v1",
	)
	require.NoError(t, err)

	deps.expectPeekReplay(t, ctx)
	deps.expectConnTx(ctx)
	deps.expectTxBindings()
	deps.decisionTx.EXPECT().GetByIdempotencyKey(ctx, "checkout-key").
		Return(model.Decision{
			ID: decisionID, Outcome: model.ApprovedDecisionOutcome,
			ReasonCodes:            []string{model.ApprovedFullFinancingDecisionReason},
			IdempotencyFingerprint: fingerprint,
			PolicyID:               "checkout_contract_approval", PolicyVersion: "v1",
		}, nil).Twice()

	allocation := model.CheckoutDecisionAllocation{
		DecisionID: decisionID, CustomerID: customerProfile.ID,
		MerchantProfileID: merchantProfile.ID, MerchantOutletID: &branch.ID,
		PurchaseChannel:      model.POSPurchaseChannel,
		PurchaseSourceID:     posGpsID.UUID(),
		RequestedAmountMinor: 100_000, ApprovedFinancedAmountMinor: 100_000,
		AvailableCreditMinor: 500_000, Currency: model.IRRCurrency,
		InstallmentCount: 4, FinancingPlanCode: "pay_in_4_upfront",
		ExpiresAt: expiresAt,
	}
	deps.allocationTx.EXPECT().GetByDecisionID(ctx, decisionID).Return(allocation, nil).Once()

	installments := []model.Installment{{
		ID: model.InstallmentID(uuid.New()), DecisionID: decisionID, InstallmentOrder: 1,
		CustomerID: customerProfile.ID, MerchantProfileID: merchantProfile.ID,
		MerchantOutletID: &branch.ID, Currency: model.IRRCurrency,
		PrincipalAmountMinor: 25_000, TotalAmountMinor: 25_000,
		Status: model.OfferedInstallmentStatus,
	}, {
		ID: model.InstallmentID(uuid.New()), DecisionID: decisionID, InstallmentOrder: 2,
		CustomerID: customerProfile.ID, MerchantProfileID: merchantProfile.ID,
		MerchantOutletID: &branch.ID, Currency: model.IRRCurrency,
		PrincipalAmountMinor: 25_000, TotalAmountMinor: 25_000,
		Status: model.OfferedInstallmentStatus,
	}, {
		ID: model.InstallmentID(uuid.New()), DecisionID: decisionID, InstallmentOrder: 3,
		CustomerID: customerProfile.ID, MerchantProfileID: merchantProfile.ID,
		MerchantOutletID: &branch.ID, Currency: model.IRRCurrency,
		PrincipalAmountMinor: 25_000, TotalAmountMinor: 25_000,
		Status: model.OfferedInstallmentStatus,
	}, {
		ID: model.InstallmentID(uuid.New()), DecisionID: decisionID, InstallmentOrder: 4,
		CustomerID: customerProfile.ID, MerchantProfileID: merchantProfile.ID,
		MerchantOutletID: &branch.ID, Currency: model.IRRCurrency,
		PrincipalAmountMinor: 25_000, TotalAmountMinor: 25_000,
		Status: model.OfferedInstallmentStatus,
	}}
	deps.installmentTx.EXPECT().ListByDecisionID(ctx, decisionID).Return(installments, nil).Once()
	deps.installmentChargeTx.EXPECT().ListByInstallmentIDs(ctx, testifymock.Anything).
		Return([]model.InstallmentCharge{}, nil).Once()

	output, err := uc.Create(ctx, decisionuc.CreateInput{
		CheckoutKey:       "checkout-key",
		ExternalSubjectID: externalSubjectID,
		PurchaseContext: decisionuc.PurchaseContext{
			Channel:          model.POSPurchaseChannel,
			ExternalPosGpsID: posGpsID,
		},
		CreditKind:           model.PayInInstallmentsCreditKind,
		RequestedAmountMinor: 100_000,
		Currency:             model.IRRCurrency,
	})
	require.NoError(t, err)
	require.Equal(t, decisionuc.CreateResultAlreadyExists, output.Result)
	require.NotNil(t, output.InstallmentOffer)
	require.Equal(t, installments[0].ID, output.InstallmentOffer.Installments[0].ID)
	require.Equal(t, []string{model.ApprovedFullFinancingDecisionReason}, output.Decision.ReasonCodes)
}

func TestCreate_DeniedIdempotentReplay_ReturnsPersistedAvailableCredit(t *testing.T) {
	t.Parallel()

	ctx := testRequestContext()
	now := time.Date(
		2026,
		7,
		30,
		12,
		0,
		0,
		0,
		time.UTC,
	)
	deps := newCreateDeps(t, now)
	externalSubjectID := model.ExternalSubjectID(uuid.New())
	posGpsID := model.ExternalPosGpsID(uuid.New())
	decisionID := model.DecisionID(uuid.New())
	expiresAt := now.Add(15 * time.Minute)

	uc := deps.newUseCase(t)
	fingerprint, err := decisionuc.CheckoutFingerprintForTest(
		uc,
		"checkout-key",
		externalSubjectID,
		decisionuc.PurchaseContext{Channel: model.POSPurchaseChannel, ExternalPosGpsID: posGpsID},
		100_000,
		"IRR",
		"checkout_contract_approval",
		"v1",
	)
	require.NoError(t, err)

	deps.expectPeekReplay(t, ctx)
	deps.expectConnTx(ctx)
	deps.expectTxBindings()
	deps.decisionTx.EXPECT().GetByIdempotencyKey(ctx, "checkout-key").Return(model.Decision{
		ID:                     decisionID,
		Outcome:                model.DeniedDecisionOutcome,
		ReasonCodes:            []string{model.RequestedAmountExceedsMerchantLimitDecisionReason},
		IdempotencyFingerprint: fingerprint,
		PolicyID:               "checkout_contract_approval",
		PolicyVersion:          "v1",
		ExpiresAt:              &expiresAt,
	}, nil).Twice()
	deps.allocationTx.EXPECT().GetByDecisionID(ctx, decisionID).Return(model.CheckoutDecisionAllocation{
		DecisionID:           decisionID,
		CheckoutKey:          "checkout-key",
		RequestedAmountMinor: 100_000,
		AvailableCreditMinor: 350_000,
		Currency:             model.IRRCurrency,
		InstallmentCount:     4,
		FinancingPlanCode:    "pay_in_4_upfront",
		ExpiresAt:            expiresAt,
	}, nil).Once()

	output, err := uc.Create(ctx, decisionuc.CreateInput{
		CheckoutKey:       "checkout-key",
		ExternalSubjectID: externalSubjectID,
		PurchaseContext: decisionuc.PurchaseContext{
			Channel:          model.POSPurchaseChannel,
			ExternalPosGpsID: posGpsID,
		},
		CreditKind:           model.PayInInstallmentsCreditKind,
		RequestedAmountMinor: 100_000,
		Currency:             model.IRRCurrency,
	})
	require.NoError(t, err)
	require.Equal(t, decisionuc.CreateResultAlreadyExists, output.Result)
	require.Equal(t, uint64(350_000), output.AvailableCreditMinor)
	require.Equal(t, uint64(100_000), output.RequestedAmountMinor)
	require.Equal(t, model.IRRCurrency, output.Currency)
	require.Equal(t, &expiresAt, output.ExpiresAt)
	require.Nil(t, output.InstallmentOffer)
}

func TestCreate_ChangedBranch_IdempotencyConflict(t *testing.T) {
	t.Parallel()

	ctx := testRequestContext()
	now := time.Date(
		2026,
		7,
		30,
		12,
		0,
		0,
		0,
		time.UTC,
	)
	deps := newCreateDeps(t, now)
	externalSubjectID, posGpsID, _, _, _, _ := eligibleFixtures(now)
	otherBranchID := uuid.New()

	uc := deps.newUseCase(t)
	storedFingerprint, err := decisionuc.CheckoutFingerprintForTest(
		uc,
		"checkout-key",
		externalSubjectID,
		decisionuc.PurchaseContext{Channel: model.POSPurchaseChannel, ExternalPosGpsID: model.ExternalPosGpsID(otherBranchID)},
		100_000,
		"IRR",
		"checkout_contract_approval",
		"v1",
	)
	require.NoError(t, err)

	deps.expectPeekReplay(t, ctx)
	deps.expectConnTx(ctx)
	deps.expectTxBindings()
	deps.decisionTx.EXPECT().GetByIdempotencyKey(ctx, "checkout-key").
		Return(model.Decision{
			ID: model.DecisionID(uuid.New()), Outcome: model.ApprovedDecisionOutcome,
			IdempotencyFingerprint: storedFingerprint,
			PolicyID:               "checkout_contract_approval",
			PolicyVersion:          "v1",
		}, nil).Twice()

	_, err = uc.Create(ctx, decisionuc.CreateInput{
		CheckoutKey:       "checkout-key",
		ExternalSubjectID: externalSubjectID,
		PurchaseContext: decisionuc.PurchaseContext{
			Channel:          model.POSPurchaseChannel,
			ExternalPosGpsID: posGpsID,
		},
		CreditKind:           model.PayInInstallmentsCreditKind,
		RequestedAmountMinor: 100_000,
		Currency:             model.IRRCurrency,
	})
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict))
}

func TestCreate_OriginationDisabled_FailsClosedBeforePersist(t *testing.T) {
	t.Parallel()

	ctx := testRequestContext()
	now := time.Date(
		2026,
		7,
		30,
		12,
		0,
		0,
		0,
		time.UTC,
	)
	deps := newCreateDeps(t, now)
	externalSubjectID, posGpsID, customerProfile, merchantProfile, branch, _ := eligibleFixtures(now)
	merchantProfile.Jurisdiction = model.Jurisdiction("TR")

	deps.expectPeekOutlet(t, ctx, posGpsID, branch, nil)
	deps.expectConnTx(ctx)
	deps.expectTxBindings()
	deps.decisionTx.EXPECT().GetByIdempotencyKey(ctx, testifymock.Anything).
		Return(model.Decision{}, cerr.ResourceNotFound(errors.New("missing"))).Once()
	deps.customerProfileTx.EXPECT().LockByExternalSubjectID(ctx, externalSubjectID).Return(customerProfile, nil).Once()
	deps.merchantOutletTx.EXPECT().LockByPosGpsID(ctx, posGpsID).Return(branch, nil).Once()
	deps.merchantProfileTx.EXPECT().LockByMerchantID(ctx, branch.ExternalMerchantID).Return(merchantProfile, nil).Once()
	// Origination is rejected before merchant product eligibility is consulted.

	_, err := deps.newUseCase(t).Create(ctx, decisionuc.CreateInput{
		CheckoutKey:       "checkout-key",
		ExternalSubjectID: externalSubjectID,
		PurchaseContext: decisionuc.PurchaseContext{
			Channel:          model.POSPurchaseChannel,
			ExternalPosGpsID: posGpsID,
		},
		CreditKind:           model.PayInInstallmentsCreditKind,
		RequestedAmountMinor: 100_000,
		Currency:             model.IRRCurrency,
	})
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeInternalError))
	require.False(t, cerr.IsCode(err, cerr.CodeInvalidArgument))
}

func TestCreate_IdempotentReplay_AfterOriginationDisabled(t *testing.T) {
	t.Parallel()

	ctx := testRequestContext()
	now := time.Date(
		2026,
		7,
		30,
		12,
		0,
		0,
		0,
		time.UTC,
	)
	deps := newCreateDeps(t, now)
	blocked := mock.NewOriginationJurisdictions(t)
	deps.jurisdictions = blocked
	externalSubjectID, posGpsID, customerProfile, merchantProfile, branch, _ := eligibleFixtures(now)
	decisionID := model.DecisionID(uuid.New())
	expiresAt := now.Add(15 * time.Minute)

	uc := deps.newUseCase(t)
	fingerprint, err := decisionuc.CheckoutFingerprintForTest(
		uc,
		"checkout-key",
		externalSubjectID,
		decisionuc.PurchaseContext{Channel: model.POSPurchaseChannel, ExternalPosGpsID: posGpsID},
		100_000,
		"IRR",
		"checkout_contract_approval",
		"v1",
	)
	require.NoError(t, err)

	deps.expectPeekReplay(t, ctx)
	deps.expectConnTx(ctx)
	deps.expectTxBindings()
	deps.decisionTx.EXPECT().GetByIdempotencyKey(ctx, "checkout-key").
		Return(model.Decision{
			ID: decisionID, Outcome: model.ApprovedDecisionOutcome,
			ReasonCodes:            []string{model.ApprovedFullFinancingDecisionReason},
			IdempotencyFingerprint: fingerprint,
			PolicyID:               "checkout_contract_approval", PolicyVersion: "v1",
		}, nil).Twice()

	allocation := model.CheckoutDecisionAllocation{
		DecisionID: decisionID, CustomerID: customerProfile.ID,
		MerchantProfileID: merchantProfile.ID, MerchantOutletID: &branch.ID,
		PurchaseChannel:      model.POSPurchaseChannel,
		PurchaseSourceID:     posGpsID.UUID(),
		RequestedAmountMinor: 100_000, ApprovedFinancedAmountMinor: 100_000,
		AvailableCreditMinor: 500_000, Currency: model.IRRCurrency,
		InstallmentCount: 4, FinancingPlanCode: "pay_in_4_upfront",
		ExpiresAt: expiresAt,
	}
	deps.allocationTx.EXPECT().GetByDecisionID(ctx, decisionID).Return(allocation, nil).Once()

	installments := []model.Installment{{
		ID: model.InstallmentID(uuid.New()), DecisionID: decisionID, InstallmentOrder: 1,
		CustomerID: customerProfile.ID, MerchantProfileID: merchantProfile.ID,
		MerchantOutletID: &branch.ID, Currency: model.IRRCurrency,
		PrincipalAmountMinor: 25_000, TotalAmountMinor: 25_000,
		Status: model.OfferedInstallmentStatus,
	}, {
		ID: model.InstallmentID(uuid.New()), DecisionID: decisionID, InstallmentOrder: 2,
		CustomerID: customerProfile.ID, MerchantProfileID: merchantProfile.ID,
		MerchantOutletID: &branch.ID, Currency: model.IRRCurrency,
		PrincipalAmountMinor: 25_000, TotalAmountMinor: 25_000,
		Status: model.OfferedInstallmentStatus,
	}, {
		ID: model.InstallmentID(uuid.New()), DecisionID: decisionID, InstallmentOrder: 3,
		CustomerID: customerProfile.ID, MerchantProfileID: merchantProfile.ID,
		MerchantOutletID: &branch.ID, Currency: model.IRRCurrency,
		PrincipalAmountMinor: 25_000, TotalAmountMinor: 25_000,
		Status: model.OfferedInstallmentStatus,
	}, {
		ID: model.InstallmentID(uuid.New()), DecisionID: decisionID, InstallmentOrder: 4,
		CustomerID: customerProfile.ID, MerchantProfileID: merchantProfile.ID,
		MerchantOutletID: &branch.ID, Currency: model.IRRCurrency,
		PrincipalAmountMinor: 25_000, TotalAmountMinor: 25_000,
		Status: model.OfferedInstallmentStatus,
	}}
	deps.installmentTx.EXPECT().ListByDecisionID(ctx, decisionID).Return(installments, nil).Once()
	deps.installmentChargeTx.EXPECT().ListByInstallmentIDs(ctx, testifymock.Anything).
		Return([]model.InstallmentCharge{}, nil).Once()

	output, err := uc.Create(ctx, decisionuc.CreateInput{
		CheckoutKey:       "checkout-key",
		ExternalSubjectID: externalSubjectID,
		PurchaseContext: decisionuc.PurchaseContext{
			Channel:          model.POSPurchaseChannel,
			ExternalPosGpsID: posGpsID,
		},
		CreditKind:           model.PayInInstallmentsCreditKind,
		RequestedAmountMinor: 100_000,
		Currency:             model.IRRCurrency,
	})
	require.NoError(t, err)
	require.Equal(t, decisionuc.CreateResultAlreadyExists, output.Result)
	require.NotNil(t, output.InstallmentOffer)
}

type orderCreditGuard struct {
	calls   []string
	blocked purchasegate.Reason
	err     error
}

func (g *orderCreditGuard) LockCreditOwnerForCheckout(
	context.Context,
	repo.Tx,
	model.ExternalSubjectID,
) error {
	g.calls = append(g.calls, "lock")

	return nil
}

func (g *orderCreditGuard) AssertNewCreditAllowed(
	context.Context,
	repo.Tx,
	model.CustomerID,
	model.Currency,
	time.Time,
) error {
	g.calls = append(g.calls, "assert")

	if g.err != nil {
		return g.err
	}

	return purchasegate.NewBlockedError(g.blocked)
}

func TestCreate_LocksCreditOwnerBeforePurchaseGate(t *testing.T) {
	t.Parallel()
	assertCreateGuardDenial(t, false)
}

func TestCreate_DeniedByCollectionsStoresBothPolicySelections(t *testing.T) {
	t.Parallel()
	assertCreateGuardDenial(t, true)
}

func assertCreateGuardDenial(t *testing.T, historical bool) {
	t.Helper()
	ctx := testRequestContext()
	now := time.Date(2026, 7, 30, 12, 0, 0, 0, time.UTC)
	deps := newCreateDeps(t, now)
	guard := &orderCreditGuard{blocked: purchasegate.ReasonMembershipSuspended}
	reason := model.CreditScopePurchaseBlockedDecisionReason
	if historical {
		reason = model.CollectionsDefaultBlocksNewCreditDecisionReason
	}

	externalSubjectID, posGpsID, customerProfile, merchantProfile, branch, _ := eligibleFixtures(now)
	decisionID := model.DecisionID(uuid.New())
	expiresAt := now.Add(checkoutv1.New().Terms().DecisionTTL)

	deps.expectPeekOutlet(t, ctx, posGpsID, branch, nil)
	deps.expectConnTx(ctx)
	deps.expectTxBindings()
	deps.decisionTx.EXPECT().GetByIdempotencyKey(ctx, testifymock.Anything).
		Return(model.Decision{}, cerr.ResourceNotFound(errors.New("missing"))).Once()
	deps.customerProfileTx.EXPECT().LockByExternalSubjectID(ctx, externalSubjectID).Return(customerProfile, nil).Once()
	deps.merchantOutletTx.EXPECT().LockByPosGpsID(ctx, posGpsID).Return(branch, nil).Once()
	deps.merchantProfileTx.EXPECT().LockByMerchantID(ctx, branch.ExternalMerchantID).Return(merchantProfile, nil).Once()
	deps.expectMerchantCreditKindEnabled(ctx, merchantProfile.ID, model.PayInInstallmentsCreditKind)
	deps.creditAccountTx.EXPECT().GetByCustomerIDAndCurrency(
		ctx, customerProfile.ID, model.IRRCurrency,
	).Return(model.CreditAccount{}, cerr.ResourceNotFound(errors.New("no credit account"))).Once()
	deps.decisionTx.EXPECT().Create(
		ctx,
		model.ContractApprovalDecisionType,
		model.CheckoutKeyDecisionTargetType,
		testifymock.Anything,
		model.DeniedDecisionOutcome,
		[]string{reason},
		testifymock.Anything,
		testifymock.Anything,
		model.IRJurisdiction,
		model.SystemDecisionActorType,
		(*uuid.UUID)(nil),
		(*model.DecisionID)(nil),
		(*time.Time)(nil),
		testifymock.Anything,
		now,
		now,
		testifymock.Anything,
		testifymock.Anything,
	).Return(model.Decision{
		ID:             decisionID,
		Type:           model.ContractApprovalDecisionType,
		Outcome:        model.DeniedDecisionOutcome,
		ReasonCodes:    []string{reason},
		PolicyID:       "checkout_contract_approval",
		PolicyVersion:  "v1",
		DecidedAt:      now,
		IdempotencyKey: "checkout-key",
		ExpiresAt:      &expiresAt,
	}, nil).Once()
	deps.allocationTx.EXPECT().Create(
		ctx,
		decisionID,
		"checkout-key",
		customerProfile.ID,
		merchantProfile.ID,
		&branch.ID,
		model.POSPurchaseChannel,
		posGpsID.UUID(),
		(*string)(nil),
		uint64(100_000),
		uint64(0),
		uint64(0),
		uint64(0),
		model.IRRCurrency,
		4,
		testifymock.Anything,
		testifymock.Anything,
		"checkout_full_financing_only",
		"v1",
		expiresAt,
		now,
	).Return(model.CheckoutDecisionAllocation{
		DecisionID:           decisionID,
		CheckoutKey:          "checkout-key",
		CustomerID:           customerProfile.ID,
		MerchantProfileID:    merchantProfile.ID,
		MerchantOutletID:     &branch.ID,
		PurchaseChannel:      model.POSPurchaseChannel,
		PurchaseSourceID:     posGpsID.UUID(),
		RequestedAmountMinor: 100_000,
		AvailableCreditMinor: 0,
		Currency:             model.IRRCurrency,
		InstallmentCount:     4,
		FinancingPlanCode:    "pay_in_4_upfront",
		ExpiresAt:            expiresAt,
	}, nil).Once()
	deps.expectAuditOutbox(t, ctx, "audit-scope-denied", decisionID, externalSubjectID, audit.DeniedOutcome)

	useCase := deps.newUseCaseWithCreditGuard(t, guard)
	var openingID model.DecisionID
	var historicalAssignment string
	if historical {
		p, evidence, err := deps.policyRuntime.CurrentCollectionsWithEvidence(ctx, nil, time.UTC)
		require.NoError(t, err)
		historicalAssignment = evidence.Selection.Selected[0].AssignmentID
		openingID = model.DecisionID(uuid.New())
		require.NoError(t, deps.policyRuntime.RecordSelectionEvidence(ctx, nil, model.Decision{
			ID: openingID, PolicyID: p.ID(), PolicyVersion: p.Version(), DecidedAt: now,
			ReasonCodes: []string{model.CollectionsDefaultEligibilityReachedDecisionReason},
		}, evidence))
		guard.err = policymanagementuc.WithHistoricalEvidence(cerr.Conflict(errors.New("prior collections restriction")), policymanagementuc.HistoricalEvidence{
			Family:  "collections",
			Sources: []policymanagementuc.HistoricalEvidenceSource{{DecisionID: openingID}},
		})
	}

	output, err := useCase.Create(ctx, decisionuc.CreateInput{
		CheckoutKey:       "checkout-key",
		ExternalSubjectID: externalSubjectID,
		PurchaseContext: decisionuc.PurchaseContext{
			Channel:          model.POSPurchaseChannel,
			ExternalPosGpsID: posGpsID,
		},
		CreditKind:           model.PayInInstallmentsCreditKind,
		RequestedAmountMinor: 100_000,
		Currency:             model.IRRCurrency,
	})
	require.NoError(t, err)
	require.Equal(t, model.DeniedDecisionOutcome, output.Decision.Outcome)
	require.Equal(t, []string{reason}, output.Decision.ReasonCodes)
	require.Equal(t, []string{"lock", "assert"}, guard.calls)
	rows := deps.policyStore.Reasons()
	if historical {
		require.Len(t, rows, 2)
		last := rows[1]
		require.Equal(t, decisionID, last.DecisionID)
		require.Equal(t, "failed", last.Outcome)
		require.Equal(t, "checkout", last.RuleCode)
		require.Contains(t, string(last.Evidence), openingID.String())
		require.Contains(t, string(last.Evidence), historicalAssignment)
		require.Contains(t, string(last.Evidence), `"family":"collections"`)
	} else {
		require.Len(t, rows, 1)
	}
}

func mustTestJurisdictions(t *testing.T) *domaincapability.Jurisdictions {
	t.Helper()

	caps, err := domaincapability.NewJurisdictions([]model.Jurisdiction{model.IRJurisdiction})
	require.NoError(t, err)

	return caps
}

// assertCheckoutProvenance inspects what the business entry point actually
// passed to persistence, not just how a standalone Evidence helper formats it.
func assertCheckoutProvenance(t *testing.T, store *managedpolicyfixture.Store, row model.DecisionReason, now time.Time, policyCount int) {
	t.Helper()
	var document struct {
		ReasonCodes []string `json:"reason_codes"`
		Policies    []struct {
			Family          string   `json:"family"`
			ScopePrecedence []string `json:"scope_precedence"`
			Selected        []struct {
				AssignmentID     string `json:"assignment_id"`
				PolicyID         string `json:"policy_id"`
				Scope            string `json:"scope"`
				EvaluatorVersion string `json:"evaluator_version"`
			} `json:"selected"`
			Facts map[string]any `json:"facts"`
		} `json:"policies"`
	}
	require.NoError(t, json.Unmarshal(row.Evidence, &document))
	require.Equal(t, []string{row.Code}, document.ReasonCodes)
	require.Len(t, document.Policies, policyCount)
	require.Equal(t, []string{"credit_owner", "credit_group", "merchant_profile", "global"}, document.Policies[0].ScopePrecedence)
	for _, entry := range document.Policies {
		require.Len(t, entry.Selected, 1)
		selected := entry.Selected[0]
		candidates, err := store.Conn(nil).RuntimeCandidates(
			context.Background(),
			entry.Family,
			"global",
			"*",
			now,
		)
		require.NoError(t, err)
		found := false
		for _, candidate := range candidates {
			if candidate.ID.String() == selected.AssignmentID {
				require.Equal(t, candidate.PolicyID, selected.PolicyID)
				require.Equal(t, candidate.EvaluatorVersion, selected.EvaluatorVersion)
				require.Equal(t, candidate.Scope, selected.Scope)
				found = true
			}
		}

		require.True(t, found, "the recorded assignment must be the one selected from the real fixture catalog")
		if entry.Family == "customer_financing_fee" {
			require.EqualValues(t, 0, entry.Facts["rate_bps"])
			require.EqualValues(t, 0, entry.Facts["fee_amount_minor"])
		}
	}

	require.Equal(t, document.Policies[0].Selected[0].EvaluatorVersion, row.RuleVersion)
}
