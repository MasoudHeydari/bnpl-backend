package merchantpaymentlinkuc

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func rotateInput(h *harness, linkID model.MerchantPaymentLinkID, key string, grace *time.Duration) RotateInput {
	return RotateInput{
		ExternalMerchantID: h.merchantID,
		OutletScope:        model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
		LinkID:             linkID,
		GracePeriod:        grace,
		IdempotencyKey:     key,
	}
}

func TestRotateCreatesNextVersionAndRetiresPrevious(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	first := h.create("create-1")

	out, err := h.uc.Rotate(h.ctx, rotateInput(h, first.LinkID, "rotate-1", nil))
	require.NoError(t, err)

	require.False(t, out.Replayed)
	require.EqualValues(t, 2, out.Version)
	require.NotEmpty(t, out.PublicToken)
	require.NotEqual(t, first.PublicToken, out.PublicToken)
	require.Equal(t, first.RootLinkID, out.RootLinkID)
	require.NotNil(t, out.Retiring)
	require.Equal(t, first.LinkID, out.Retiring.LinkID)
	require.EqualValues(t, 1, out.Retiring.Version)
	require.Equal(t, h.now.Add(testDefaultGrace), out.Retiring.ValidUntil)

	old, err := h.links.GetByID(h.ctx, first.LinkID)
	require.NoError(t, err)
	require.Equal(t, model.RetiringMerchantPaymentLinkStatus, old.Status)
	require.True(t, old.IsAcceptableAt(h.now))
}

func TestRotateExplicitGraceKeepsPreviousUntilDeadline(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	first := h.create("create-1")
	grace := 2 * time.Hour

	out, err := h.uc.Rotate(h.ctx, rotateInput(h, first.LinkID, "rotate-explicit", &grace))
	require.NoError(t, err)
	require.NotNil(t, out.Retiring)
	require.Equal(t, h.now.Add(grace), out.Retiring.ValidUntil)

	old, err := h.links.GetByID(h.ctx, first.LinkID)
	require.NoError(t, err)
	require.Equal(t, model.RetiringMerchantPaymentLinkStatus, old.Status)
	require.True(t, old.IsAcceptableAt(h.now.Add(grace-time.Nanosecond)))
	require.False(t, old.IsAcceptableAt(h.now.Add(grace)))
}

func TestRotateZeroGraceExpiresPreviousImmediately(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	first := h.create("create-1")

	zero := time.Duration(0)

	out, err := h.uc.Rotate(h.ctx, rotateInput(h, first.LinkID, "rotate-1", &zero))
	require.NoError(t, err)
	require.Nil(t, out.Retiring)

	old, err := h.links.GetByID(h.ctx, first.LinkID)
	require.NoError(t, err)
	require.Equal(t, model.ExpiredMerchantPaymentLinkStatus, old.Status)
	require.False(t, old.IsAcceptableAt(h.now))
}

func TestRotateRefusedWhileGraceIsRunning(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	first := h.create("create-1")

	_, err := h.uc.Rotate(h.ctx, rotateInput(h, first.LinkID, "rotate-1", nil))
	require.NoError(t, err)

	_, err = h.uc.Rotate(h.ctx, rotateInput(h, first.RootLinkID, "rotate-2", nil))
	requireCode(t, err, cerr.CodeConflict)
}

func TestRotateAllowedAfterGraceElapsed(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	first := h.create("create-1")

	second, err := h.uc.Rotate(h.ctx, rotateInput(h, first.LinkID, "rotate-1", nil))
	require.NoError(t, err)

	h.advance(testDefaultGrace)

	third, err := h.uc.Rotate(h.ctx, rotateInput(h, second.LinkID, "rotate-2", nil))
	require.NoError(t, err)
	require.EqualValues(t, 3, third.Version)

	byVersion := map[int64]model.MerchantPaymentLinkStatus{}
	for _, link := range h.links.links {
		byVersion[link.Version] = link.Status
	}

	require.Equal(t, model.ExpiredMerchantPaymentLinkStatus, byVersion[1])
	require.Equal(t, model.RetiringMerchantPaymentLinkStatus, byVersion[2])
	require.Equal(t, model.ActiveMerchantPaymentLinkStatus, byVersion[3])
}

func TestRotateReplaysSameKeyForSameIdempotencyKey(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	first := h.create("create-1")

	rotated, err := h.uc.Rotate(h.ctx, rotateInput(h, first.LinkID, "rotate-1", nil))
	require.NoError(t, err)

	links := len(h.links.links)

	h.advance(time.Minute)

	again, err := h.uc.Rotate(h.ctx, rotateInput(h, first.LinkID, "rotate-1", nil))
	require.NoError(t, err)

	require.True(t, again.Replayed)
	require.Equal(t, rotated.PublicToken, again.PublicToken)
	require.Equal(t, rotated.LinkID, again.LinkID)
	require.Len(t, h.links.links, links)
}

func TestRotateIdempotencyConflictOnDifferentGrace(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	first := h.create("create-1")

	_, err := h.uc.Rotate(h.ctx, rotateInput(h, first.LinkID, "rotate-1", nil))
	require.NoError(t, err)

	other := 2 * time.Hour

	_, err = h.uc.Rotate(h.ctx, rotateInput(h, first.LinkID, "rotate-1", &other))
	requireCode(t, err, cerr.CodeConflict)
}

func TestRotateConcurrentSameKeyIsIdempotent(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	first := h.create("create-1")
	input := rotateInput(h, first.LinkID, "rotate-concurrent", nil)

	const workers = 8

	type rotation struct {
		out RotateOutput
		err error
	}

	start := make(chan struct{})
	results := make(chan rotation, workers)
	for range workers {
		go func() {
			<-start
			out, err := h.uc.Rotate(h.ctx, input)
			results <- rotation{out: out, err: err}
		}()
	}

	close(start)

	issued := 0
	var expected RotateOutput
	for i := range workers {
		result := <-results
		require.NoError(t, result.err)

		out := result.out
		if !out.Replayed {
			issued++
		}

		out.Replayed = false
		if i == 0 {
			expected = out
		}

		require.Equal(t, expected, out)
	}

	require.Equal(t, 1, issued)
	require.Equal(t, first.RootLinkID, expected.RootLinkID)
	require.NotEqual(t, first.LinkID, expected.LinkID)
	require.NotEqual(t, first.PublicToken, expected.PublicToken)
	require.NotEmpty(t, expected.PublicToken)
	require.Equal(t, int64(2), expected.Version)

	require.Len(t, h.links.links, 2)
	require.Equal(t, first.LinkID, h.links.links[0].ID)
	require.Equal(t, model.RetiringMerchantPaymentLinkStatus, h.links.links[0].Status)
	require.Equal(t, expected.LinkID, h.links.links[1].ID)
	require.Equal(t, model.ActiveMerchantPaymentLinkStatus, h.links.links[1].Status)
	require.Len(t, h.links.deliveries, 2)
	require.Equal(t, rotateKeyPrefix+input.IdempotencyKey, h.links.deliveries[1].IdempotencyKey)
	require.Equal(t, expected.LinkID, h.links.deliveries[1].LinkID)
	require.NotNil(t, h.links.deliveries[1].ConsumedAt)
}

func TestCreatePersistsPaymentLinkChannel(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	out := h.create("create-1")

	require.Equal(t, model.PaymentLinkPurchaseChannel, out.PurchaseChannel)

	link, err := h.links.GetByID(h.ctx, out.LinkID)
	require.NoError(t, err)
	require.Equal(t, model.PaymentLinkPurchaseChannel, link.PurchaseChannel)
	require.Equal(t, out.PublicToken, link.PublicToken)
}
