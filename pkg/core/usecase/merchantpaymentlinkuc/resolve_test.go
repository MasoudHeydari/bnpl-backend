package merchantpaymentlinkuc

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/merchantpaymentlink"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestLoadUsableByPublicToken_RevokedTokenIsNotFound(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	token := mustPublicToken(t)
	link := sampleLink(token)
	link.Status = model.RevokedMerchantPaymentLinkStatus
	h.links.links = []model.MerchantPaymentLink{link}

	_, err := h.uc.LoadUsableByPublicToken(h.ctx, token)
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound))
}

func TestLoadUsableByPublicToken_RetiringWindowBoundaries(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	first := h.create("create-window")
	rotated, err := h.uc.Rotate(h.ctx, rotateInput(h, first.LinkID, "rotate-window", nil))
	require.NoError(t, err)
	require.NotNil(t, rotated.Retiring)

	usable, err := h.uc.LoadUsableByPublicToken(h.ctx, first.PublicToken)
	require.NoError(t, err)
	require.Equal(t, first.LinkID, usable.ID)

	h.advance(testDefaultGrace - time.Nanosecond)
	usable, err = h.uc.LoadUsableByPublicToken(h.ctx, first.PublicToken)
	require.NoError(t, err)
	require.Equal(t, model.RetiringMerchantPaymentLinkStatus, usable.Status)

	h.advance(time.Nanosecond)
	_, err = h.uc.LoadUsableByPublicToken(h.ctx, first.PublicToken)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

	h.advance(time.Minute)
	_, err = h.uc.LoadUsableByPublicToken(h.ctx, first.PublicToken)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

	historical, err := h.uc.LoadHistoricalByPublicToken(h.ctx, first.PublicToken)
	require.NoError(t, err)
	require.Equal(t, first.LinkID, historical.ID)
}

func TestLoadUsableByPublicToken_ExpiredRetiringTokenIsNotFound(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	token := mustPublicToken(t)
	until := h.now.Add(-time.Minute)
	link := sampleLink(token)
	link.Status = model.RetiringMerchantPaymentLinkStatus
	link.ValidUntil = &until
	h.links.links = []model.MerchantPaymentLink{link}

	_, err := h.uc.LoadUsableByPublicToken(h.ctx, token)
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound))
}

func TestLoadUsableByPublicToken_ActiveFreezesPaymentLinkChannel(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	token := mustPublicToken(t)
	link := sampleLink(token)
	h.links.links = []model.MerchantPaymentLink{link}

	got, err := h.uc.LoadUsableByPublicToken(h.ctx, token)
	require.NoError(t, err)
	require.Equal(t, model.PaymentLinkPurchaseChannel, got.PurchaseChannel)
	require.Equal(t, model.ActiveMerchantPaymentLinkStatus, got.Status)
}

func mustPublicToken(t *testing.T) string {
	t.Helper()

	token, err := merchantpaymentlink.GeneratePublicToken(hRandomReader{})
	require.NoError(t, err)

	return token
}

func sampleLink(token string) model.MerchantPaymentLink {
	id := model.MerchantPaymentLinkID(uuid.New())

	return model.MerchantPaymentLink{
		ID:                id,
		RootLinkID:        id,
		MerchantProfileID: model.MerchantProfileID(uuid.New()),
		MerchantOutletID:  model.MerchantOutletID(uuid.New()),

		PurchaseChannel: model.PaymentLinkPurchaseChannel,
		PublicToken:     token,
		Status:          model.ActiveMerchantPaymentLinkStatus,
		Version:         1,
		ValidFrom:       time.Now().UTC(),
	}
}

type hRandomReader struct{}

func (hRandomReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(i + 1)
	}

	return len(p), nil
}

func TestResolvePublicRejectsProjectionBehindReferenceFloor(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	link := configureRateLimitDisplay(t, h)
	h.links.staleOutletProjection = true

	output, err := h.uc.ResolvePublic(h.ctx, ResolvePublicInput{PublicToken: link.PublicToken})
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound))
	require.Empty(t, output.OutletDisplayName)
}
