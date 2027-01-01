package checkoutsessionuc

import (
	"github.com/google/uuid"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestRequireResolvedUnsuccessfulPointUpfront(t *testing.T) {
	t.Parallel()

	checkoutFailed := model.PaymentAttempt{
		Purpose:                  model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
		State:                    model.FailedPaymentAttemptState,
		FinancialOutcomeResolved: true,
	}
	checkoutCanceled := checkoutFailed
	checkoutCanceled.State = model.CanceledPaymentAttemptState

	require.NoError(t, requireResolvedUnsuccessfulPointUpfront([]model.PaymentAttempt{checkoutFailed}))
	require.NoError(t, requireResolvedUnsuccessfulPointUpfront([]model.PaymentAttempt{checkoutCanceled}))

	unresolved := checkoutFailed
	unresolved.FinancialOutcomeResolved = false
	require.True(t, cerr.IsCode(requireResolvedUnsuccessfulPointUpfront([]model.PaymentAttempt{unresolved}), cerr.CodeConflict))

	paidAt := time.Unix(1, 0).UTC()
	collected := checkoutFailed
	collected.FinancialPaidAt = &paidAt
	require.True(t, cerr.IsCode(requireResolvedUnsuccessfulPointUpfront([]model.PaymentAttempt{collected}), cerr.CodeConflict))

	positive := checkoutFailed
	positive.FinancialPositiveObservedAt = &paidAt
	require.True(t, cerr.IsCode(requireResolvedUnsuccessfulPointUpfront([]model.PaymentAttempt{positive}), cerr.CodeConflict))

	submitted := checkoutFailed
	submitted.State = model.SubmittedPaymentAttemptState
	require.True(t, cerr.IsCode(requireResolvedUnsuccessfulPointUpfront([]model.PaymentAttempt{submitted}), cerr.CodeConflict))

	require.True(t, cerr.IsCode(requireResolvedUnsuccessfulPointUpfront(nil), cerr.CodeConflict))
}

func TestPointContractHasCollectionOrEntitlement(t *testing.T) {
	t.Parallel()

	require.False(t, pointContractHasCollectionOrEntitlement(model.Contract{}))

	entitlement := model.ExternalMerchantEntitlementID(uuid.MustParse("82806897-2d08-50b1-ba85-a5895fdef1cf"))
	require.True(t, pointContractHasCollectionOrEntitlement(model.Contract{FinancialMerchantEntitlementID: &entitlement}))

	success := "pay-1"
	require.True(t, pointContractHasCollectionOrEntitlement(model.Contract{SuccessfulFinancialPaymentAttemptID: &success}))
}

func TestPublicPointBuyerStatusKeepsPersistedTerminalState(t *testing.T) {
	t.Parallel()

	status := publicPointBuyerStatus(repo.PublishedPointBuyerSession{
		Session:        model.CheckoutSession{Status: model.CompletedCheckoutSessionStatus},
		FinancialClaim: true, ContractStatus: model.CanceledContractStatus,
	}, time.Unix(10, 0).UTC())
	require.Equal(t, model.CompletedCheckoutSessionStatus, status)
}

func TestApplyPointUpfrontPaymentTerminalFailure_CancelsPendingContract(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	sessionID := h.sessionID
	decisionID := h.decisionID
	sessionIDCopy := sessionID
	pending := model.Contract{
		ID: h.contractID, CustomerID: h.customerID, DecisionID: decisionID,
		MerchantProfileID: h.merchantPID, PointCheckoutSessionID: &sessionIDCopy,
		Status: model.PaymentPendingContractStatus,
	}

	h.contractTx.EXPECT().GetByID(h.ctx, h.contractID).Return(pending, nil).Once()
	h.customerTx.EXPECT().LockByID(h.ctx, h.customerID).Return(model.CustomerProfile{ID: h.customerID}, nil).Once()
	h.contractTx.EXPECT().LockByID(h.ctx, h.contractID).Return(pending, nil).Once()
	h.installTx.EXPECT().LockByContractID(h.ctx, h.contractID).Return(nil, nil).Once()
	h.attemptTx.EXPECT().LockAllByContractID(h.ctx, h.contractID).Return([]model.PaymentAttempt{{
		ID: model.PaymentAttemptID{3}, ContractID: h.contractID,
		Purpose: model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
		State:   model.FailedPaymentAttemptState, FinancialOutcomeResolved: true,
	}}, nil).Once()

	lock := repo.PointCheckoutSourceLock{
		Source: model.PointCheckoutSource{
			SessionID: sessionID, CustomerID: h.customerID, MerchantProfileID: h.merchantPID,
		},
		ContractID: h.contractID,
		DecisionID: decisionID,
	}
	h.pointSessionTx.EXPECT().LockPublishedPointCheckoutByContractID(h.ctx, h.contractID).Return(lock, nil).Once()
	h.pointSessionTx.EXPECT().ReadPointFinancialConfirmationByContract(h.ctx, h.contractID).Return(model.PointCheckoutFinancialConfirmation{
		Source: lock.Source, DecisionID: decisionID, ContractID: h.contractID,
	}, nil).Once()
	h.contractTx.EXPECT().MarkCanceledFromPaymentPending(h.ctx, h.contractID, h.now, h.now).
		Return(model.Contract{ID: h.contractID, Status: model.CanceledContractStatus}, nil).Once()
	h.installTx.EXPECT().ExpireOfferedByContractID(h.ctx, h.contractID, h.now).Return(int64(1), nil).Once()
	h.chargeTx.EXPECT().CancelOfferedByContractID(h.ctx, h.contractID, h.now).Return(int64(1), nil).Once()
	h.sessionTx.EXPECT().MarkCanceledSafely(h.ctx, h.sessionID, model.TechnicalFailureCheckoutReason, h.now).Return(model.CheckoutSession{}, nil).Once()

	require.NoError(t, h.uc.ApplyPointUpfrontPaymentTerminalFailure(h.ctx, h.tx, h.contractID, h.now))
}

func TestApplyPointUpfrontPaymentTerminalFailure_CancelsCanceledUpfront(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	sessionIDCopy := h.sessionID
	pending := model.Contract{
		ID: h.contractID, CustomerID: h.customerID, DecisionID: h.decisionID,
		MerchantProfileID: h.merchantPID, PointCheckoutSessionID: &sessionIDCopy,
		Status: model.PaymentPendingContractStatus,
	}

	h.contractTx.EXPECT().GetByID(h.ctx, h.contractID).Return(pending, nil).Once()
	h.customerTx.EXPECT().LockByID(h.ctx, h.customerID).Return(model.CustomerProfile{ID: h.customerID}, nil).Once()
	h.contractTx.EXPECT().LockByID(h.ctx, h.contractID).Return(pending, nil).Once()
	h.installTx.EXPECT().LockByContractID(h.ctx, h.contractID).Return(nil, nil).Once()
	h.attemptTx.EXPECT().LockAllByContractID(h.ctx, h.contractID).Return([]model.PaymentAttempt{{
		ID: model.PaymentAttemptID{3}, ContractID: h.contractID,
		Purpose: model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
		State:   model.CanceledPaymentAttemptState, FinancialOutcomeResolved: true,
	}}, nil).Once()
	lock := repo.PointCheckoutSourceLock{
		Source: model.PointCheckoutSource{
			SessionID: h.sessionID, CustomerID: h.customerID, MerchantProfileID: h.merchantPID,
		},
		ContractID: h.contractID, DecisionID: h.decisionID,
	}
	h.pointSessionTx.EXPECT().LockPublishedPointCheckoutByContractID(h.ctx, h.contractID).Return(lock, nil).Once()
	h.pointSessionTx.EXPECT().ReadPointFinancialConfirmationByContract(h.ctx, h.contractID).Return(model.PointCheckoutFinancialConfirmation{
		Source: lock.Source, DecisionID: h.decisionID, ContractID: h.contractID,
	}, nil).Once()
	h.contractTx.EXPECT().MarkCanceledFromPaymentPending(h.ctx, h.contractID, h.now, h.now).
		Return(model.Contract{ID: h.contractID, Status: model.CanceledContractStatus}, nil).Once()
	h.installTx.EXPECT().ExpireOfferedByContractID(h.ctx, h.contractID, h.now).Return(int64(1), nil).Once()
	h.chargeTx.EXPECT().CancelOfferedByContractID(h.ctx, h.contractID, h.now).Return(int64(1), nil).Once()
	h.sessionTx.EXPECT().MarkCanceledSafely(h.ctx, h.sessionID, model.TechnicalFailureCheckoutReason, h.now).Return(model.CheckoutSession{}, nil).Once()

	require.NoError(t, h.uc.ApplyPointUpfrontPaymentTerminalFailure(h.ctx, h.tx, h.contractID, h.now))
}

func TestApplyPointUpfrontPaymentTerminalFailure_IdempotentWhenAlreadyCanceled(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	sessionIDCopy := h.sessionID
	canceled := model.Contract{
		ID: h.contractID, CustomerID: h.customerID, DecisionID: h.decisionID,
		MerchantProfileID: h.merchantPID, PointCheckoutSessionID: &sessionIDCopy,
		Status: model.CanceledContractStatus,
	}

	h.contractTx.EXPECT().GetByID(h.ctx, h.contractID).Return(canceled, nil).Once()
	h.customerTx.EXPECT().LockByID(h.ctx, h.customerID).Return(model.CustomerProfile{ID: h.customerID}, nil).Once()
	h.contractTx.EXPECT().LockByID(h.ctx, h.contractID).Return(canceled, nil).Once()
	h.installTx.EXPECT().LockByContractID(h.ctx, h.contractID).Return(nil, nil).Once()
	h.attemptTx.EXPECT().LockAllByContractID(h.ctx, h.contractID).Return([]model.PaymentAttempt{{
		Purpose: model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
		State:   model.FailedPaymentAttemptState, FinancialOutcomeResolved: true,
	}}, nil).Once()
	lock := repo.PointCheckoutSourceLock{
		Source: model.PointCheckoutSource{
			SessionID: h.sessionID, CustomerID: h.customerID, MerchantProfileID: h.merchantPID,
		},
		ContractID: h.contractID, DecisionID: h.decisionID,
	}
	h.pointSessionTx.EXPECT().LockPublishedPointCheckoutByContractID(h.ctx, h.contractID).Return(lock, nil).Once()
	h.pointSessionTx.EXPECT().ReadPointFinancialConfirmationByContract(h.ctx, h.contractID).Return(model.PointCheckoutFinancialConfirmation{
		Source: lock.Source, DecisionID: h.decisionID, ContractID: h.contractID,
	}, nil).Once()

	require.NoError(t, h.uc.ApplyPointUpfrontPaymentTerminalFailure(h.ctx, h.tx, h.contractID, h.now))
}

func TestApplyPointUpfrontPaymentTerminalFailure_RejectsCreditOwnerMismatch(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	sessionIDCopy := h.sessionID
	pending := model.Contract{
		ID: h.contractID, CustomerID: h.customerID, DecisionID: h.decisionID,
		MerchantProfileID: h.merchantPID, PointCheckoutSessionID: &sessionIDCopy,
		Status: model.PaymentPendingContractStatus, CreditOwnerID: model.CreditOwnerID{9},
	}

	h.contractTx.EXPECT().GetByID(h.ctx, h.contractID).Return(pending, nil).Once()
	h.customerTx.EXPECT().LockByID(h.ctx, h.customerID).Return(model.CustomerProfile{
		ID: h.customerID, CreditOwnerID: model.CreditOwnerID{8},
	}, nil).Once()
	h.contractTx.EXPECT().LockByID(h.ctx, h.contractID).Return(pending, nil).Once()

	err := h.uc.ApplyPointUpfrontPaymentTerminalFailure(h.ctx, h.tx, h.contractID, h.now)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
}

func TestApplyPointUpfrontPaymentTerminalFailure_RejectsSuccessfulCollection(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	sessionIDCopy := h.sessionID
	success := "paid-attempt"
	pending := model.Contract{
		ID: h.contractID, CustomerID: h.customerID, DecisionID: h.decisionID,
		MerchantProfileID: h.merchantPID, PointCheckoutSessionID: &sessionIDCopy,
		Status: model.PaymentPendingContractStatus, SuccessfulFinancialPaymentAttemptID: &success,
	}

	h.contractTx.EXPECT().GetByID(h.ctx, h.contractID).Return(pending, nil).Once()
	h.customerTx.EXPECT().LockByID(h.ctx, h.customerID).Return(model.CustomerProfile{ID: h.customerID}, nil).Once()
	h.contractTx.EXPECT().LockByID(h.ctx, h.contractID).Return(pending, nil).Once()
	h.installTx.EXPECT().LockByContractID(h.ctx, h.contractID).Return(nil, nil).Once()
	h.attemptTx.EXPECT().LockAllByContractID(h.ctx, h.contractID).Return([]model.PaymentAttempt{{
		Purpose: model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
		State:   model.FailedPaymentAttemptState, FinancialOutcomeResolved: true,
	}}, nil).Once()
	lock := repo.PointCheckoutSourceLock{
		Source: model.PointCheckoutSource{
			SessionID: h.sessionID, CustomerID: h.customerID, MerchantProfileID: h.merchantPID,
		},
		ContractID: h.contractID, DecisionID: h.decisionID,
	}
	h.pointSessionTx.EXPECT().LockPublishedPointCheckoutByContractID(h.ctx, h.contractID).Return(lock, nil).Once()
	h.pointSessionTx.EXPECT().ReadPointFinancialConfirmationByContract(h.ctx, h.contractID).Return(model.PointCheckoutFinancialConfirmation{
		Source: lock.Source, DecisionID: h.decisionID, ContractID: h.contractID,
	}, nil).Once()

	err := h.uc.ApplyPointUpfrontPaymentTerminalFailure(h.ctx, h.tx, h.contractID, h.now)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
}

func TestApplyPointUpfrontPaymentTerminalFailure_RejectsUnknownAttemptState(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	sessionIDCopy := h.sessionID
	pending := model.Contract{
		ID: h.contractID, CustomerID: h.customerID, DecisionID: h.decisionID,
		MerchantProfileID: h.merchantPID, PointCheckoutSessionID: &sessionIDCopy,
		Status: model.PaymentPendingContractStatus,
	}

	h.contractTx.EXPECT().GetByID(h.ctx, h.contractID).Return(pending, nil).Once()
	h.customerTx.EXPECT().LockByID(h.ctx, h.customerID).Return(model.CustomerProfile{ID: h.customerID}, nil).Once()
	h.contractTx.EXPECT().LockByID(h.ctx, h.contractID).Return(pending, nil).Once()
	h.installTx.EXPECT().LockByContractID(h.ctx, h.contractID).Return(nil, nil).Once()
	h.attemptTx.EXPECT().LockAllByContractID(h.ctx, h.contractID).Return([]model.PaymentAttempt{{
		Purpose: model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
		State:   model.ReconciliationRequiredPaymentAttemptState,
	}}, nil).Once()
	lock := repo.PointCheckoutSourceLock{
		Source: model.PointCheckoutSource{
			SessionID: h.sessionID, CustomerID: h.customerID, MerchantProfileID: h.merchantPID,
		},
		ContractID: h.contractID, DecisionID: h.decisionID,
	}
	h.pointSessionTx.EXPECT().LockPublishedPointCheckoutByContractID(h.ctx, h.contractID).Return(lock, nil).Once()
	h.pointSessionTx.EXPECT().ReadPointFinancialConfirmationByContract(h.ctx, h.contractID).Return(model.PointCheckoutFinancialConfirmation{
		Source: lock.Source, DecisionID: h.decisionID, ContractID: h.contractID,
	}, nil).Once()

	err := h.uc.ApplyPointUpfrontPaymentTerminalFailure(h.ctx, h.tx, h.contractID, h.now)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
}

func TestApplyPointUpfrontPaymentTerminalFailure_IgnoresOutletContract(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.contractTx.EXPECT().GetByID(h.ctx, h.contractID).Return(model.Contract{
		ID: h.contractID, CustomerID: h.customerID, Status: model.PaymentPendingContractStatus,
	}, nil).Once()

	require.NoError(t, h.uc.ApplyPointUpfrontPaymentTerminalFailure(h.ctx, h.tx, h.contractID, h.now))
}

func TestRecoverConfirmedPointTerminalUpfrontFailures_CancelsPersistedPendingContract(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(0, 2)
	sessionIDCopy := h.sessionID
	pending := model.Contract{
		ID: h.contractID, CustomerID: h.customerID, DecisionID: h.decisionID,
		MerchantProfileID: h.merchantPID, PointCheckoutSessionID: &sessionIDCopy,
		Status: model.PaymentPendingContractStatus,
	}

	h.contractTx.EXPECT().ListConfirmedPointTerminalUpfrontFailureContractIDs(h.ctx, h.now, 25).
		Return([]model.ContractID{h.contractID}, nil).Once()

	h.contractTx.EXPECT().GetByID(h.ctx, h.contractID).Return(pending, nil).Once()
	h.customerTx.EXPECT().LockByID(h.ctx, h.customerID).Return(model.CustomerProfile{ID: h.customerID}, nil).Once()
	h.contractTx.EXPECT().LockByID(h.ctx, h.contractID).Return(pending, nil).Once()
	h.installTx.EXPECT().LockByContractID(h.ctx, h.contractID).Return(nil, nil).Once()
	h.attemptTx.EXPECT().LockAllByContractID(h.ctx, h.contractID).Return([]model.PaymentAttempt{{
		ID: model.PaymentAttemptID{3}, ContractID: h.contractID,
		Purpose: model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
		State:   model.FailedPaymentAttemptState, FinancialOutcomeResolved: true,
	}}, nil).Once()
	lock := repo.PointCheckoutSourceLock{
		Source: model.PointCheckoutSource{
			SessionID: h.sessionID, CustomerID: h.customerID, MerchantProfileID: h.merchantPID,
		},
		ContractID: h.contractID, DecisionID: h.decisionID,
	}
	h.pointSessionTx.EXPECT().LockPublishedPointCheckoutByContractID(h.ctx, h.contractID).Return(lock, nil).Once()
	h.pointSessionTx.EXPECT().ReadPointFinancialConfirmationByContract(h.ctx, h.contractID).Return(model.PointCheckoutFinancialConfirmation{
		Source: lock.Source, DecisionID: h.decisionID, ContractID: h.contractID,
	}, nil).Once()
	h.contractTx.EXPECT().MarkCanceledFromPaymentPending(h.ctx, h.contractID, h.now, h.now).
		Return(model.Contract{ID: h.contractID, Status: model.CanceledContractStatus}, nil).Once()
	h.installTx.EXPECT().ExpireOfferedByContractID(h.ctx, h.contractID, h.now).Return(int64(1), nil).Once()
	h.chargeTx.EXPECT().CancelOfferedByContractID(h.ctx, h.contractID, h.now).Return(int64(1), nil).Once()
	h.sessionTx.EXPECT().MarkCanceledSafely(h.ctx, h.sessionID, model.TechnicalFailureCheckoutReason, h.now).Return(model.CheckoutSession{}, nil).Once()

	recovered, err := h.uc.RecoverConfirmedPointTerminalUpfrontFailures(h.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, recovered)
}

func TestRecoverConfirmedPointTerminalUpfrontFailures_RotatesConflictingContract(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(0, 3)
	poisonID := model.ContractID{9}
	sessionIDCopy := h.sessionID
	poison := model.Contract{
		ID: poisonID, CustomerID: h.customerID, DecisionID: h.decisionID,
		MerchantProfileID: h.merchantPID, PointCheckoutSessionID: &sessionIDCopy,
		Status: model.PaymentPendingContractStatus, CreditOwnerID: model.CreditOwnerID{9},
	}
	pending := model.Contract{
		ID: h.contractID, CustomerID: h.customerID, DecisionID: h.decisionID,
		MerchantProfileID: h.merchantPID, PointCheckoutSessionID: &sessionIDCopy,
		Status: model.PaymentPendingContractStatus,
	}

	h.contractTx.EXPECT().ListConfirmedPointTerminalUpfrontFailureContractIDs(h.ctx, h.now, 25).
		Return([]model.ContractID{poisonID, h.contractID}, nil).Once()

	h.contractTx.EXPECT().GetByID(h.ctx, poisonID).Return(poison, nil).Once()
	h.customerTx.EXPECT().LockByID(h.ctx, h.customerID).Return(model.CustomerProfile{
		ID: h.customerID, CreditOwnerID: model.CreditOwnerID{8},
	}, nil).Once()
	h.contractTx.EXPECT().LockByID(h.ctx, poisonID).Return(poison, nil).Once()
	h.contractCQ.EXPECT().GetByID(h.ctx, poisonID).Return(poison, nil).Once()
	h.contractTx.EXPECT().TouchPaymentPendingUpdatedAt(h.ctx, poisonID, h.now).Return(nil).Once()

	h.contractTx.EXPECT().GetByID(h.ctx, h.contractID).Return(pending, nil).Once()
	h.customerTx.EXPECT().LockByID(h.ctx, h.customerID).Return(model.CustomerProfile{ID: h.customerID}, nil).Once()
	h.contractTx.EXPECT().LockByID(h.ctx, h.contractID).Return(pending, nil).Once()
	h.installTx.EXPECT().LockByContractID(h.ctx, h.contractID).Return(nil, nil).Once()
	h.attemptTx.EXPECT().LockAllByContractID(h.ctx, h.contractID).Return([]model.PaymentAttempt{{
		ID: model.PaymentAttemptID{3}, ContractID: h.contractID,
		Purpose: model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
		State:   model.FailedPaymentAttemptState, FinancialOutcomeResolved: true,
	}}, nil).Once()
	lock := repo.PointCheckoutSourceLock{
		Source: model.PointCheckoutSource{
			SessionID: h.sessionID, CustomerID: h.customerID, MerchantProfileID: h.merchantPID,
		},
		ContractID: h.contractID, DecisionID: h.decisionID,
	}
	h.pointSessionTx.EXPECT().LockPublishedPointCheckoutByContractID(h.ctx, h.contractID).Return(lock, nil).Once()
	h.pointSessionTx.EXPECT().ReadPointFinancialConfirmationByContract(h.ctx, h.contractID).Return(model.PointCheckoutFinancialConfirmation{
		Source: lock.Source, DecisionID: h.decisionID, ContractID: h.contractID,
	}, nil).Once()
	h.contractTx.EXPECT().MarkCanceledFromPaymentPending(h.ctx, h.contractID, h.now, h.now).
		Return(model.Contract{ID: h.contractID, Status: model.CanceledContractStatus}, nil).Once()
	h.installTx.EXPECT().ExpireOfferedByContractID(h.ctx, h.contractID, h.now).Return(int64(1), nil).Once()
	h.chargeTx.EXPECT().CancelOfferedByContractID(h.ctx, h.contractID, h.now).Return(int64(1), nil).Once()
	h.sessionTx.EXPECT().MarkCanceledSafely(h.ctx, h.sessionID, model.TechnicalFailureCheckoutReason, h.now).Return(model.CheckoutSession{}, nil).Once()

	recovered, err := h.uc.RecoverConfirmedPointTerminalUpfrontFailures(h.ctx)
	require.Error(t, err)
	require.Equal(t, 1, recovered)
}

func TestApplyPaymentRetryableFailure_StillReopensOutletCheckout(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	processing := h.session(withStatus(model.ProcessingCheckoutSessionStatus), withContract(h.contractID))
	reopened := h.session(withContract(h.contractID))
	h.sessionTx.EXPECT().LockByContractID(h.ctx, h.contractID).Return(processing, nil).Once()
	h.sessionTx.EXPECT().
		UpdateStatus(h.ctx, h.sessionID, model.OpenCheckoutSessionStatus, h.now).
		Return(reopened, nil).Once()

	require.NoError(t, h.uc.ApplyPaymentRetryableFailure(h.ctx, h.tx, h.contractID, h.now))
}
