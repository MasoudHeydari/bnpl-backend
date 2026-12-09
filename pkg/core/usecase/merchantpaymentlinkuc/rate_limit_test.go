package merchantpaymentlinkuc

import (
	"errors"
	"strings"
	"testing"
	"time"

	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	cachememory "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/cache/memory"
	cachenoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/cache/noop"
	"github.com/parstis/bnpl-backend/pkg/core/cache"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/merchantpaymentlink"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestResolvePublic_UnusableTokensKeepOnlyClientCounter(t *testing.T) {
	t.Parallel()

	cacheStore := cachememory.New()
	cfg := clientRateLimitFixture()
	h := newHarnessWithCache(t, cacheStore, true, cfg)
	unknownToken := mustPublicToken(t)
	inactiveToken := merchantLinkFixtureToken(t)
	link := sampleLink(inactiveToken)
	link.Status = model.RevokedMerchantPaymentLinkStatus
	h.links.links = []model.MerchantPaymentLink{link}
	clientKey := h.uc.TrustedClientKey("203.0.113.10", cfg.TrustedProxyProof)

	for _, token := range []string{"malformed token", unknownToken, inactiveToken} {
		_, err := h.uc.ResolvePublic(h.ctx, ResolvePublicInput{
			PublicToken:      token,
			TrustedClientKey: clientKey,
		})
		requireCode(t, err, cerr.CodeResourceNotFound)

		_, err = cacheStore.Get(h.ctx, resolveRateLimitTokenCacheKey(token))
		require.ErrorIs(t, err, cache.ErrMiss)
	}

	ttl, err := cacheStore.TTL(h.ctx, resolveRateLimitClientCacheKey(clientKey))
	require.NoError(t, err)
	require.Positive(t, ttl)
}

func TestResolvePublic_TokenCounterSharedAcrossClients(t *testing.T) {
	t.Parallel()

	cacheStore := cachememory.New()
	cfg := clientRateLimitFixture()
	cfg.RequestsPerWindow = 2
	h := newHarnessWithCache(t, cacheStore, true, cfg)
	link := configureRateLimitDisplay(t, h)

	for _, address := range []string{"203.0.113.10", "203.0.113.11"} {
		output, err := h.uc.ResolvePublic(h.ctx, ResolvePublicInput{
			PublicToken:      link.PublicToken,
			TrustedClientKey: h.uc.TrustedClientKey(address, cfg.TrustedProxyProof),
		})
		require.NoError(t, err)
		require.Equal(t, "Example Merchant", output.MerchantDisplayName)
		require.Equal(t, "Example Storefront", output.PresenceDisplayName)
	}

	_, err := h.uc.ResolvePublic(h.ctx, ResolvePublicInput{
		PublicToken:      link.PublicToken,
		TrustedClientKey: h.uc.TrustedClientKey("203.0.113.12", cfg.TrustedProxyProof),
	})
	requireCode(t, err, cerr.CodeTooManyRequests)

	var appErr *cerr.Error
	require.ErrorAs(t, err, &appErr)
	require.NotNil(t, appErr.Details.RetryAfterSeconds)
	require.Positive(t, *appErr.Details.RetryAfterSeconds)
}

func configureRateLimitDisplay(t *testing.T, h *harness) model.MerchantPaymentLink {
	t.Helper()

	link := sampleLink(mustPublicToken(t))
	link.ValidFrom = h.now.Add(-time.Minute)
	link.ExternalMerchantID = h.merchantID
	link.ExternalOutletID = h.outletID
	link.ExternalPresenceID = h.presenceID
	h.links.links = []model.MerchantPaymentLink{link}

	profiles := mock.NewMerchantProfile(t)
	profilesQ := mock.NewMerchantProfileConnQueryer(t)
	profiles.EXPECT().Conn(testifymock.Anything).Return(profilesQ)
	profilesQ.EXPECT().GetByID(testifymock.Anything, link.MerchantProfileID).Return(model.MerchantProfile{
		ID:                 link.MerchantProfileID,
		ExternalMerchantID: link.ExternalMerchantID,
		DisplayName:        "Example Merchant",
		Status:             model.ActiveMerchantStatus,
	}, nil)
	h.uc.merchantProfile = profiles

	outlets := mock.NewMerchantOutlet(t)
	outletsQ := mock.NewMerchantOutletConnQueryer(t)
	outlets.EXPECT().Conn(testifymock.Anything).Return(outletsQ)
	outletsQ.EXPECT().GetByID(testifymock.Anything, link.MerchantOutletID).Return(model.MerchantOutlet{
		ID:                 link.MerchantOutletID,
		MerchantProfileID:  link.MerchantProfileID,
		ExternalMerchantID: link.ExternalMerchantID,
		ExternalOutletID:   link.ExternalOutletID,
		Status:             model.ActiveOutletStatus,
		Presences:          []model.OutletPresence{model.OutletPresenceVirtual},
	}, nil)
	h.uc.merchantOutlet = outlets

	presences := mock.NewMerchantPresence(t)
	presencesQ := mock.NewMerchantPresenceConnQueryer(t)
	presences.EXPECT().Conn(testifymock.Anything).Return(presencesQ)
	presencesQ.EXPECT().GetByID(testifymock.Anything, link.MerchantPresenceID).Return(model.MerchantPresence{
		ID:                 link.MerchantPresenceID,
		MerchantProfileID:  link.MerchantProfileID,
		MerchantOutletID:   link.MerchantOutletID,
		ExternalMerchantID: link.ExternalMerchantID,
		ExternalOutletID:   link.ExternalOutletID,
		ExternalPresenceID: link.ExternalPresenceID,
		Status:             model.ActiveMerchantPresenceStatus,
		AggregateVersion:   1,
		DisplayName:        "Example Storefront",
		Kind:               model.OutletPresenceVirtual,
	}, nil)
	h.uc.merchantPresence = presences

	return link
}

func clientRateLimitFixture() ResolveRateLimitConfig {
	return ResolveRateLimitConfig{
		Enabled:                 true,
		RequestsPerWindow:       5,
		Window:                  time.Minute,
		ClientEnabled:           true,
		ClientRequestsPerWindow: 5,
		ClientWindow:            time.Minute,
		TrustedProxyProof:       "test-gateway-proof",
	}
}

func TestResolvePublic_RateLimitCacheErrorReturnsServiceUnavailable(t *testing.T) {
	t.Parallel()

	cacheStore := mock.NewCache(t)
	cacheStore.EXPECT().
		Increment(testifymock.Anything, testifymock.Anything, int64(1), time.Minute).
		Return(int64(0), errors.New("redis unavailable"))

	cfg := clientRateLimitFixture()
	h := newHarnessWithCache(t, cacheStore, true, cfg)

	_, err := h.uc.ResolvePublic(h.ctx, ResolvePublicInput{
		PublicToken:      mustPublicToken(t),
		TrustedClientKey: h.uc.TrustedClientKey("203.0.113.10", cfg.TrustedProxyProof),
	})
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "got %v", err)
}

func TestResolvePublic_RateLimitEnabledWithNoopCacheFailsClosed(t *testing.T) {
	t.Parallel()

	h := newHarnessWithCache(t, cachenoop.New(), false, ResolveRateLimitConfig{
		Enabled:           true,
		RequestsPerWindow: 5,
		Window:            time.Minute,
	})

	_, err := h.uc.ResolvePublic(h.ctx, ResolvePublicInput{PublicToken: mustPublicToken(t)})
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "got %v", err)
}

func TestTrustedClientKey_RequiresMatchingProof(t *testing.T) {
	t.Parallel()

	h := newHarnessWithCache(t, cachememory.New(), true, ResolveRateLimitConfig{
		Enabled:                 true,
		RequestsPerWindow:       5,
		Window:                  time.Minute,
		ClientEnabled:           true,
		ClientRequestsPerWindow: 5,
		ClientWindow:            time.Minute,
		TrustedProxyProof:       "gateway-proof",
	})

	require.Equal(t, "203.0.113.10", h.uc.TrustedClientKey("203.0.113.10", "gateway-proof"))
	require.Empty(t, h.uc.TrustedClientKey("203.0.113.10", "forged"))
	require.Empty(t, h.uc.TrustedClientKey("203.0.113.10", ""))
	require.Empty(t, h.uc.TrustedClientKey("203.0.113.10, 198.51.100.3", "gateway-proof"))
	require.Empty(t, h.uc.TrustedClientKey("203.0.113.10:12345", "gateway-proof"))
	require.Empty(t, h.uc.TrustedClientKey("fe80::1%zone", "gateway-proof"))
	require.Equal(t, "203.0.113.10", h.uc.TrustedClientKey("::ffff:203.0.113.10", "gateway-proof"))
	require.Equal(t, "2001:db8::5", h.uc.TrustedClientKey("2001:0DB8:0:0:0:0:0:5", "gateway-proof"))
}

func TestResolvePublic_SecondaryClientRateLimit(t *testing.T) {
	t.Parallel()

	cacheStore := cachememory.New()
	h := newHarnessWithCache(t, cacheStore, true, ResolveRateLimitConfig{
		Enabled:                 true,
		RequestsPerWindow:       100,
		Window:                  time.Minute,
		ClientEnabled:           true,
		ClientRequestsPerWindow: 2,
		ClientWindow:            time.Minute,
		TrustedProxyProof:       "gateway-proof",
	})

	clientKey := h.uc.TrustedClientKey("198.51.100.20", "gateway-proof")
	require.NotEmpty(t, clientKey)

	for i := 0; i < 2; i++ {
		_, err := h.uc.ResolvePublic(h.ctx, ResolvePublicInput{
			PublicToken:      mustPublicToken(t),
			TrustedClientKey: clientKey,
		})
		require.Error(t, err)
		require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "iteration %d: %v", i, err)
	}

	_, err := h.uc.ResolvePublic(h.ctx, ResolvePublicInput{
		PublicToken:      mustPublicToken(t),
		TrustedClientKey: clientKey,
	})
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeTooManyRequests), "got %v", err)
}

func TestResolveRateLimitTokenCacheKey_DoesNotEmbedRawToken(t *testing.T) {
	t.Parallel()

	token := "pl_raw_secret_token_value"
	key := resolveRateLimitTokenCacheKey(token)
	require.Contains(t, key, resolveRateLimitTokenKeyPrefix)
	require.NotContains(t, key, token)
}

func TestResolvePublic_RequiresTrustedClientBeforeLookupWhenEnabled(t *testing.T) {
	t.Parallel()

	cfg := clientRateLimitFixture()
	h := newHarnessWithCache(t, mock.NewCache(t), true, cfg)

	_, err := h.uc.ResolvePublic(h.ctx, ResolvePublicInput{
		PublicToken: mustPublicToken(t),
	})
	requireCode(t, err, cerr.CodeServiceUnavailable)
}

func merchantLinkFixtureToken(t *testing.T) string {
	t.Helper()

	token, err := merchantpaymentlink.GeneratePublicToken(strings.NewReader(strings.Repeat("a", 32)))
	require.NoError(t, err)

	return token
}
