package merchantterminaluc

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// recordingReference is a Merchant Reference double that counts GetOutlet calls
// and can deny, fail, or run a hook (to simulate concurrent state changes).
type recordingReference struct {
	calls atomic.Int32

	terminalSetupAllowed bool
	orderPreparationOnly bool
	mismatchedOutlet     bool
	err                  error
	onCall               func()
}

func (r *recordingReference) GetMerchant(
	context.Context,
	model.ExternalMerchantID,
) (extmerchant.MerchantRef, error) {
	return extmerchant.MerchantRef{}, nil
}

func (r *recordingReference) GetOutlet(
	_ context.Context,
	merchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
) (extmerchant.OutletRef, error) {
	r.calls.Add(1)

	if r.onCall != nil {
		r.onCall()
	}

	if r.err != nil {
		return extmerchant.OutletRef{}, r.err
	}

	if r.mismatchedOutlet {
		outletID = model.ExternalOutletID(uuid.New())
	}

	return extmerchant.OutletRef{
		AggregateVersion:     1,
		Presences:            []model.OutletPresence{model.OutletPresencePhysical, model.OutletPresenceVirtual},
		OutletID:             outletID,
		MerchantID:           merchantID,
		Status:               extmerchant.OperationalStatusActive,
		OrderPreparationOnly: r.orderPreparationOnly,
		Bnpl: extmerchant.BnplOutletAccess{
			Versions:             extmerchant.BnplAccessVersions{MerchantAggregateVersion: 1, OutletAggregateVersion: 1, ParticipationAggregateVersion: 1},
			TerminalSetupAllowed: r.terminalSetupAllowed,
			NewCheckoutAllowed:   true,
		},
	}, nil
}

func (r *recordingReference) ListMerchantOutlets(
	context.Context,
	model.ExternalMerchantID,
	uint32,
	string,
) (extmerchant.ListOutletsResult, error) {
	return extmerchant.ListOutletsResult{}, nil
}

func provisionInputFor(h *harness, key string) ProvisionInput {
	return ProvisionInput{
		ExternalMerchantID: h.merchantID,
		ExternalOutletID:   h.outletID,
		IdempotencyKey:     key,
	}
}

func TestProvisionNewTerminalRequiresMerchantReferenceAdmission(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	ref := &recordingReference{terminalSetupAllowed: false}
	h.uc.reference = ref

	_, err := h.uc.Provision(h.ctx, provisionInputFor(h, "provision-1"))
	requireCode(t, err, cerr.CodeForbidden)

	require.EqualValues(t, 1, ref.calls.Load())
	require.Empty(t, h.terminals.terminals)
	require.Empty(t, h.terminals.credentials)
	require.Empty(t, h.terminals.deliveries)
	require.Zero(t, h.terminals.createTerminalCalls)
}

func TestProvisionNewTerminalFailsClosedOnReferenceDenialsAndErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		ref      *recordingReference
		wantCode cerr.Code
		wantErr  error
	}{
		{
			name:     "order preparation only",
			ref:      &recordingReference{terminalSetupAllowed: true, orderPreparationOnly: true},
			wantCode: cerr.CodeForbidden,
		},
		{
			name:     "reference identity mismatch",
			ref:      &recordingReference{terminalSetupAllowed: true, mismatchedOutlet: true},
			wantCode: cerr.CodeForbidden,
		},
		{
			name:    "reference unavailable",
			ref:     &recordingReference{err: extmerchant.ErrBlocked},
			wantErr: extmerchant.ErrBlocked,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t)
			h.uc.reference = tt.ref

			_, err := h.uc.Provision(h.ctx, provisionInputFor(h, "provision-1"))
			require.Error(t, err)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				requireCode(t, err, tt.wantCode)
			}

			require.EqualValues(t, 1, tt.ref.calls.Load())
			require.Empty(t, h.terminals.terminals)
			require.Empty(t, h.terminals.credentials)
		})
	}
}

func TestProvisionAdmitsExactlyOnceBeforeAnyWrite(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	ref := &recordingReference{terminalSetupAllowed: true}

	var writesAtAdmission int

	ref.onCall = func() { writesAtAdmission = h.terminals.writes }
	h.uc.reference = ref

	out, err := h.uc.Provision(h.ctx, provisionInputFor(h, "provision-1"))
	require.NoError(t, err)
	require.False(t, out.Replayed)

	require.EqualValues(t, 1, ref.calls.Load())
	require.Zero(t, writesAtAdmission, "admission must precede every terminal write")
	require.Len(t, h.terminals.terminals, 1)
}

// A concurrent provisioner wins the outlet between this call's first (rolled
// back) attempt and its admitted retry. The retry re-classifies under the outlet
// lock and must not create a second terminal.
func TestProvisionConcurrentTerminalAfterAdmissionDoesNotCreateSecondTerminal(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	ref := &recordingReference{terminalSetupAllowed: true}
	h.uc.reference = ref

	ref.onCall = func() {
		h.terminals.terminals = append(h.terminals.terminals, model.MerchantTerminal{
			ID:                 model.MerchantTerminalID(uuid.New()),
			MerchantOutletID:   h.outlets.byExternal[h.outletID].ID,
			ExternalMerchantID: h.merchantID,
			Status:             model.ActiveMerchantTerminalStatus,
		})
	}

	_, err := h.uc.Provision(h.ctx, provisionInputFor(h, "provision-1"))
	requireCode(t, err, cerr.CodeConflict)

	require.EqualValues(t, 1, ref.calls.Load())
	require.Len(t, h.terminals.terminals, 1, "one terminal per outlet")
	require.Zero(t, h.terminals.createTerminalCalls)
}

func TestProvisionExactReplayDoesNotRequireMerchantReference(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	first := h.provision()

	ref := &recordingReference{err: errors.New("merchant service down")}
	h.uc.reference = ref

	h.advance(time.Minute)

	again, err := h.uc.Provision(h.ctx, provisionInputFor(h, "provision-1"))
	require.NoError(t, err)

	require.True(t, again.Replayed)
	require.Equal(t, first.APIKey, again.APIKey)
	require.Equal(t, first.TerminalID, again.TerminalID)
	require.Zero(t, ref.calls.Load(), "replay must not consult Merchant Reference")
	require.Len(t, h.terminals.terminals, 1)
}

func TestProvisionExactReplayIgnoresRevokedTerminalSetup(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	first := h.provision()

	ref := &recordingReference{terminalSetupAllowed: false}
	h.uc.reference = ref

	again, err := h.uc.Provision(h.ctx, provisionInputFor(h, "provision-1"))
	require.NoError(t, err)
	require.True(t, again.Replayed)
	require.Equal(t, first.APIKey, again.APIKey)
	require.Zero(t, ref.calls.Load())
}

func TestProvisionExpiredReplayDoesNotRequireMerchantReference(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.provision()

	ref := &recordingReference{err: errors.New("merchant service down")}
	h.uc.reference = ref

	h.advance(testDeliveryTTL)

	_, err := h.uc.Provision(h.ctx, provisionInputFor(h, "provision-1"))
	requireCode(t, err, cerr.CodeIdempotencyConflict)
	require.Zero(t, ref.calls.Load())
	require.Len(t, h.terminals.terminals, 1)
}

func TestProvisionReplayAfterRetiredCredentialDoesNotRequireMerchantReference(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	first := h.provision()

	_, err := h.uc.Rotate(h.ctx, rotateInput(h, "rotate-1", nil))
	require.NoError(t, err)

	_, err = h.uc.Retire(h.ctx, RetireInput{
		ExternalMerchantID: h.merchantID,
		ExternalOutletID:   h.outletID,
		CredentialID:       first.CredentialID,
	})
	require.NoError(t, err)

	ref := &recordingReference{err: errors.New("merchant service down")}
	h.uc.reference = ref

	_, err = h.uc.Provision(h.ctx, provisionInputFor(h, "provision-1"))
	requireCode(t, err, cerr.CodeIdempotencyConflict)
	require.Zero(t, ref.calls.Load())
	require.Len(t, h.terminals.terminals, 1)
}

func TestProvisionExistingTerminalWithDifferentKeyDoesNotRequireMerchantReference(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.provision()

	ref := &recordingReference{err: errors.New("merchant service down")}
	h.uc.reference = ref

	_, err := h.uc.Provision(h.ctx, provisionInputFor(h, "another"))
	requireCode(t, err, cerr.CodeConflict)
	require.Zero(t, ref.calls.Load())
}

func TestProvisionLocalValidationRunsBeforeMerchantReference(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	ref := &recordingReference{terminalSetupAllowed: true}
	h.uc.reference = ref

	_, err := h.uc.Provision(h.ctx, provisionInputFor(h, ""))
	requireCode(t, err, cerr.CodeInvalidArgument)

	h.profiles.profiles[h.merchantID] = model.MerchantProfile{
		ID:                 h.profiles.profiles[h.merchantID].ID,
		ExternalMerchantID: h.merchantID,
		Status:             model.SuspendedMerchantStatus,
	}

	_, err = h.uc.Provision(h.ctx, provisionInputFor(h, "k"))
	requireCode(t, err, cerr.CodeConflict)

	require.Zero(t, ref.calls.Load(), "local rejections must not call Merchant Reference")
}
