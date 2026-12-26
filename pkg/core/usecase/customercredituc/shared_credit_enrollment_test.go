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
		model.FixedLimitCreditAllocationStrategy,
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
		model.FixedLimitCreditAllocationStrategy,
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
		model.FixedLimitCreditAllocationStrategy,
	)
	require.Nil(t, output)
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
	require.Zero(t, coordinator.enrolled)
}

func TestExplicitAllocationDenyOnlyReturnsUsableEnrollment(t *testing.T) {
	const kind = model.PayInInstallmentsCreditKind
	ctx := context.Background()
	now := time.Now().UTC()
	owner := model.CreditOwnerID(uuid.New())
	customer := model.CustomerID(uuid.New())
	decisionID := model.DecisionID(uuid.New())
	active := model.CreditAccount{
		ID: model.CreditAccountID(uuid.New()), CustomerID: model.CustomerID(uuid.New()),
		CreditOwnerID: owner, Currency: model.IRRCurrency, CreditKind: kind,
		Status: model.ActiveCreditAccountStatus, LimitAmountMinor: 100,
		EffectiveFrom: now.Add(-time.Hour), LastLimitDecisionID: &decisionID,
	}
	due := active
	due.ExpiresAt = &now
	revoked := active
	revoked.Status = model.RevokedCreditAccountStatus
	otherOwner := active
	otherOwner.CreditOwnerID = model.CreditOwnerID(uuid.New())
	technical := errors.New("enrollment database temporarily unavailable")

	for _, tc := range []struct {
		name       string
		account    model.CreditAccount
		lookupErr  error
		wantErr    bool
		wantOutput bool
	}{
		{name: "usable prior enrollment", account: active, wantOutput: true},
		{name: "new profile cannot enroll", lookupErr: cerr.ResourceNotFound(errors.New("no current enrollment"))},
		{name: "due grant cannot renew or increase", account: due},
		{name: "revoked grant cannot reactivate", account: revoked},
		{name: "wrong owner fails closed", account: otherOwner, wantErr: true},
		{name: "technical failure remains technical", lookupErr: technical, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx := mock.NewTx(t)
			accountRepo := mock.NewCreditAccount(t)
			accountQ := mock.NewCreditAccountProductTxQueryer(t)
			accountRepo.EXPECT().Tx(tx).Return(accountQ).Once()
			accountQ.EXPECT().LockByCustomerIDCurrencyAndKind(ctx, customer, model.IRRCurrency, kind).
				Return(tc.account, tc.lookupErr).Once()
			decisionRepo := mock.NewDecision(t)
			if tc.wantOutput {
				decisionQ := mock.NewDecisionTxQueryer(t)
				decisionRepo.EXPECT().Tx(tx).Return(decisionQ).Once()
				decisionQ.EXPECT().GetByID(ctx, decisionID).Return(model.Decision{
					ID: decisionID, ReasonCodes: []string{"private_originating_profile_evidence"},
				}, nil).Once()
			}

			// Deny never calls the shared-enrollment repository or updates the grant.
			uc := &UseCase{creditAccount: accountRepo, decision: decisionRepo, purchaseGate: purchasegate.AllowAll{}}
			out, err := uc.enrollExistingSharedCredit(
				ctx,
				tx,
				model.CustomerProfile{ID: customer, CreditOwnerID: owner},
				model.IRRCurrency,
				kind,
				now,
				model.DenyCreditAllocationStrategy,
			)
			if tc.wantErr {
				require.Error(t, err)
				if errors.Is(tc.lookupErr, technical) {
					require.ErrorIs(t, err, technical)
				}

				require.Nil(t, out)

				return
			}

			require.NoError(t, err)
			if !tc.wantOutput {
				require.Nil(t, out)
				return
			}

			require.NotNil(t, out)
			require.Equal(t, AssignInitialLimitResultAlreadyAssigned, out.Result)
			require.Equal(t, decisionID, out.Decision.ID)
			require.Empty(t, out.Decision.ReasonCodes)
			require.NotNil(t, out.CreditLimit)
			require.Equal(t, customer, out.CreditLimit.CustomerID)
		})
	}
}
