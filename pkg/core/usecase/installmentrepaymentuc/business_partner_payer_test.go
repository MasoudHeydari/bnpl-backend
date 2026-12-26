package installmentrepaymentuc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
)

// businessPartnerRepaymentHarness wires CreatePaymentAttempt for a business
// partner payer. The checkout client has no expectations: any Financial Core
// call fails the test.
type businessPartnerRepaymentHarness struct {
	pool                *mock.Pool
	conn                *mock.Conn
	tx                  *mock.Tx
	customerProfile     *mock.CustomerProfile
	customerTx          *mock.CustomerProfileTxQueryer
	contractRepo        *mock.Contract
	contractTx          *mock.ContractTxQueryer
	installmentRepo     *mock.Installment
	installmentTx       *mock.InstallmentTxQueryer
	installmentCharge   *mock.InstallmentCharge
	installmentChargeTx *mock.InstallmentChargeTxQueryer
	paymentAttemptRepo  *mock.PaymentAttempt
	paymentAttemptTx    *mock.PaymentAttemptTxQueryer
	payerRepo           *mock.PaymentAttemptPayer
	payerTx             *mock.PaymentAttemptPayerTxQueryer
	obligationRepo      *mock.BusinessPartnerObligation
	obligationTx        *mock.BusinessPartnerObligationTxQueryer
	outboxRepo          *mock.Outbox
	outboxTx            *mock.OutboxTxQueryer
	idGenerator         *mock.IdentifierGenerator

	now         time.Time
	partnerID   model.BusinessPartnerID
	actorID     model.SubjectID
	debtorID    model.CustomerID
	contract    model.Contract
	installment model.Installment
	uc          *UseCase
}

func newBusinessPartnerRepaymentHarness(t *testing.T) *businessPartnerRepaymentHarness {
	t.Helper()

	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	h := &businessPartnerRepaymentHarness{
		pool:                mock.NewPool(t),
		conn:                mock.NewConn(t),
		tx:                  mock.NewTx(t),
		customerProfile:     mock.NewCustomerProfile(t),
		customerTx:          mock.NewCustomerProfileTxQueryer(t),
		contractRepo:        mock.NewContract(t),
		contractTx:          mock.NewContractTxQueryer(t),
		installmentRepo:     mock.NewInstallment(t),
		installmentTx:       mock.NewInstallmentTxQueryer(t),
		installmentCharge:   mock.NewInstallmentCharge(t),
		installmentChargeTx: mock.NewInstallmentChargeTxQueryer(t),
		paymentAttemptRepo:  mock.NewPaymentAttempt(t),
		paymentAttemptTx:    mock.NewPaymentAttemptTxQueryer(t),
		payerRepo:           mock.NewPaymentAttemptPayer(t),
		payerTx:             mock.NewPaymentAttemptPayerTxQueryer(t),
		obligationRepo:      mock.NewBusinessPartnerObligation(t),
		obligationTx:        mock.NewBusinessPartnerObligationTxQueryer(t),
		outboxRepo:          mock.NewOutbox(t),
		outboxTx:            mock.NewOutboxTxQueryer(t),
		idGenerator:         mock.NewIdentifierGenerator(t),
		now:                 now,
		partnerID:           model.BusinessPartnerID(uuid.New()),
		actorID:             model.SubjectID(uuid.New()),
		debtorID:            model.CustomerID(uuid.New()),
	}

	contractID := model.ContractID(uuid.New())
	entitlementID := model.ExternalMerchantEntitlementID(uuid.MustParse("89b51042-cc1c-5d59-94d1-3683ef22a540"))
	h.contract = model.Contract{
		ID:                             contractID,
		CustomerID:                     h.debtorID,
		CreditOwnerID:                  model.CreditOwnerID(uuid.New()),
		MerchantProfileID:              model.MerchantProfileID(uuid.New()),
		Status:                         model.ActiveContractStatus,
		Currency:                       model.IRRCurrency,
		FinancialMerchantEntitlementID: &entitlementID,
	}
	h.installment = model.Installment{
		ID:                   model.InstallmentID(uuid.New()),
		DecisionID:           model.DecisionID(uuid.New()),
		ContractID:           &contractID,
		CustomerID:           h.debtorID,
		InstallmentOrder:     1,
		Currency:             model.IRRCurrency,
		PrincipalAmountMinor: 30_000,
		TotalAmountMinor:     30_000,
		DueAt:                now.Add(-24 * time.Hour),
		Status:               model.OverdueInstallmentStatus,
	}

	h.pool.EXPECT().Conn(testifymock.Anything, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, h.conn)
		},
	).Maybe()
	h.conn.EXPECT().Tx(testifymock.Anything, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.TxHandler) error {
			return handler(ctx, h.tx)
		},
	).Maybe()
	h.customerProfile.EXPECT().Tx(h.tx).Return(h.customerTx).Maybe()
	h.contractRepo.EXPECT().Tx(h.tx).Return(h.contractTx).Maybe()
	h.installmentRepo.EXPECT().Tx(h.tx).Return(h.installmentTx).Maybe()
	h.installmentCharge.EXPECT().Tx(h.tx).Return(h.installmentChargeTx).Maybe()
	h.paymentAttemptRepo.EXPECT().Tx(h.tx).Return(h.paymentAttemptTx).Maybe()
	h.payerRepo.EXPECT().Tx(h.tx).Return(h.payerTx).Maybe()
	h.obligationRepo.EXPECT().Tx(h.tx).Return(h.obligationTx).Maybe()
	h.outboxRepo.EXPECT().Tx(h.tx).Return(h.outboxTx).Maybe()

	uc, err := New(
		h.pool,
		h.customerProfile,
		mock.NewMerchantProfile(t),
		h.contractRepo,
		h.installmentRepo,
		h.installmentCharge,
		h.paymentAttemptRepo,
		h.outboxRepo,
		h.obligationRepo,
		h.payerRepo,
		mock.NewCheckoutPaymentClient(t),
		adapterclock.NewFixed(now, time.UTC),
		lognoop.New(),
		"bnpl.audit.events.v1",
		h.idGenerator,
		"https://bnpl.example/return",
		newTestObserver(t),
	)
	require.NoError(t, err)
	h.uc = uc

	return h
}

func (h *businessPartnerRepaymentHarness) input() CreatePaymentAttemptInput {
	payer := model.BusinessPartnerPayerRef(h.partnerID)

	return CreatePaymentAttemptInput{
		TenantID:       model.TenantID(uuid.MustParse("00000000-0000-4000-8000-0000000000aa")),
		ContextID:      model.ContextID(uuid.MustParse("00000000-0000-4000-8000-0000000000bb")),
		ContractID:     h.contract.ID,
		InstallmentID:  h.installment.ID,
		IdempotencyKey: "bp-idem-1",
		Channel:        model.GatewayPaymentChannel,
		Payer:          &payer,
		ActorSubjectID: h.actorID,
	}
}

func (h *businessPartnerRepaymentHarness) link(
	status model.BusinessPartnerMembershipStatus,
) model.BusinessPartnerContractLink {
	guaranteeID := model.AgreementID(uuid.New())
	link := model.BusinessPartnerContractLink{
		BusinessPartnerID:    h.partnerID,
		ContractID:           h.contract.ID,
		CreditOwnerID:        h.contract.CreditOwnerID,
		MembershipID:         model.BusinessPartnerMembershipID(uuid.New()),
		MembershipStatus:     status,
		MembershipCreatedAt:  h.now.Add(-90 * 24 * time.Hour),
		GuaranteeAgreementID: &guaranteeID,
		ContractStatus:       h.contract.Status,
		Currency:             h.contract.Currency,
		ContractCreatedAt:    h.now.Add(-60 * 24 * time.Hour),
	}

	if !status.IsOpen() {
		terminatedAt := h.now.Add(-7 * 24 * time.Hour)
		link.MembershipTerminatedAt = &terminatedAt
	}

	return link
}

// expectValidatedFlow sets up every ownership, link, sequence, priority, and
// cash read of a fresh business partner attempt. No write expectation is set:
// any persistence call fails the test.
func (h *businessPartnerRepaymentHarness) expectValidatedFlow(link model.BusinessPartnerContractLink) {
	h.obligationTx.EXPECT().GetContractLink(testifymock.Anything, h.partnerID, h.contract.ID).Return(link, nil).Once()
	h.contractTx.EXPECT().GetByID(testifymock.Anything, h.contract.ID).Return(h.contract, nil).Once()
	h.customerTx.EXPECT().LockByID(testifymock.Anything, h.debtorID).Return(model.CustomerProfile{ID: h.debtorID}, nil).Once()
	h.paymentAttemptTx.EXPECT().GetByInstallmentIDAndIdempotencyKeyWithItems(
		testifymock.Anything,
		h.installment.ID,
		"bp-idem-1",
	).Return(model.PaymentAttempt{}, cerr.ResourceNotFound(errors.New("not found"))).Once()
	h.contractTx.EXPECT().LockByID(testifymock.Anything, h.contract.ID).Return(h.contract, nil).Once()
	h.installmentTx.EXPECT().LockByID(testifymock.Anything, h.installment.ID).Return(h.installment, nil).Once()
	h.installmentTx.EXPECT().ListByContractID(testifymock.Anything, h.contract.ID).Return(
		[]model.Installment{h.installment},
		nil,
	).Once()
	h.installmentTx.EXPECT().ListNextPayablePerContractByCustomerID(testifymock.Anything, h.debtorID).Return(
		[]model.Installment{h.installment},
		nil,
	).Once()
	h.installmentChargeTx.EXPECT().ListByInstallmentIDs(
		testifymock.Anything,
		[]model.InstallmentID{h.installment.ID},
	).Return(nil, nil).Once()
}

func businessPartnerTestContext() context.Context {
	return trace.WithTraceID(trace.WithCorrelationID(context.Background(), "corr-bp"), "trace-bp")
}

// Membership termination, suspension, and guarantee expiry never block paying
// an obligation created while the partner stood behind the contract. Until
// Financial Core accepts an organizational payer, BNPL validates the whole
// request and then fails closed without persisting an attempt: an orphan
// attempt would hold the installment's single in-flight slot and block the
// debtor's own repayment. It never fakes success or pays as the customer.
func TestCreatePaymentAttempt_BusinessPartnerHistoricalLinkFailsClosedWithoutPersisting(t *testing.T) {
	t.Parallel()

	statuses := []model.BusinessPartnerMembershipStatus{
		model.ActiveBusinessPartnerMembershipStatus,
		model.SuspendedBusinessPartnerMembershipStatus,
		model.TerminatedBusinessPartnerMembershipStatus,
	}

	for _, status := range statuses {
		t.Run(string(status), func(t *testing.T) {
			t.Parallel()

			h := newBusinessPartnerRepaymentHarness(t)
			h.expectValidatedFlow(h.link(status))

			_, err := h.uc.CreatePaymentAttempt(businessPartnerTestContext(), h.input())
			require.Error(t, err)
			require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "got %v", err)

			var publicErr *cerr.Error
			require.ErrorAs(t, err, &publicErr)
			require.Equal(t, cerr.MessageKey("error.financial_core_business_partner_payer_not_ready"), publicErr.MessageKey)

			h.paymentAttemptTx.AssertNotCalled(t, "CreateWithItems")
			h.payerTx.AssertNotCalled(t, "Create", testifymock.Anything, testifymock.Anything)
			h.outboxTx.AssertNotCalled(t, "Create", testifymock.Anything, testifymock.Anything)
		})
	}
}

// The payer attribution names the partner as payer, the operator as actor,
// and the historical membership; the debtor stays the contract customer.
func TestRepaymentParty_BusinessPartnerAttribution(t *testing.T) {
	t.Parallel()

	h := newBusinessPartnerRepaymentHarness(t)
	link := h.link(model.TerminatedBusinessPartnerMembershipStatus)
	party := repaymentParty{
		DebtorCustomerID: h.debtorID,
		Payer:            model.BusinessPartnerPayerRef(h.partnerID),
		Link:             &link,
		ActorSubjectID:   h.actorID,
	}

	recorded := party.paymentAttemptPayer(model.PaymentAttemptID(uuid.New()), h.now)
	require.Equal(t, model.BusinessPartnerPayerType, recorded.PayerType)
	require.Equal(t, h.partnerID, recorded.BusinessPartnerID)
	require.Equal(t, link.MembershipID, recorded.MembershipID)
	require.Equal(t, h.actorID, recorded.ActorSubjectID)
	require.NoError(t, recorded.Validate())
	require.Equal(t, h.debtorID, party.DebtorCustomerID)
}

func TestCreatePaymentAttempt_BusinessPartnerWithoutLinkIsForbidden(t *testing.T) {
	t.Parallel()

	h := newBusinessPartnerRepaymentHarness(t)
	h.obligationTx.EXPECT().GetContractLink(testifymock.Anything, h.partnerID, h.contract.ID).Return(
		model.BusinessPartnerContractLink{},
		cerr.ResourceNotFound(errors.New("contract is not linked")),
	).Once()

	_, err := h.uc.CreatePaymentAttempt(businessPartnerTestContext(), h.input())
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "got %v", err)

	var publicErr *cerr.Error
	require.ErrorAs(t, err, &publicErr)
	require.Equal(t, cerr.MessageKey("error.contract_is_not_linked_to_business_partner"), publicErr.MessageKey)
}

func TestCreatePaymentAttempt_BusinessPartnerLinkWithForeignCreditOwnerIsForbidden(t *testing.T) {
	t.Parallel()

	h := newBusinessPartnerRepaymentHarness(t)
	link := h.link(model.ActiveBusinessPartnerMembershipStatus)
	link.CreditOwnerID = model.CreditOwnerID(uuid.New())

	h.obligationTx.EXPECT().GetContractLink(testifymock.Anything, h.partnerID, h.contract.ID).Return(link, nil).Once()
	h.contractTx.EXPECT().GetByID(testifymock.Anything, h.contract.ID).Return(h.contract, nil).Once()

	_, err := h.uc.CreatePaymentAttempt(businessPartnerTestContext(), h.input())
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "got %v", err)
}

// A business partner competes only among contracts it is linked to: the
// debtor's unrelated contract with an earlier due date is not its priority.
func TestRepaymentPriorityCandidates_BusinessPartnerSkipsUnlinkedContracts(t *testing.T) {
	t.Parallel()

	h := newBusinessPartnerRepaymentHarness(t)
	link := h.link(model.TerminatedBusinessPartnerMembershipStatus)
	party := repaymentParty{
		DebtorCustomerID: h.debtorID,
		Payer:            model.BusinessPartnerPayerRef(h.partnerID),
		Link:             &link,
		ActorSubjectID:   h.actorID,
	}

	foreignContractID := model.ContractID(uuid.New())
	foreign := model.Installment{
		ID:         model.InstallmentID(uuid.New()),
		ContractID: &foreignContractID,
		DueAt:      h.now.Add(-30 * 24 * time.Hour),
		Status:     model.OverdueInstallmentStatus,
	}
	h.obligationTx.EXPECT().GetContractLink(testifymock.Anything, h.partnerID, foreignContractID).Return(
		model.BusinessPartnerContractLink{},
		cerr.ResourceNotFound(errors.New("contract is not linked")),
	).Once()

	candidates, err := h.uc.repaymentPriorityCandidates(
		context.Background(),
		h.tx,
		party,
		[]model.Installment{foreign, h.installment},
	)
	require.NoError(t, err)
	require.Len(t, candidates, 1)
	require.Equal(t, h.installment.ID, candidates[0].Installment.ID)
}

func TestValidateCreatePaymentAttemptParty(t *testing.T) {
	t.Parallel()

	partnerPayer := model.BusinessPartnerPayerRef(model.BusinessPartnerID(uuid.New()))
	customerID := model.CustomerID(uuid.New())
	customerPayer := model.CustomerPayerRef(customerID)

	tests := []struct {
		name    string
		input   CreatePaymentAttemptInput
		wantKey string
	}{
		{
			name:    "business partner without operator",
			input:   CreatePaymentAttemptInput{Payer: &partnerPayer},
			wantKey: "error.actor_subject_id_required",
		},
		{
			name: "business partner with customer subject",
			input: CreatePaymentAttemptInput{
				Payer:             &partnerPayer,
				ActorSubjectID:    model.SubjectID(uuid.New()),
				ExternalSubjectID: model.ExternalSubjectID(uuid.New()),
			},
			wantKey: "error.payer_invalid",
		},
		{
			name:    "self paid without customer subject",
			input:   CreatePaymentAttemptInput{},
			wantKey: "error.identity_subject_id_required",
		},
		{
			name: "self paid with operator",
			input: CreatePaymentAttemptInput{
				ExternalSubjectID: model.ExternalSubjectID(uuid.New()),
				ActorSubjectID:    model.SubjectID(uuid.New()),
			},
			wantKey: "error.payer_invalid",
		},
		{
			name: "business partner with operator",
			input: CreatePaymentAttemptInput{
				Payer:          &partnerPayer,
				ActorSubjectID: model.SubjectID(uuid.New()),
			},
		},
		{
			name: "self paid with explicit customer payer",
			input: CreatePaymentAttemptInput{
				ExternalSubjectID: model.ExternalSubjectID(uuid.New()),
				Payer:             &customerPayer,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := validateCreatePaymentAttemptParty(tt.input)
			if tt.wantKey == "" {
				require.NoError(t, err)

				return
			}

			var publicErr *cerr.Error
			require.ErrorAs(t, err, &publicErr)
			require.Equal(t, cerr.MessageKey(tt.wantKey), publicErr.MessageKey)
		})
	}
}

func TestValidateFinancialCoreRepaymentPayer(t *testing.T) {
	t.Parallel()

	require.NoError(t, validateFinancialCoreRepaymentPayer(CreatePaymentAttemptInput{}))

	customerPayer := model.CustomerPayerRef(model.CustomerID(uuid.New()))
	require.NoError(t, validateFinancialCoreRepaymentPayer(CreatePaymentAttemptInput{Payer: &customerPayer}))

	partnerPayer := model.BusinessPartnerPayerRef(model.BusinessPartnerID(uuid.New()))
	err := validateFinancialCoreRepaymentPayer(CreatePaymentAttemptInput{Payer: &partnerPayer})
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "got %v", err)
}

func TestPaymentAttemptRequestFingerprint_BusinessPartnerPayerIsDistinct(t *testing.T) {
	t.Parallel()

	contractID := model.ContractID(uuid.MustParse("00000000-0000-4000-8000-000000000001"))
	installmentID := model.InstallmentID(uuid.MustParse("00000000-0000-4000-8000-000000000002"))
	customerID := model.CustomerID(uuid.MustParse("00000000-0000-4000-8000-000000000003"))
	base := paymentAttemptFingerprintContext{TenantID: "t", ContextID: "c"}

	selfPaid := paymentAttemptRequestFingerprint(
		contractID,
		installmentID,
		customerID,
		model.IRRCurrency,
		model.GatewayPaymentChannel,
		base,
	)

	partner := base
	partner.PayerType = string(model.BusinessPartnerPayerType)
	partner.BusinessPartnerID = uuid.NewString()
	partner.ActorSubjectID = uuid.NewString()

	partnerPaid := paymentAttemptRequestFingerprint(
		contractID,
		installmentID,
		customerID,
		model.IRRCurrency,
		model.GatewayPaymentChannel,
		partner,
	)
	require.NotEqual(t, selfPaid, partnerPaid)

	otherOperator := partner
	otherOperator.ActorSubjectID = uuid.NewString()

	otherOperatorPaid := paymentAttemptRequestFingerprint(
		contractID,
		installmentID,
		customerID,
		model.IRRCurrency,
		model.GatewayPaymentChannel,
		otherOperator,
	)
	require.NotEqual(t, partnerPaid, otherOperatorPaid)
}
