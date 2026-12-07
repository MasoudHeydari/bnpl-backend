package merchantpaymentlinkuc

import (
	"errors"
	"testing"
	"time"

	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	cachememory "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/cache/memory"
	cachenoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/cache/noop"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
)

func TestResolvePublic_RateLimitUnderLimitAllowsResolveAttempt(t *testing.T) {
	t.Parallel()

	cacheStore := cachememory.New()
	h := newHarnessWithCache(t, cacheStore, true, ResolveRateLimitConfig{
		Enabled:           true,
		RequestsPerWindow: 3,
		Window:            time.Minute,
	})
	token := mustPublicToken(t)

	for i := 0; i < 3; i++ {
		_, err := h.uc.ResolvePublic(h.ctx, ResolvePublicInput{PublicToken: token})
		require.Error(t, err)
		require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "iteration %d: %v", i, err)
	}
}

func TestResolvePublic_RateLimitOverLimitReturnsTooManyRequests(t *testing.T) {
	t.Parallel()

	cacheStore := cachememory.New()
	h := newHarnessWithCache(t, cacheStore, true, ResolveRateLimitConfig{
		Enabled:           true,
		RequestsPerWindow: 2,
		Window:            time.Minute,
	})
	token := mustPublicToken(t)

	for i := 0; i < 2; i++ {
		_, err := h.uc.ResolvePublic(h.ctx, ResolvePublicInput{PublicToken: token})
		require.Error(t, err)
		require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "iteration %d: %v", i, err)
	}

	_, err := h.uc.ResolvePublic(h.ctx, ResolvePublicInput{PublicToken: token})
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeTooManyRequests), "got %v", err)

	var appErr *cerr.Error
	require.True(t, errors.As(err, &appErr))
	require.NotNil(t, appErr.Details.RetryAfterSeconds)
	require.Greater(t, *appErr.Details.RetryAfterSeconds, 0)
}

func TestResolvePublic_RateLimitCacheErrorReturnsServiceUnavailable(t *testing.T) {
	t.Parallel()

	cacheStore := mock.NewCache(t)
	cacheStore.EXPECT().
		Increment(testifymock.Anything, testifymock.Anything, int64(1), time.Minute).
		Return(int64(0), errors.New("redis unavailable"))

	h := newHarnessWithCache(t, cacheStore, true, ResolveRateLimitConfig{
		Enabled:           true,
		RequestsPerWindow: 5,
		Window:            time.Minute,
	})

	_, err := h.uc.ResolvePublic(h.ctx, ResolvePublicInput{PublicToken: mustPublicToken(t)})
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
		Enabled:           true,
		RequestsPerWindow: 5,
		Window:            time.Minute,
		ClientEnabled:     true,
		ClientRequestsPerWindow: 5,
		ClientWindow:      time.Minute,
		TrustedProxyProof: "gateway-proof",
	})

	require.Equal(t, "203.0.113.10", h.uc.TrustedClientKey("203.0.113.10", "gateway-proof"))
	require.Empty(t, h.uc.TrustedClientKey("203.0.113.10", "forged"))
	require.Empty(t, h.uc.TrustedClientKey("203.0.113.10", ""))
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
