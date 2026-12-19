package decisionuc_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/circuitbreaker"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
)

// countingReference records GetOutlet calls and returns a scripted result.
type countingReference struct {
	decisionuc.AllowNewCheckoutReference

	calls  atomic.Int32
	outlet func(
		merchantID model.ExternalMerchantID,
		outletID model.ExternalOutletID,
	) (extmerchant.OutletRef, error)
}

func (r *countingReference) GetOutlet(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
) (extmerchant.OutletRef, error) {
	r.calls.Add(1)

	if r.outlet != nil {
		return r.outlet(merchantID, outletID)
	}

	return r.AllowNewCheckoutReference.GetOutlet(ctx, merchantID, outletID)
}

func admissionCreateInput(
	externalSubjectID model.ExternalSubjectID,
	posGpsID model.ExternalPosGpsID,
) decisionuc.CreateInput {
	return decisionuc.CreateInput{
		CheckoutKey:       "checkout-key",
		ExternalSubjectID: externalSubjectID,
		PurchaseContext: decisionuc.PurchaseContext{
			Channel:          model.POSPurchaseChannel,
			ExternalPosGpsID: posGpsID,
		},
		CreditKind:           model.PayInInstallmentsCreditKind,
		RequestedAmountMinor: 100_000,
		Currency:             model.IRRCurrency,
	}
}

func TestCreate_Admission_DeniedBlocksNewOriginationBeforeTx(t *testing.T) {
	t.Parallel()

	ctx := testRequestContext()
	now := time.Date(2026, 7, 30, 12, 0, 0, 0, time.UTC)
	deps := newCreateDeps(t, now)
	externalSubjectID, posGpsID, _, _, branch, _ := eligibleFixtures(now)

	ref := &countingReference{
		outlet: func(
			merchantID model.ExternalMerchantID,
			outletID model.ExternalOutletID,
		) (extmerchant.OutletRef, error) {
			return extmerchant.OutletRef{
				OutletID:         outletID,
				MerchantID:       merchantID,
				Status:           extmerchant.OperationalStatusInactive,
				AggregateVersion: 1,
				Versions: extmerchant.ReferenceVersions{
					MerchantAggregateVersion: 1,
					OutletAggregateVersion:   1,
				},
			}, nil
		},
	}
	deps.reference = ref

	// Only the peek runs; no write transaction is opened.
	deps.expectPeekOutlet(t, ctx, posGpsID, branch, nil)

	_, err := deps.newUseCase(t).Create(ctx, admissionCreateInput(externalSubjectID, posGpsID))
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden))
	require.EqualValues(t, 1, ref.calls.Load())
}

func TestCreate_Admission_ReplaySkipsMerchantReference(t *testing.T) {
	t.Parallel()

	ctx := testRequestContext()
	now := time.Date(2026, 7, 30, 12, 0, 0, 0, time.UTC)
	deps := newCreateDeps(t, now)
	externalSubjectID, posGpsID, _, _, _, _ := eligibleFixtures(now)

	ref := &countingReference{
		outlet: func(
			model.ExternalMerchantID,
			model.ExternalOutletID,
		) (extmerchant.OutletRef, error) {
			return extmerchant.OutletRef{}, errors.New("reference must not be called on replay")
		},
	}
	deps.reference = ref

	// The peek finds the existing Decision; the transaction then fails on an
	// unrelated error, which is enough to prove admission was never needed.
	deps.expectPeekReplay(t, ctx)
	deps.expectConnTx(ctx)
	deps.expectTxBindings()
	deps.decisionTx.EXPECT().GetByIdempotencyKey(ctx, testifymock.Anything).
		Return(model.Decision{}, cerr.InternalError(errors.New("boom"))).Once()

	_, err := deps.newUseCase(t).Create(ctx, admissionCreateInput(externalSubjectID, posGpsID))
	require.Error(t, err)
	require.Zero(t, ref.calls.Load())
}

func TestCreate_Admission_StalePeekAdmitsOutsideTxAndRetriesOnce(t *testing.T) {
	t.Parallel()

	ctx := testRequestContext()
	now := time.Date(2026, 7, 30, 12, 0, 0, 0, time.UTC)
	deps := newCreateDeps(t, now)
	externalSubjectID, posGpsID, customerProfile, merchantProfile, branch, _ := eligibleFixtures(now)

	ref := &countingReference{}
	deps.reference = ref

	// Stale peek: the outlet was not visible, so nothing was admitted up front.
	deps.expectPeekOutlet(t, ctx, posGpsID, model.MerchantOutlet{}, cerr.ResourceNotFound(errors.New("missing")))

	// Attempt 1 discovers a new origination without admission and rolls back.
	deps.expectConnTx(ctx)
	deps.expectTxBindings()
	deps.decisionTx.EXPECT().GetByIdempotencyKey(ctx, testifymock.Anything).
		Return(model.Decision{}, cerr.ResourceNotFound(errors.New("missing"))).Once()
	deps.customerProfileTx.EXPECT().LockByExternalSubjectID(ctx, externalSubjectID).Return(customerProfile, nil).Once()
	deps.merchantOutletTx.EXPECT().LockByPosGpsID(ctx, posGpsID).Return(branch, nil).Once()
	deps.merchantProfileTx.EXPECT().LockByMerchantID(ctx, branch.ExternalMerchantID).Return(merchantProfile, nil).Once()

	// Attempt 2 (after admission outside the Tx) must run exactly once more.
	// It stops at a missing outlet so the retry is observable without
	// duplicating the full approval flow (policy resolution never runs).
	deps.expectConnTx(ctx)
	deps.expectTxBindings()
	deps.decisionTx.EXPECT().GetByIdempotencyKey(ctx, testifymock.Anything).
		Return(model.Decision{}, cerr.ResourceNotFound(errors.New("missing"))).Once()
	deps.customerProfileTx.EXPECT().LockByExternalSubjectID(ctx, externalSubjectID).Return(customerProfile, nil).Once()
	deps.merchantOutletTx.EXPECT().LockByPosGpsID(ctx, posGpsID).
		Return(model.MerchantOutlet{}, cerr.ResourceNotFound(errors.New("branch missing"))).Once()

	_, err := deps.newUseCase(t).Create(ctx, admissionCreateInput(externalSubjectID, posGpsID))
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound))
	require.EqualValues(t, 1, ref.calls.Load(), "admission happens exactly once, outside the Tx")
}

func TestCreate_Admission_RetryIsBoundedWhenOutletKeepsChanging(t *testing.T) {
	t.Parallel()

	ctx := testRequestContext()
	now := time.Date(2026, 7, 30, 12, 0, 0, 0, time.UTC)
	deps := newCreateDeps(t, now)
	externalSubjectID, posGpsID, customerProfile, merchantProfile, branch, _ := eligibleFixtures(now)

	otherBranch := branch
	otherBranch.ExternalOutletID = model.ExternalOutletID(externalSubjectID)

	ref := &countingReference{}
	deps.reference = ref

	deps.expectPeekOutlet(t, ctx, posGpsID, model.MerchantOutlet{}, cerr.ResourceNotFound(errors.New("missing")))

	for _, resolved := range []model.MerchantOutlet{branch, otherBranch} {
		deps.expectConnTx(ctx)
		deps.expectTxBindings()
		deps.decisionTx.EXPECT().GetByIdempotencyKey(ctx, testifymock.Anything).
			Return(model.Decision{}, cerr.ResourceNotFound(errors.New("missing"))).Once()
		deps.customerProfileTx.EXPECT().LockByExternalSubjectID(ctx, externalSubjectID).Return(customerProfile, nil).Once()
		deps.merchantOutletTx.EXPECT().LockByPosGpsID(ctx, posGpsID).Return(resolved, nil).Once()
		deps.merchantProfileTx.EXPECT().LockByMerchantID(ctx, resolved.ExternalMerchantID).Return(merchantProfile, nil).Once()
	}

	_, err := deps.newUseCase(t).Create(ctx, admissionCreateInput(externalSubjectID, posGpsID))
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable))
	require.EqualValues(t, 1, ref.calls.Load(), "no unbounded admission loop")
}

func TestCreate_Admission_UnavailableReferenceFailsClosed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
	}{
		{name: "transport error", err: errors.New("connection refused")},
		{name: "circuit breaker open", err: circuitbreaker.ErrOpen},
		{name: "blocked contract", err: extmerchant.ErrBlocked},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx := testRequestContext()
			now := time.Date(2026, 7, 30, 12, 0, 0, 0, time.UTC)
			deps := newCreateDeps(t, now)
			externalSubjectID, posGpsID, _, _, branch, _ := eligibleFixtures(now)

			ref := &countingReference{
				outlet: func(
					model.ExternalMerchantID,
					model.ExternalOutletID,
				) (extmerchant.OutletRef, error) {
					return extmerchant.OutletRef{}, tt.err
				},
			}
			deps.reference = ref

			// Only the peek runs; an unknown admission never opens the write Tx.
			deps.expectPeekOutlet(t, ctx, posGpsID, branch, nil)

			_, err := deps.newUseCase(t).Create(ctx, admissionCreateInput(externalSubjectID, posGpsID))
			require.Error(t, err)
			require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable))
			require.False(t, cerr.IsCode(err, cerr.CodeForbidden))
			require.ErrorIs(t, err, tt.err)
			require.EqualValues(t, 1, ref.calls.Load())
		})
	}
}
