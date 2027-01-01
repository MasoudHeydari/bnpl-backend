package checkoutsessionuc

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/saga"
)

func TestCheckoutConflictRecoveryRequiresMatchingPurchaseChannel(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name              string
		winnerChannel     model.PurchaseChannel
		requestChannel    model.PurchaseChannel
		wantChannelReject bool
	}{
		{name: "same channel", winnerChannel: model.OnlinePurchaseChannel, requestChannel: model.OnlinePurchaseChannel},
		{name: "different channel", winnerChannel: model.OnlinePurchaseChannel, requestChannel: model.POSPurchaseChannel, wantChannelReject: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t)
			h.expectPool(1, 0)
			h.merchantCQ.EXPECT().GetByMerchantID(h.ctx, h.merchantID).Return(model.MerchantProfile{
				ID:                 h.merchantPID,
				ExternalMerchantID: h.merchantID,
				Status:             model.ActiveMerchantStatus,
				Jurisdiction:       model.IRJurisdiction,
			}, nil).Once()

			originalTerminal := model.MerchantTerminalID(uuid.New())
			winner := h.session(func(s *model.CheckoutSession) {
				s.PurchaseChannel = tt.winnerChannel
				s.MerchantTerminalID = &originalTerminal
			})
			h.peekSessionByKey = &winner

			req := h.partnerRequest()
			require.NotEqual(t, originalTerminal, req.MerchantTerminalID)

			got, result, err := h.uc.resolveSessionAfterConflict(
				h.ctx,
				req.CheckoutSessionRequest,
				nil,
				req.CustomerPhone,
				tt.requestChannel,
			)
			if tt.wantChannelReject {
				requireCerr(t, err, cerr.CodeIdempotencyConflict, merchantOrderConflict)

				return
			}

			require.NoError(t, err)
			require.Equal(t, CreateResultAlreadyExists, result)
			require.Equal(t, winner, got)
			require.Equal(t, originalTerminal, *got.MerchantTerminalID)
		})
	}
}

func TestCheckoutMissingOrInvalidStoredChannelCannotOriginate(t *testing.T) {
	t.Parallel()

	for _, channel := range []model.PurchaseChannel{"", "invalid"} {
		t.Run("channel="+string(channel), func(t *testing.T) {
			t.Parallel()

			h := newHarness(t)
			session := h.session(func(s *model.CheckoutSession) { s.PurchaseChannel = channel })

			// Do not even open a connection: an invalid persisted channel must
			// not advance the Decision generation or contact Merchant Reference.
			_, _, err := h.uc.evaluateSession(h.ctx, session)
			require.Error(t, err)
			require.True(t, cerr.IsCode(err, cerr.CodeInternalError))

			_, err = h.uc.admitSessionOrigination(h.ctx, session)
			require.Error(t, err)
			require.True(t, cerr.IsCode(err, cerr.CodeInternalError))
			require.Empty(t, h.decisions.calls)
		})
	}
}

func TestMonthlyRolloverBeforeContractCanReconfirm(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	err := cerr.NewPublic(
		cerr.CodeConflict,
		"error.monthly_previous_cycle_unpaid",
		nil,
		cerr.Details{
			Violations: []cerr.Violation{{Code: "MONTHLY_PREVIOUS_CYCLE_UNPAID"}},
		},
	)
	result, handled := classifyConfirmationPrepareError(
		err,
		1,
		8,
		time.Second,
		time.Minute,
		h.now,
	)
	require.True(t, handled)
	require.Equal(t, saga.StepOutcomeCompensate, result.Outcome)
	require.Nil(t, result.RetryAt)
}
