package businesspartnerobligationuc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/installmentrepaymentuc"
)

type fakeRepayment struct {
	calls  []installmentrepaymentuc.CreatePaymentAttemptInput
	output installmentrepaymentuc.CreatePaymentAttemptOutput
	err    error
}

func (f *fakeRepayment) CreatePaymentAttempt(
	_ context.Context,
	input installmentrepaymentuc.CreatePaymentAttemptInput,
) (installmentrepaymentuc.CreatePaymentAttemptOutput, error) {
	f.calls = append(f.calls, input)

	return f.output, f.err
}

type obligationHarness struct {
	pool               *mock.Pool
	conn               *mock.Conn
	partners           *mock.BusinessPartner
	partnerQ           *mock.BusinessPartnerConnQueryer
	obligations        *mock.BusinessPartnerObligation
	obligationQ        *mock.BusinessPartnerObligationConnQueryer
	installments       *mock.Installment
	installmentQ       *mock.InstallmentConnQueryer
	installmentCharge  *mock.InstallmentCharge
	installmentChargeQ *mock.InstallmentChargeConnQueryer
	authorities        *mock.SigningAuthority
	authorityQ         *mock.SigningAuthorityConnQueryer
	repayment          *fakeRepayment

	now       time.Time
	partnerID model.BusinessPartnerID
	actorID   model.SubjectID
	uc        *UseCase
}

func newObligationHarness(t *testing.T) *obligationHarness {
	t.Helper()

	h := &obligationHarness{
		pool:               mock.NewPool(t),
		conn:               mock.NewConn(t),
		partners:           mock.NewBusinessPartner(t),
		partnerQ:           mock.NewBusinessPartnerConnQueryer(t),
		obligations:        mock.NewBusinessPartnerObligation(t),
		obligationQ:        mock.NewBusinessPartnerObligationConnQueryer(t),
		installments:       mock.NewInstallment(t),
		installmentQ:       mock.NewInstallmentConnQueryer(t),
		installmentCharge:  mock.NewInstallmentCharge(t),
		installmentChargeQ: mock.NewInstallmentChargeConnQueryer(t),
		authorities:        mock.NewSigningAuthority(t),
		authorityQ:         mock.NewSigningAuthorityConnQueryer(t),
		repayment:          &fakeRepayment{},
		now:                time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC),
		partnerID:          model.BusinessPartnerID(uuid.New()),
		actorID:            model.SubjectID(uuid.New()),
	}

	h.pool.EXPECT().Conn(testifymock.Anything, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, h.conn)
		},
	).Maybe()
	h.partners.EXPECT().Conn(h.conn).Return(h.partnerQ).Maybe()
	h.obligations.EXPECT().Conn(h.conn).Return(h.obligationQ).Maybe()
	h.installments.EXPECT().Conn(h.conn).Return(h.installmentQ).Maybe()
	h.installmentCharge.EXPECT().Conn(h.conn).Return(h.installmentChargeQ).Maybe()
	h.authorities.EXPECT().Conn(h.conn).Return(h.authorityQ).Maybe()

	uc, err := New(
		h.pool,
		h.partners,
		h.obligations,
		h.installments,
		h.installmentCharge,
		h.authorities,
		h.repayment,
		adapterclock.NewFixed(h.now, time.UTC),
	)
	require.NoError(t, err)

	h.uc = uc

	return h
}

func (h *obligationHarness) expectAuthority() {
	h.authorityQ.EXPECT().FindApprovedForSigner(
		testifymock.Anything,
		h.actorID,
		model.BusinessPartnerAgreementPartyType,
		h.partnerID.UUID(),
		h.now,
	).Return(model.SigningAuthority{
		ID:        model.SigningAuthorityID(uuid.New()),
		SubjectID: h.actorID,
		PartyType: model.BusinessPartnerAgreementPartyType,
		PartyID:   h.partnerID.UUID(),
		ValidFrom: h.now.Add(-time.Hour),
		Status:    model.ApprovedSigningAuthorityStatus,
	}, nil).Once()
}

func (h *obligationHarness) expectNoAuthority() {
	h.authorityQ.EXPECT().FindApprovedForSigner(
		testifymock.Anything,
		h.actorID,
		model.BusinessPartnerAgreementPartyType,
		h.partnerID.UUID(),
		h.now,
	).Return(model.SigningAuthority{}, cerr.ResourceNotFound(errors.New("no authority"))).Once()
}

func (h *obligationHarness) expectPartner() {
	h.partnerQ.EXPECT().GetByID(testifymock.Anything, h.partnerID).
		Return(model.BusinessPartner{ID: h.partnerID}, nil).Once()
}

func TestNew_RequiresDependencies(t *testing.T) {
	t.Parallel()

	_, err := New(
		nil,
		mock.NewBusinessPartner(t),
		mock.NewBusinessPartnerObligation(t),
		mock.NewInstallment(t),
		mock.NewInstallmentCharge(t),
		mock.NewSigningAuthority(t),
		&fakeRepayment{},
		adapterclock.NewFixed(time.Now(), time.UTC),
	)
	require.ErrorContains(t, err, "pool is required")

	_, err = New(
		mock.NewPool(t),
		mock.NewBusinessPartner(t),
		mock.NewBusinessPartnerObligation(t),
		mock.NewInstallment(t),
		mock.NewInstallmentCharge(t),
		mock.NewSigningAuthority(t),
		nil,
		adapterclock.NewFixed(time.Now(), time.UTC),
	)
	require.ErrorContains(t, err, "installment repayment is required")
}

func TestList_EmptyIsSuccessfulEmptyList(t *testing.T) {
	t.Parallel()

	h := newObligationHarness(t)
	h.expectPartner()
	h.obligationQ.EXPECT().ListContractLinks(testifymock.Anything, h.partnerID, pagination.KeysetRequest{}).
		Return(nil, nil).Once()

	got, err := h.uc.List(context.Background(), ListInput{
		BusinessPartnerID: h.partnerID,
		Access:            PlatformAccess,
	})
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Empty(t, got)
}

func TestList_PlatformUnknownPartnerIsNotFound(t *testing.T) {
	t.Parallel()

	h := newObligationHarness(t)
	h.partnerQ.EXPECT().GetByID(testifymock.Anything, h.partnerID).
		Return(model.BusinessPartner{}, cerr.ResourceNotFound(errors.New("missing"))).Once()

	_, err := h.uc.List(context.Background(), ListInput{
		BusinessPartnerID: h.partnerID,
		Access:            PlatformAccess,
	})
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "err = %v", err)
}

func TestList_OperatorWithoutAuthorityIsForbidden(t *testing.T) {
	t.Parallel()

	h := newObligationHarness(t)
	h.expectNoAuthority()

	_, err := h.uc.List(context.Background(), ListInput{
		BusinessPartnerID: h.partnerID,
		Access:            PartnerOperatorAccess,
		ActorSubjectID:    h.actorID,
	})
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "err = %v", err)
	h.partnerQ.AssertNotCalled(t, "GetByID", testifymock.Anything, testifymock.Anything)
}

func TestList_OperatorWithoutSubjectIsUnauthorized(t *testing.T) {
	t.Parallel()

	h := newObligationHarness(t)

	_, err := h.uc.List(context.Background(), ListInput{
		BusinessPartnerID: h.partnerID,
		Access:            PartnerOperatorAccess,
	})
	require.True(t, cerr.IsCode(err, cerr.CodeUnauthorized), "err = %v", err)
}

func TestList_HistoricalLinksKeepUnpaidInstallments(t *testing.T) {
	t.Parallel()

	h := newObligationHarness(t)
	h.expectAuthority()
	h.expectPartner()

	terminatedAt := h.now.Add(-48 * time.Hour)
	historicalContractID := model.ContractID(uuid.New())
	completedContractID := model.ContractID(uuid.New())
	links := []model.BusinessPartnerContractLink{
		{
			BusinessPartnerID:      h.partnerID,
			ContractID:             historicalContractID,
			MembershipID:           model.BusinessPartnerMembershipID(uuid.New()),
			MembershipStatus:       model.TerminatedBusinessPartnerMembershipStatus,
			MembershipTerminatedAt: &terminatedAt,
			ContractStatus:         model.ActiveContractStatus,
		},
		{
			BusinessPartnerID: h.partnerID,
			ContractID:        completedContractID,
			MembershipID:      model.BusinessPartnerMembershipID(uuid.New()),
			MembershipStatus:  model.ActiveBusinessPartnerMembershipStatus,
			ContractStatus:    model.CompletedContractStatus,
		},
	}
	installment := model.Installment{
		ID:                   model.InstallmentID(uuid.New()),
		DecisionID:           model.DecisionID(uuid.New()),
		ContractID:           &historicalContractID,
		CustomerID:           model.CustomerID(uuid.New()),
		InstallmentOrder:     1,
		Currency:             model.IRRCurrency,
		PrincipalAmountMinor: 30_000,
		TotalAmountMinor:     30_000,
		DueAt:                h.now.Add(-24 * time.Hour),
		Status:               model.OverdueInstallmentStatus,
	}

	h.obligationQ.EXPECT().ListContractLinks(testifymock.Anything, h.partnerID, pagination.KeysetRequest{}).
		Return(links, nil).Once()
	h.installmentQ.EXPECT().ListUnpaidByContractIDs(
		testifymock.Anything,
		[]model.ContractID{historicalContractID, completedContractID},
	).Return([]model.Installment{installment}, nil).Once()
	h.installmentChargeQ.EXPECT().ListByInstallmentIDs(
		testifymock.Anything,
		[]model.InstallmentID{installment.ID},
	).Return(nil, nil).Once()

	got, err := h.uc.List(context.Background(), ListInput{
		BusinessPartnerID: h.partnerID,
		Access:            PartnerOperatorAccess,
		ActorSubjectID:    h.actorID,
	})
	require.NoError(t, err)
	require.Len(t, got, 2)

	require.Equal(t, historicalContractID, got[0].Link.ContractID)
	require.Equal(t, model.TerminatedBusinessPartnerMembershipStatus, got[0].Link.MembershipStatus)
	require.Len(t, got[0].Installments, 1)
	require.True(t, got[0].Installments[0].Payable)
	require.Equal(t, uint64(30_000), got[0].Installments[0].PayableAmountMinor)

	require.Equal(t, completedContractID, got[1].Link.ContractID)
	require.NotNil(t, got[1].Installments)
	require.Empty(t, got[1].Installments)
}

func TestPay_DelegatesWithBusinessPartnerPayerAndOperatorActor(t *testing.T) {
	t.Parallel()

	h := newObligationHarness(t)
	h.expectAuthority()
	h.expectPartner()
	h.repayment.err = cerr.ServiceUnavailable(errors.New("financial core not ready"))

	input := PayInput{
		BusinessPartnerID: h.partnerID,
		ActorSubjectID:    h.actorID,
		TenantID:          model.TenantID(uuid.New()),
		ContextID:         model.ContextID(uuid.New()),
		ContractID:        model.ContractID(uuid.New()),
		InstallmentID:     model.InstallmentID(uuid.New()),
		IdempotencyKey:    "idem-1",
		Channel:           model.GatewayPaymentChannel,
	}

	_, err := h.uc.Pay(context.Background(), input)
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "err = %v", err)
	require.Len(t, h.repayment.calls, 1)

	call := h.repayment.calls[0]
	require.NotNil(t, call.Payer)
	require.Equal(t, model.BusinessPartnerPayerType, call.Payer.Type)
	require.NotNil(t, call.Payer.BusinessPartnerID)
	require.Equal(t, h.partnerID, *call.Payer.BusinessPartnerID)
	require.Nil(t, call.Payer.CustomerID)
	require.Equal(t, h.actorID, call.ActorSubjectID)
	require.True(t, call.ExternalSubjectID.IsZero())
	require.Equal(t, input.ContractID, call.ContractID)
	require.Equal(t, input.InstallmentID, call.InstallmentID)
	require.Equal(t, input.IdempotencyKey, call.IdempotencyKey)
}

func TestPay_OperatorWithoutAuthorityNeverStartsRepayment(t *testing.T) {
	t.Parallel()

	h := newObligationHarness(t)
	h.expectNoAuthority()

	_, err := h.uc.Pay(context.Background(), PayInput{
		BusinessPartnerID: h.partnerID,
		ActorSubjectID:    h.actorID,
		ContractID:        model.ContractID(uuid.New()),
		InstallmentID:     model.InstallmentID(uuid.New()),
		IdempotencyKey:    "idem-1",
	})
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "err = %v", err)
	require.Empty(t, h.repayment.calls)
}

func TestPay_ExpiredAuthorityIsForbidden(t *testing.T) {
	t.Parallel()

	h := newObligationHarness(t)
	validTo := h.now.Add(-time.Minute)
	h.authorityQ.EXPECT().FindApprovedForSigner(
		testifymock.Anything,
		h.actorID,
		model.BusinessPartnerAgreementPartyType,
		h.partnerID.UUID(),
		h.now,
	).Return(model.SigningAuthority{
		SubjectID: h.actorID,
		PartyType: model.BusinessPartnerAgreementPartyType,
		PartyID:   h.partnerID.UUID(),
		ValidFrom: h.now.Add(-time.Hour),
		ValidTo:   &validTo,
		Status:    model.ApprovedSigningAuthorityStatus,
	}, nil).Once()

	_, err := h.uc.Pay(context.Background(), PayInput{
		BusinessPartnerID: h.partnerID,
		ActorSubjectID:    h.actorID,
	})
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "err = %v", err)
	require.Empty(t, h.repayment.calls)
}
