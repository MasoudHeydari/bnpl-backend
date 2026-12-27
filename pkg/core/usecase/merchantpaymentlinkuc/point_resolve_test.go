package merchantpaymentlinkuc

import (
	"context"
	"testing"
	"time"

	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	cachememory "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/cache/memory"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestPointPublicResolveSharesSingleClientCharge(t *testing.T) {
	cfg := clientRateLimitFixture()
	cfg.ClientRequestsPerWindow = 2
	h := newHarnessWithCache(t, cachememory.New(), true, cfg)
	link := sampleLink(mustPublicToken(t))
	points := model.PublishedMerchantPointPaymentLink{
		Scope: model.MerchantPointPaymentLinkScope{
			MerchantProfileID: link.MerchantProfileID, ExternalMerchantID: h.merchantID,
			AcceptancePointID: model.MerchantAcceptancePointID{1},
		},
		Link:               model.MerchantPointPaymentLink{ID: link.ID, Status: model.ActiveMerchantPaymentLinkStatus},
		ActivationRevision: 1,
	}
	profile := mock.NewMerchantProfile(t)
	profileQ := mock.NewMerchantProfileConnQueryer(t)
	profile.EXPECT().Conn(testifymock.Anything).Return(profileQ)
	profileQ.EXPECT().GetByID(testifymock.Anything, link.MerchantProfileID).Return(model.MerchantProfile{
		ID: link.MerchantProfileID, ExternalMerchantID: h.merchantID, Status: model.PendingReviewMerchantStatus,
		DisplayName: "Example Point Merchant",
	}, nil)
	h.uc.merchantProfile = profile

	input := ResolvePublicInput{
		PublicToken:      link.PublicToken,
		TrustedClientKey: h.uc.TrustedClientKey("203.0.113.10", cfg.TrustedProxyProof),
	}
	calls := 0
	read := func(_ context.Context, _ repo.Conn, token string, _ time.Time) (model.PublishedMerchantPointPaymentLink, error) {
		require.Equal(t, link.PublicToken, token)
		calls++

		return points, nil
	}
	for range 2 {
		output, err := h.uc.ResolvePublicIncludingPoint(h.ctx, input, read)
		require.NoError(t, err)
		require.Equal(t, "Example Point Merchant", output.MerchantDisplayName)
		require.True(t, output.ExternalOutletID.IsZero())
		require.False(t, output.PreviewOnly, "publication is not a preview even without checking financial readiness")
	}

	_, err := h.uc.ResolvePublicIncludingPoint(h.ctx, input, read)
	requireCode(t, err, cerr.CodeTooManyRequests)
	require.Equal(t, 2, calls)
}
