package checkoutsessionuc

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
	"github.com/parstis/bnpl-backend/test/support/agreementfixture"
)

// scriptedCheckoutReference counts GetOutlet calls and can deny or fail them
// via Merchant commercial facts (status / order-preparation-only).
type scriptedCheckoutReference struct {
	calls                atomic.Int32
	orderPreparationOnly bool
	err                  error
}

func (r *scriptedCheckoutReference) GetMerchant(
	_ context.Context,
	id model.ExternalMerchantID,
) (extmerchant.MerchantRef, error) {
	return extmerchant.MerchantRef{MerchantID: id, ContractingSubjectID: agreementfixture.ContractingSubjectID, CommercialStatus: extmerchant.OperationalStatusActive, AggregateVersion: 1}, nil
}

func (r *scriptedCheckoutReference) GetOutlet(
	_ context.Context,
	merchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
) (extmerchant.OutletRef, error) {
	r.calls.Add(1)

	if r.err != nil {
		return extmerchant.OutletRef{}, r.err
	}

	return extmerchant.OutletRef{
		AggregateVersion:     1,
		Presences:            []model.OutletPresence{model.OutletPresencePhysical, model.OutletPresenceVirtual},
		OutletID:             outletID,
		MerchantID:           merchantID,
		Status:               extmerchant.OperationalStatusActive,
		OrderPreparationOnly: r.orderPreparationOnly,
		Versions: extmerchant.ReferenceVersions{
			MerchantAggregateVersion: 1,
			OutletAggregateVersion:   1,
		},
	}, nil
}

func (r *scriptedCheckoutReference) ListMerchantOutlets(
	context.Context,
	model.ExternalMerchantID,
	uint32,
	string,
) (extmerchant.ListOutletsResult, error) {
	return extmerchant.ListOutletsResult{}, nil
}

// Confirm creates the Contract, so a fresh open → confirming claim is credit
// origination and must be admitted by Merchant Reference before any claim write.
func TestConfirm_FreshClaimRequiresMerchantAdmission(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(0, 1)

	open := h.session()
	ref := &scriptedCheckoutReference{orderPreparationOnly: true}
	h.uc.reference = ref
	h.decisions.revalidateOutput = decisionuc.RevalidateCheckoutOfferOutput{StillHonorable: true}

	// Only the beginConfirm lock runs. The claim lock/MarkConfirming/Saga start
	// mocks are intentionally absent: any such call fails the test.
	h.sessionTx.EXPECT().LockByID(h.ctx, h.sessionID).Return(open, nil).Once()
	h.expectCustomerLock()
	h.decisionTx.EXPECT().GetByID(h.ctx, h.decisionID).Return(model.Decision{ID: h.decisionID}, nil).Once()

	_, err := h.uc.Confirm(h.ctx, h.confirmInput(1))
	requireCerr(t, err, cerr.CodeForbidden, "error.new_checkout_not_allowed")

	require.EqualValues(t, 1, ref.calls.Load())
	require.Empty(t, h.contracts.calls, "denied admission must not originate a Contract")
}

func TestConfirm_FreshClaimFailsClosedWhenMerchantReferenceUnavailable(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(0, 1)

	open := h.session()
	ref := &scriptedCheckoutReference{err: errors.New("merchant reference unavailable")}
	h.uc.reference = ref
	h.decisions.revalidateOutput = decisionuc.RevalidateCheckoutOfferOutput{StillHonorable: true}

	h.sessionTx.EXPECT().LockByID(h.ctx, h.sessionID).Return(open, nil).Once()
	h.expectCustomerLock()
	h.decisionTx.EXPECT().GetByID(h.ctx, h.decisionID).Return(model.Decision{ID: h.decisionID}, nil).Once()

	_, err := h.uc.Confirm(h.ctx, h.confirmInput(1))
	require.Error(t, err)

	require.EqualValues(t, 1, ref.calls.Load())
	require.Empty(t, h.contracts.calls)
}

// Replay of an already-linked Contract (payment retry) is not origination and
// must keep working while Merchant Reference is down or has revoked admission.
func TestConfirm_ReplayOfLinkedContractDoesNotConsultMerchantReference(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(1, 1)

	ref := &scriptedCheckoutReference{err: errors.New("merchant reference unavailable")}
	h.uc.reference = ref

	existing := h.session(
		withStatus(model.VerifyPendingCheckoutSessionStatus),
		withContract(h.contractID),
	)
	prepared := h.createdContract(false)
	prepared.Contract.DecisionID = h.decisionID

	h.sessionTx.EXPECT().LockByID(h.ctx, h.sessionID).Return(existing, nil).Once()
	h.expectCustomerIdentityRead()
	h.contractCQ.EXPECT().GetByID(h.ctx, h.contractID).Return(prepared.Contract, nil).Once()
	h.expectCheckoutPaymentAttemptLoad(false)

	_, err := h.uc.Confirm(h.ctx, h.confirmInput(1))
	require.NoError(t, err)
	require.Zero(t, ref.calls.Load())
}

// A stale peek classified the request as replay, but the write Tx discovers it
// must originate. Denied admission must roll back with no checkout row created.
func TestCreatePartner_StalePeekWithDeniedAdmissionCreatesNothing(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(0, 1)

	ref := &scriptedCheckoutReference{orderPreparationOnly: true}
	h.uc.reference = ref

	profile := model.MerchantProfile{
		ID:                 h.merchantPID,
		ExternalMerchantID: h.merchantID,
		Status:             model.ActiveMerchantStatus,
		Jurisdiction:       model.IRJurisdiction,
	}
	h.merchantCQ.EXPECT().GetByMerchantID(h.ctx, h.merchantID).Return(profile, nil).Once()
	h.merchantTx.EXPECT().GetByMerchantID(h.ctx, h.merchantID).Return(profile, nil).Once()

	staleActive := h.session(func(s *model.CheckoutSession) { s.IdempotencyKey = testAttemptKey })
	h.peekSessionByKey = &staleActive

	previous := h.session(
		withStatus(model.CanceledCheckoutSessionStatus),
		func(s *model.CheckoutSession) { s.IdempotencyKey = "attempt-0" },
	)

	h.sessionTx.EXPECT().
		LockByMerchantIdempotencyKey(h.ctx, h.merchantPID, testAttemptKey).
		Return(model.CheckoutSession{}, cerr.ResourceNotFound(errors.New("no attempt for key"))).Once()
	h.sessionTx.EXPECT().
		LockByMerchantOrderID(h.ctx, h.merchantPID, testMerchantOrderID).
		Return(previous, nil).Once()

	// No outlet lock, return-destination lookup, or Create expectations: any
	// write-path call after the rollback would fail the test.
	_, err := h.uc.CreatePartner(h.ctx, h.partnerRequest())
	requireCerr(t, err, cerr.CodeForbidden, "error.new_checkout_not_allowed")
	require.EqualValues(t, 1, ref.calls.Load())
}
