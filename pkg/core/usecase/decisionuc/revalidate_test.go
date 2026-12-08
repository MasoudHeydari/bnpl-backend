package decisionuc_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	sha256fingerprint "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/fingerprint/sha256"
	metricsnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/metrics/noop"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/businessrule"
	checkoutcatalog "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/catalog"
	checkoutv2 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v2"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
	"github.com/parstis/bnpl-backend/test/support/managedpolicyfixture"
	"github.com/parstis/bnpl-backend/test/support/merchantversions"
)

func TestRevalidateCheckoutOffer_StillHonorableWhenAvailableCreditDropsButTermsMatch(t *testing.T) {
	t.Parallel()

	h := newRevalidateHarness(t)
	h.wireProfilesAndCredit(150_000) // dropped from 200k snapshot; 100k offer still fits

	got, err := h.uc.RevalidateCheckoutOffer(h.ctx, decisionuc.RevalidateCheckoutOfferInput{
		DecisionID: h.decisionID,
	})
	require.NoError(t, err)
	require.True(t, got.StillHonorable)
}

func TestRevalidateCheckoutOffer_NotHonorableWhenFinancedTermsChange(t *testing.T) {
	t.Parallel()

	h := newRevalidateHarness(t)
	h.wireProfilesAndCredit(80_000) // forces financed 80 + upfront 20

	got, err := h.uc.RevalidateCheckoutOffer(h.ctx, decisionuc.RevalidateCheckoutOfferInput{
		DecisionID: h.decisionID,
	})
	require.NoError(t, err)
	require.False(t, got.StillHonorable)
}

func TestRevalidateCheckoutOffer_UsesPersistedPolicySnapshotNotActiveAssignment(t *testing.T) {
	t.Parallel()

	h := newRevalidateHarness(t)
	h.wireProfilesAndCredit(200_000)

	// Revalidation must not consult the active policy assignment table.
	h.assignment.AssertNotCalled(
		t,
		"Conn",
		testifymock.Anything,
	)
	h.assignment.AssertNotCalled(
		t,
		"Tx",
		testifymock.Anything,
	)

	got, err := h.uc.RevalidateCheckoutOffer(h.ctx, decisionuc.RevalidateCheckoutOfferInput{
		DecisionID: h.decisionID,
	})
	require.NoError(t, err)
	require.True(t, got.StillHonorable)
}

type revalidateHarness struct {
	t            *testing.T
	ctx          context.Context
	now          time.Time
	uc           *decisionuc.UseCase
	pool         *mock.Pool
	conn         *mock.Conn
	tx           *mock.Tx
	decision     *mock.Decision
	decisionTQ   *mock.DecisionTxQueryer
	allocation   *mock.CheckoutDecisionAllocation
	allocationTQ *mock.CheckoutDecisionAllocationTxQueryer
	customer     *mock.CustomerProfile
	customerTQ   *mock.CustomerProfileTxQueryer
	merchant     *mock.MerchantProfile
	merchantTQ   *mock.MerchantProfileTxQueryer
	branch       *mock.MerchantOutlet
	branchTQ     *mock.MerchantOutletTxQueryer
	credit       *mock.CreditAccount
	creditTQ     *mock.CreditAccountProductTxQueryer
	assignment   *mock.PolicyAssignment
	decisionID   model.DecisionID
	customerID   model.CustomerID
	profileID    model.ExternalCustomerID
	merchantPID  model.MerchantProfileID
	merchantID   model.ExternalMerchantID
	branchPID    model.MerchantOutletID
	expires      time.Time
}

func newRevalidateHarness(t *testing.T) *revalidateHarness {
	t.Helper()

	now := time.Date(
		2026,
		10,
		14,
		12,
		0,
		0,
		0,
		time.UTC,
	)
	h := &revalidateHarness{
		t:            t,
		ctx:          context.Background(),
		now:          now,
		pool:         mock.NewPool(t),
		conn:         mock.NewConn(t),
		tx:           mock.NewTx(t),
		decision:     mock.NewDecision(t),
		decisionTQ:   mock.NewDecisionTxQueryer(t),
		allocation:   mock.NewCheckoutDecisionAllocation(t),
		allocationTQ: mock.NewCheckoutDecisionAllocationTxQueryer(t),
		customer:     mock.NewCustomerProfile(t),
		customerTQ:   mock.NewCustomerProfileTxQueryer(t),
		merchant:     mock.NewMerchantProfile(t),
		merchantTQ:   mock.NewMerchantProfileTxQueryer(t),
		branch:       mock.NewMerchantOutlet(t),
		branchTQ:     mock.NewMerchantOutletTxQueryer(t),
		credit:       mock.NewCreditAccount(t),
		creditTQ:     mock.NewCreditAccountProductTxQueryer(t),
		assignment:   mock.NewPolicyAssignment(t),
		decisionID:   model.DecisionID(uuid.New()),
		customerID:   model.CustomerID(uuid.New()),
		profileID:    model.ExternalCustomerID(uuid.New()),
		merchantPID:  model.MerchantProfileID(uuid.New()),
		merchantID:   model.ExternalMerchantID(uuid.New()),
		branchPID:    model.MerchantOutletID(uuid.New()),
		expires:      now.Add(15 * time.Minute),
	}

	installment := mock.NewInstallment(t)
	charge := mock.NewInstallmentCharge(t)
	outbox := mock.NewOutbox(t)
	idGen := mock.NewIdentifierGenerator(t)

	registry, err := checkoutcatalog.NewRegistry()
	require.NoError(t, err)

	uc, err := decisionuc.New(
		h.pool,
		h.decision,
		h.customer,
		h.credit,
		h.merchant,
		h.branch,
		decisionuc.StubMerchantFinancingEligibility(),
		decisionuc.StubMerchantPurchaseChannelEligibility(),
		decisionuc.StubFinancingPlanCatalog(),
		decisionuc.StubAgreementRepo(),
		h.allocation,
		h.assignment,
		installment,
		charge,
		outbox,
		adapterclock.NewFixed(now, time.UTC),
		sha256fingerprint.New(),
		registry,
		checkoutcatalog.DefaultRef(),
		"bnpl.audit.events.v1",
		idGen,
		mustTestJurisdictions(t),
		metricsnoop.New(),
		decisionuc.AllowAllNewCreditUsage{},
		decisionuc.AllowNewCheckoutReference{},
		merchantversions.New(),
		newTestObserver(t),
	)
	require.NoError(t, err)
	require.NoError(t, uc.WithManagedPolicies(managedpolicyfixture.NewRuntime(t, adapterclock.NewFixed(now, time.UTC))))
	h.uc = uc

	return h
}

func (h *revalidateHarness) wireProfilesAndCredit(limitMinor uint64) {
	h.t.Helper()

	h.pool.EXPECT().Conn(h.ctx, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, h.conn)
		},
	).Once()
	h.conn.EXPECT().Tx(h.ctx, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.TxHandler) error {
			return handler(ctx, h.tx)
		},
	).Once()
	h.decision.EXPECT().Tx(h.tx).Return(h.decisionTQ).Once()
	h.allocation.EXPECT().Tx(h.tx).Return(h.allocationTQ).Once()
	h.customer.EXPECT().Tx(h.tx).Return(h.customerTQ).Once()
	h.merchant.EXPECT().Tx(h.tx).Return(h.merchantTQ).Once()
	h.branch.EXPECT().Tx(h.tx).Return(h.branchTQ).Once()
	h.credit.EXPECT().Tx(h.tx).Return(h.creditTQ).Once()

	// Persisted Decision uses checkout v2 (three installments, full financing) under the launch
	// reject business rule — matching Active() for new decisions.
	v2 := checkoutv2.New()
	activeRule := businessrule.Active()
	decision := model.Decision{
		ID:            h.decisionID,
		Outcome:       model.ApprovedDecisionOutcome,
		PolicyID:      v2.Ref().ID,
		PolicyVersion: v2.Ref().Version,
		ExpiresAt:     &h.expires,
	}
	planID := model.FinancingPlanID(uuid.MustParse("b2222222-2222-4222-8222-222222222201"))
	allocation := model.CheckoutDecisionAllocation{
		DecisionID:                  h.decisionID,
		CustomerID:                  h.customerID,
		MerchantProfileID:           h.merchantPID,
		MerchantOutletID:            &h.branchPID,
		PurchaseChannel:             model.OnlinePurchaseChannel,
		FinancingPlanID:             planID,
		FinancingPlanVersionID:      model.FinancingPlanVersionID(uuid.MustParse("b2222222-2222-4222-8222-222222222202")),
		CreditKind:                  model.PayInInstallmentsCreditKind,
		FinancingPlanCode:           "pay_in_3",
		AgreementID:                 decisionuc.StubMerchantCooperationAgreementID(),
		AgreementTemplateID:         decisionuc.StubMerchantCooperationTemplateID(),
		AgreementTemplateVersion:    1,
		RequestedAmountMinor:        100_000,
		ApprovedFinancedAmountMinor: 100_000,
		UpfrontAmountMinor:          0,
		AvailableCreditMinor:        200_000,
		Currency:                    model.IRRCurrency,
		InstallmentCount:            3,
		BusinessRuleID:              activeRule.ID(),
		BusinessRuleVersion:         activeRule.Version(),
		ExpiresAt:                   h.expires,
	}
	customer := model.CustomerProfile{
		ID:                 h.customerID,
		ExternalCustomerID: h.profileID,
		Status:             model.ActiveCustomerStatus,
		Jurisdiction:       model.IRJurisdiction,
	}
	merchant := model.MerchantProfile{
		ID:                 h.merchantPID,
		ExternalMerchantID: h.merchantID,
		Status:             model.ActiveMerchantStatus,
		Jurisdiction:       model.IRJurisdiction,
		Currencies:         []model.Currency{model.IRRCurrency},
		MaxAmountMinor:     2_000_000_000,
		Currency:           model.IRRCurrency,
		MaxTenureMonths:    12,
	}
	branch := model.MerchantOutlet{
		ID:                 h.branchPID,
		MerchantProfileID:  h.merchantPID,
		ExternalMerchantID: h.merchantID,
		Status:             model.ActiveOutletStatus,
	}
	account := model.CreditAccount{
		CustomerID:          h.customerID,
		Currency:            model.IRRCurrency,
		LimitAmountMinor:    limitMinor,
		ExposureAmountMinor: 0,
		Status:              model.ActiveCreditAccountStatus,
	}

	h.decisionTQ.EXPECT().GetByID(h.ctx, h.decisionID).Return(decision, nil).Once()
	h.allocationTQ.EXPECT().GetByDecisionID(h.ctx, h.decisionID).Return(allocation, nil).Once()
	h.customerTQ.EXPECT().LockByID(h.ctx, h.customerID).Return(customer, nil).Once()
	h.merchantTQ.EXPECT().GetByID(h.ctx, h.merchantPID).Return(merchant, nil).Once()
	h.branchTQ.EXPECT().GetByID(h.ctx, h.branchPID).Return(branch, nil).Once()
	h.creditTQ.EXPECT().GetByCustomerIDAndCurrency(h.ctx, h.customerID, model.IRRCurrency).Return(account, nil).Once()
}
