package merchantterminaluc

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestProvisionRequiresApprovalForTheExactChannel(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name      string
		requested model.PurchaseChannel
		status    model.EligibilityStatus
	}{
		{name: "online approval cannot provision POS", requested: model.POSPurchaseChannel},
		{name: "suspended online", requested: model.OnlinePurchaseChannel, status: model.SuspendedEligibilityStatus},
		{name: "pending online", requested: model.OnlinePurchaseChannel, status: model.RequestedEligibilityStatus},
		{name: "revoked online", requested: model.OnlinePurchaseChannel, status: model.RevokedEligibilityStatus},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t)
			ref := &recordingReference{}
			h.uc.reference = ref

			if tc.status != "" {
				row := h.channel(tc.requested)
				row.Status = tc.status
				h.channels.set(row)
			}

			input := provisionInputFor(h, "provision-1")
			input.Channel = tc.requested

			_, err := h.uc.Provision(h.ctx, input)
			requireCode(t, err, cerr.CodeForbidden)
			var public *cerr.Error
			require.ErrorAs(t, err, &public)
			require.EqualValues(t, "error.terminal_setup_not_allowed", public.MessageKey)
			require.Zero(t, ref.calls.Load())
			require.Zero(t, h.terminals.writes)
		})
	}
}

func TestProvisionMatchesAuthoritativeOutletPresenceToApprovedChannel(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		channel  model.PurchaseChannel
		presence model.OutletPresence
		allowed  bool
	}{
		{name: "online virtual", channel: model.OnlinePurchaseChannel, presence: model.OutletPresenceVirtual, allowed: true},
		{name: "POS physical", channel: model.POSPurchaseChannel, presence: model.OutletPresencePhysical, allowed: true},
		{name: "online physical only", channel: model.OnlinePurchaseChannel, presence: model.OutletPresencePhysical},
		{name: "POS virtual only", channel: model.POSPurchaseChannel, presence: model.OutletPresenceVirtual},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t)
			row := h.channel(model.OnlinePurchaseChannel)
			row.Channel = tc.channel
			h.channels.set(row)
			ref := &recordingReference{presences: []model.OutletPresence{tc.presence}}
			h.uc.reference = ref
			input := provisionInputFor(h, "provision-1")
			input.Channel = tc.channel

			out, err := h.uc.Provision(h.ctx, input)
			require.EqualValues(t, 1, ref.calls.Load())

			if !tc.allowed {
				requireCode(t, err, cerr.CodeForbidden)
				require.Zero(t, h.terminals.writes)

				return
			}

			require.NoError(t, err)
			require.False(t, out.Replayed)
			require.Len(t, h.terminals.terminals, 1)
			require.Equal(t, tc.channel, h.terminals.terminals[0].Channel)
		})
	}
}

func TestProvisionRechecksLocalChannelAfterExternalAdmission(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	ref := &recordingReference{onCall: func() {
		row := h.channel(model.OnlinePurchaseChannel)
		row.Status = model.RevokedEligibilityStatus
		h.channels.set(row)
	}}
	h.uc.reference = ref

	_, err := h.uc.Provision(h.ctx, provisionInputFor(h, "provision-1"))
	requireCode(t, err, cerr.CodeForbidden)
	require.EqualValues(t, 1, ref.calls.Load())
	require.Equal(t, 2, h.channels.reads)
	require.Zero(t, h.terminals.writes)
}

func TestProvisionExactReplayDoesNotConsultChannelAfterRevocation(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	first := h.provision()
	row := h.channel(model.OnlinePurchaseChannel)
	row.Status = model.RevokedEligibilityStatus
	h.channels.set(row)
	h.channels.err = errors.New("channel repository must not be used by replay")
	channelReads := h.channels.reads
	ref := &recordingReference{err: errors.New("merchant service down")}
	h.uc.reference = ref

	again, err := h.uc.Provision(h.ctx, provisionInputFor(h, "provision-1"))
	require.NoError(t, err)
	require.True(t, again.Replayed)
	require.Equal(t, first.APIKey, again.APIKey)
	require.Equal(t, first.TerminalID, again.TerminalID)
	require.Equal(t, channelReads, h.channels.reads)
	require.Zero(t, ref.calls.Load())
}
