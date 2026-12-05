package customercredituc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type enrollmentSharedCredit struct {
	account    model.CreditAccount
	accountErr error
	enrolled   int
	customerID model.CustomerID
}

func (c *enrollmentSharedCredit) Tx(repo.Tx) repo.SharedCreditTxQueryer { return c }

func (c *enrollmentSharedCredit) LockOwnerByCustomer(
	context.Context,
	model.CustomerID,
) (model.CreditOwnerID, error) {
	return c.account.CreditOwnerID, nil
}

func (c *enrollmentSharedCredit) LockByOwnerAndKind(
	_ context.Context,
	ownerID model.CreditOwnerID,
	currency model.Currency,
	kind model.CreditKind,
) (model.CreditAccount, error) {
	if ownerID != c.account.CreditOwnerID || currency != c.account.Currency || kind != c.account.CreditKind {
		return model.CreditAccount{}, errors.New("unexpected shared credit lookup")
	}

	return c.account, c.accountErr
}

func (c *enrollmentSharedCredit) EnrollCustomer(
	_ context.Context,
	customerID model.CustomerID,
	_ model.CreditAccountID,
	_ model.CreditOwnerID,
	_ time.Time,
) (bool, error) {
	c.enrolled++
	c.customerID = customerID
	return true, nil
}

func TestSharedCreditEnrollmentReturnsExistingGrantForOtherAccount(t *testing.T) {
	ctx := context.Background()
	now := time.Date(
		2026,
		11,
		24,
		9,
		0,
		0,
		0,
		time.UTC,
	)
	ownerID := model.CreditOwnerID(uuid.New())
	originID := model.CustomerID(uuid.New())
	otherID := model.CustomerID(uuid.New())
	decisionID := model.DecisionID(uuid.New())
	account := model.CreditAccount{
		ID:                  model.CreditAccountID(uuid.New()),
		CustomerID:          originID,
		CreditOwnerID:       ownerID,
		Currency:            model.IRRCurrency,
		CreditKind:          model.PayInInstallmentsCreditKind,
		Status:              model.ActiveCreditAccountStatus,
		LimitAmountMinor:    100,
		LastLimitDecisionID: &decisionID,
		EffectiveFrom:       now.Add(-time.Hour),
	}
	coordinator := &enrollmentSharedCredit{account: account}
	tx := mock.NewTx(t)
	decisionRepo := mock.NewDecision(t)
	decisionQ := mock.NewDecisionTxQueryer(t)
	decisionRepo.EXPECT().Tx(tx).Return(decisionQ).Once()
	decisionQ.EXPECT().GetByID(ctx, decisionID).Return(model.Decision{
		ID:          decisionID,
		ReasonCodes: []string{"originating_account_private_reason"},
	}, nil).Once()
	uc := &UseCase{
		sharedCredit: coordinator,
		decision:     decisionRepo,
		purchaseGate: purchasegate.AllowAll{},
	}

	output, err := uc.enrollExistingSharedCredit(
		ctx,
		tx,
		model.CustomerProfile{ID: otherID, CreditOwnerID: ownerID},
		model.IRRCurrency,
		model.PayInInstallmentsCreditKind,
		now,
	)
	require.NoError(t, err)
	require.NotNil(t, output)
	require.Equal(t, AssignInitialLimitResultAlreadyAssigned, output.Result)
	require.Empty(t, output.Decision.ReasonCodes, "account B must not receive account A assessment reasons")
	require.NotNil(t, output.CreditLimit)
	require.Equal(t, otherID, output.CreditLimit.CustomerID)
	require.Equal(t, originID, coordinator.account.CustomerID, "original grant must not change owner account")
	require.Equal(t, 1, coordinator.enrolled)
	require.Equal(t, otherID, coordinator.customerID)
}

func TestEnrollExistingSharedCredit_BlockedWhenPurchaseGateDenied(t *testing.T) {
	ctx := context.Background()
	ownerID := model.CreditOwnerID(uuid.New())
	profile := model.CustomerProfile{ID: model.CustomerID(uuid.New()), CreditOwnerID: ownerID}
	uc := &UseCase{
		sharedCredit: &enrollmentSharedCredit{},
		purchaseGate: denyPurchaseGate{reason: purchasegate.ReasonMembershipSuspended},
	}

	output, err := uc.enrollExistingSharedCredit(
		ctx,
		mock.NewTx(t),
		profile,
		model.IRRCurrency,
		model.PayInInstallmentsCreditKind,
		time.Now().UTC(),
	)
	require.Nil(t, output)
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
}

type denyPurchaseGate struct {
	reason purchasegate.Reason
}

func (g denyPurchaseGate) Assess(
	context.Context,
	repo.Tx,
	model.CreditOwnerID,
) (purchasegate.Assessment, error) {
	return purchasegate.Assessment{}, nil
}

func (g denyPurchaseGate) PurchaseAllowed(
	context.Context,
	repo.Tx,
	model.CreditOwnerID,
) (bool, purchasegate.Reason, error) {
	return false, g.reason, nil
}

func (g denyPurchaseGate) PurchaseAllowedOnConn(
	context.Context,
	repo.Conn,
	model.CreditOwnerID,
) (bool, purchasegate.Reason, error) {
	return false, g.reason, nil
}

func (g denyPurchaseGate) PurchaseAllowedForCustomer(
	context.Context,
	repo.Tx,
	model.CustomerID,
) (bool, purchasegate.Reason, error) {
	return false, g.reason, nil
}

func TestOtherAccountCannotRenewExpiredSharedCredit(t *testing.T) {
	ctx := context.Background()
	now := time.Date(
		2026,
		11,
		24,
		9,
		0,
		0,
		0,
		time.UTC,
	)
	ownerID := model.CreditOwnerID(uuid.New())
	originID := model.CustomerID(uuid.New())
	otherID := model.CustomerID(uuid.New())
	coordinator := &enrollmentSharedCredit{account: model.CreditAccount{
		ID:            model.CreditAccountID(uuid.New()),
		CustomerID:    originID,
		CreditOwnerID: ownerID,
		Currency:      model.IRRCurrency,
		CreditKind:    model.PayInInstallmentsCreditKind,
		Status:        model.ExpiredCreditAccountStatus,
	}}
	uc := &UseCase{
		sharedCredit: coordinator,
		purchaseGate: purchasegate.AllowAll{},
	}

	output, err := uc.enrollExistingSharedCredit(
		ctx,
		mock.NewTx(t),
		model.CustomerProfile{ID: otherID, CreditOwnerID: ownerID},
		model.IRRCurrency,
		model.PayInInstallmentsCreditKind,
		now,
	)
	require.Nil(t, output)
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
	require.Zero(t, coordinator.enrolled)
}
