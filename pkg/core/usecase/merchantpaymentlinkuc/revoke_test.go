package merchantpaymentlinkuc

import (
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestRevokeInvalidatesActiveAndRetiringVersions(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	first := h.create("create-1")

	rotated, err := h.uc.Rotate(h.ctx, rotateInput(h, first.LinkID, "rotate-1", nil))
	require.NoError(t, err)
	require.NotNil(t, rotated.Retiring)

	out, err := h.uc.Revoke(h.ctx, RevokeInput{
		ExternalMerchantID: h.merchantID,
		OutletScope:        model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
		LinkID:             rotated.LinkID,
	})
	require.NoError(t, err)
	require.Equal(t, first.RootLinkID, out.RootLinkID)
	require.Len(t, out.RevokedIDs, 2)

	for _, link := range h.links.links {
		if link.RootLinkID != first.RootLinkID {
			continue
		}

		if link.Version == 1 || link.Version == 2 {
			require.Equal(t, model.RevokedMerchantPaymentLinkStatus, link.Status)
			require.False(t, link.IsAcceptableAt(h.now))
		}
	}

	_, err = h.uc.LoadUsableByPublicToken(h.ctx, first.PublicToken)
	requireCode(t, err, cerr.CodeResourceNotFound)

	_, err = h.uc.LoadUsableByPublicToken(h.ctx, rotated.PublicToken)
	requireCode(t, err, cerr.CodeResourceNotFound)
}

func TestRevokeWrongMerchantIsForbidden(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	first := h.create("create-1")

	_, err := h.uc.Revoke(h.ctx, RevokeInput{
		ExternalMerchantID: model.ExternalMerchantID(uuid.New()),
		OutletScope:        model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
		LinkID:             first.LinkID,
	})
	requireCode(t, err, cerr.CodeForbidden)

	link, err := h.links.GetByID(h.ctx, first.LinkID)
	require.NoError(t, err)
	require.Equal(t, model.ActiveMerchantPaymentLinkStatus, link.Status)
}

func TestRevokeConcurrentIsIdempotentOnChain(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	first := h.create("create-1")

	const workers = 8

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		success int
	)

	wg.Add(workers)

	for range workers {
		go func() {
			defer wg.Done()

			_, err := h.uc.Revoke(h.ctx, RevokeInput{
				ExternalMerchantID: h.merchantID,
				OutletScope:        model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
				LinkID:             first.LinkID,
			})
			if err != nil {
				return
			}

			mu.Lock()
			success++
			mu.Unlock()
		}()
	}

	wg.Wait()

	require.GreaterOrEqual(t, success, 1)

	actives := 0
	retirings := 0

	for _, link := range h.links.links {
		switch link.Status {
		case model.ActiveMerchantPaymentLinkStatus:
			actives++

		case model.RetiringMerchantPaymentLinkStatus:
			retirings++

		case model.RevokedMerchantPaymentLinkStatus:
			require.Equal(t, first.RootLinkID, link.RootLinkID)

		default:
		}
	}

	require.Equal(t, 0, actives)
	require.Equal(t, 0, retirings)
}
