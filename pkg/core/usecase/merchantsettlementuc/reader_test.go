package merchantsettlementuc_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantsettlementuc"
)

type readerHarness struct {
	reader *merchantsettlementuc.Reader

	commissionQ  *mock.MerchantCommissionConnQueryer
	planQ        *mock.MerchantSettlementPlanConnQueryer
	installmentQ *mock.MerchantSettlementInstallmentConnQueryer
	contractQ    *mock.ContractConnQueryer
	profileQ     *mock.MerchantProfileConnQueryer
}

func newReaderHarness(t *testing.T) *readerHarness {
	t.Helper()

	pool := mock.NewPool(t)
	pool.EXPECT().
		Conn(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, fn repo.ConnHandler) error {
			return fn(ctx, nil)
		}).
		Maybe()

	commission := mock.NewMerchantCommission(t)
	plan := mock.NewMerchantSettlementPlan(t)
	installment := mock.NewMerchantSettlementInstallment(t)
	contract := mock.NewContract(t)
	profile := mock.NewMerchantProfile(t)

	h := &readerHarness{
		commissionQ:  mock.NewMerchantCommissionConnQueryer(t),
		planQ:        mock.NewMerchantSettlementPlanConnQueryer(t),
		installmentQ: mock.NewMerchantSettlementInstallmentConnQueryer(t),
		contractQ:    mock.NewContractConnQueryer(t),
		profileQ:     mock.NewMerchantProfileConnQueryer(t),
	}

	commission.EXPECT().Conn(testifymock.Anything).Return(h.commissionQ).Maybe()
	plan.EXPECT().Conn(testifymock.Anything).Return(h.planQ).Maybe()
	installment.EXPECT().Conn(testifymock.Anything).Return(h.installmentQ).Maybe()
	contract.EXPECT().Conn(testifymock.Anything).Return(h.contractQ).Maybe()
	profile.EXPECT().Conn(testifymock.Anything).Return(h.profileQ).Maybe()

	reader, err := merchantsettlementuc.NewReader(pool, commission, plan, installment, contract, profile)
	require.NoError(t, err)

	h.reader = reader

	return h
}

func TestNewReader_RequiresDependencies(t *testing.T) {
	t.Parallel()

	_, err := merchantsettlementuc.NewReader(nil, nil, nil, nil, nil, nil)
	require.Error(t, err)
}

func TestReader_Admin_UnknownContractIsContractNotFound(t *testing.T) {
	t.Parallel()

	h := newReaderHarness(t)
	contractID := model.ContractID(uuid.New())

	h.contractQ.EXPECT().
		GetByID(testifymock.Anything, contractID).
		Return(model.Contract{}, cerr.ResourceNotFound(errors.New("missing")))

	_, err := h.reader.GetCommissionByContractID(context.Background(), contractID)
	require.True(t, cerr.IsCode(err, cerr.CodeContractNotFound))

	_, err = h.reader.GetSettlementPlanByContractID(context.Background(), contractID)
	require.True(t, cerr.IsCode(err, cerr.CodeContractNotFound))
}

func TestReader_Admin_MissingCommissionIsResourceNotFound(t *testing.T) {
	t.Parallel()

	h := newReaderHarness(t)
	contractID := model.ContractID(uuid.New())

	h.contractQ.EXPECT().
		GetByID(testifymock.Anything, contractID).
		Return(model.Contract{ID: contractID}, nil)
	h.commissionQ.EXPECT().
		GetByContractID(testifymock.Anything, contractID).
		Return(model.MerchantCommission{}, cerr.ResourceNotFound(errors.New("missing")))

	_, err := h.reader.GetCommissionByContractID(context.Background(), contractID)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound))

	var ce *cerr.Error
	require.True(t, errors.As(err, &ce))
	require.Equal(t, cerr.MessageKey("error.merchant_commission_not_found"), ce.MessageKey)
}

func TestReader_Admin_MissingPlanIsResourceNotFound(t *testing.T) {
	t.Parallel()

	h := newReaderHarness(t)
	contractID := model.ContractID(uuid.New())

	h.contractQ.EXPECT().
		GetByID(testifymock.Anything, contractID).
		Return(model.Contract{ID: contractID}, nil)
	h.planQ.EXPECT().
		GetByContractID(testifymock.Anything, contractID).
		Return(model.MerchantSettlementPlan{}, cerr.ResourceNotFound(errors.New("missing")))

	_, err := h.reader.GetSettlementPlanByContractID(context.Background(), contractID)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound))

	var ce *cerr.Error
	require.True(t, errors.As(err, &ce))
	require.Equal(t, cerr.MessageKey("error.merchant_settlement_plan_not_found"), ce.MessageKey)
}

func TestReader_Admin_PlanWithoutInstallmentsReturnsEmptySlice(t *testing.T) {
	t.Parallel()

	h := newReaderHarness(t)
	contractID := model.ContractID(uuid.New())
	planID := model.MerchantSettlementPlanID(uuid.New())

	h.contractQ.EXPECT().
		GetByID(testifymock.Anything, contractID).
		Return(model.Contract{ID: contractID}, nil)
	h.planQ.EXPECT().
		GetByContractID(testifymock.Anything, contractID).
		Return(model.MerchantSettlementPlan{ID: planID, ContractID: contractID}, nil)
	h.installmentQ.EXPECT().
		ListByPlanID(testifymock.Anything, planID).
		Return(nil, nil)

	view, err := h.reader.GetSettlementPlanByContractID(context.Background(), contractID)
	require.NoError(t, err)
	require.Equal(t, planID, view.Plan.ID)
	require.NotNil(t, view.Installments)
	require.Empty(t, view.Installments)
}

func TestReader_Admin_PlanReturnsInstallments(t *testing.T) {
	t.Parallel()

	h := newReaderHarness(t)
	contractID := model.ContractID(uuid.New())
	planID := model.MerchantSettlementPlanID(uuid.New())
	rows := []model.MerchantSettlementInstallment{
		{ID: model.MerchantSettlementInstallmentID(uuid.New()), PlanID: planID, Sequence: 1},
		{ID: model.MerchantSettlementInstallmentID(uuid.New()), PlanID: planID, Sequence: 2},
	}

	h.contractQ.EXPECT().
		GetByID(testifymock.Anything, contractID).
		Return(model.Contract{ID: contractID}, nil)
	h.planQ.EXPECT().
		GetByContractID(testifymock.Anything, contractID).
		Return(model.MerchantSettlementPlan{ID: planID, ContractID: contractID}, nil)
	h.installmentQ.EXPECT().
		ListByPlanID(testifymock.Anything, planID).
		Return(rows, nil)

	view, err := h.reader.GetSettlementPlanByContractID(context.Background(), contractID)
	require.NoError(t, err)
	require.Equal(t, rows, view.Installments)
}

func TestReader_Merchant_OtherMerchantContractIsContractNotFound(t *testing.T) {
	t.Parallel()

	h := newReaderHarness(t)
	contractID := model.ContractID(uuid.New())
	merchantID := model.ExternalMerchantID(uuid.New())
	ownProfile := model.MerchantProfileID(uuid.New())
	otherProfile := model.MerchantProfileID(uuid.New())

	h.contractQ.EXPECT().
		GetByID(testifymock.Anything, contractID).
		Return(model.Contract{ID: contractID, MerchantProfileID: otherProfile}, nil)
	h.profileQ.EXPECT().
		GetByMerchantID(testifymock.Anything, merchantID).
		Return(model.MerchantProfile{ID: ownProfile}, nil)

	_, err := h.reader.GetCommissionByContractIDForMerchant(context.Background(), merchantID, contractID)
	require.True(t, cerr.IsCode(err, cerr.CodeContractNotFound))

	_, err = h.reader.GetSettlementPlanByContractIDForMerchant(context.Background(), merchantID, contractID)
	require.True(t, cerr.IsCode(err, cerr.CodeContractNotFound))
}

func TestReader_Merchant_MissingProfileIsContractNotFound(t *testing.T) {
	t.Parallel()

	h := newReaderHarness(t)
	contractID := model.ContractID(uuid.New())
	merchantID := model.ExternalMerchantID(uuid.New())

	h.contractQ.EXPECT().
		GetByID(testifymock.Anything, contractID).
		Return(model.Contract{ID: contractID}, nil)
	h.profileQ.EXPECT().
		GetByMerchantID(testifymock.Anything, merchantID).
		Return(model.MerchantProfile{}, cerr.ResourceNotFound(errors.New("missing")))

	_, err := h.reader.GetCommissionByContractIDForMerchant(context.Background(), merchantID, contractID)
	require.True(t, cerr.IsCode(err, cerr.CodeContractNotFound))
}

func TestReader_Merchant_OwnContractReturnsCommission(t *testing.T) {
	t.Parallel()

	h := newReaderHarness(t)
	contractID := model.ContractID(uuid.New())
	merchantID := model.ExternalMerchantID(uuid.New())
	profileID := model.MerchantProfileID(uuid.New())
	want := model.MerchantCommission{
		ID:                    model.MerchantCommissionID(uuid.New()),
		ContractID:            contractID,
		MerchantProfileID:     profileID,
		CommissionAmountMinor: 2_500_000,
	}

	h.contractQ.EXPECT().
		GetByID(testifymock.Anything, contractID).
		Return(model.Contract{ID: contractID, MerchantProfileID: profileID}, nil)
	h.profileQ.EXPECT().
		GetByMerchantID(testifymock.Anything, merchantID).
		Return(model.MerchantProfile{ID: profileID}, nil)
	h.commissionQ.EXPECT().
		GetByContractID(testifymock.Anything, contractID).
		Return(want, nil)

	got, err := h.reader.GetCommissionByContractIDForMerchant(context.Background(), merchantID, contractID)
	require.NoError(t, err)
	require.Equal(t, want, got)
}

func TestReader_RejectsZeroIdentifiers(t *testing.T) {
	t.Parallel()

	h := newReaderHarness(t)

	_, err := h.reader.GetCommissionByContractID(context.Background(), model.ContractID{})
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument))

	_, err = h.reader.GetSettlementPlanByContractIDForMerchant(
		context.Background(),
		model.ExternalMerchantID{},
		model.ContractID(uuid.New()),
	)
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument))
}
