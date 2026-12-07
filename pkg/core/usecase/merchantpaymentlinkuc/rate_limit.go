package merchantpaymentlinkuc

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
)

const (
	resolveRateLimitTokenKeyPrefix  = "bnpl:payment_link:resolve:token:"
	resolveRateLimitClientKeyPrefix = "bnpl:payment_link:resolve:client:"
)

// TrustedClientKey returns a secondary rate-limit key when the gateway-injected
// client address is accompanied by a matching proxy proof. Empty proof config
// or mismatched proof yields an empty key (secondary bucket skipped). Never use
// forgeable X-Forwarded-For alone.
func (uc *UseCase) TrustedClientKey(clientAddress string, proxyProof string) string {
	expected := strings.TrimSpace(uc.cfg.ResolveRateLimit.TrustedProxyProof)
	if expected == "" {
		return ""
	}

	address := strings.TrimSpace(clientAddress)
	proof := strings.TrimSpace(proxyProof)
	if address == "" || proof == "" {
		return ""
	}

	if subtle.ConstantTimeCompare([]byte(proof), []byte(expected)) != 1 {
		return ""
	}

	return address
}

func (uc *UseCase) enforceResolvePublicRateLimit(
	ctx context.Context,
	publicToken string,
	trustedClientKey string,
) error {
	const op = "merchantpaymentlinkuc.UseCase.enforceResolvePublicRateLimit"

	cfg := uc.cfg.ResolveRateLimit
	if !cfg.Enabled {
		return nil
	}

	if !uc.rateLimitEnforcing {
		return cerr.ServiceUnavailable(fmt.Errorf(
			"%s: resolve rate limiting is enabled but cache cannot enforce limits (noop)",
			op,
		))
	}

	err := uc.consumeResolveRateLimit(
		ctx,
		resolveRateLimitTokenCacheKey(publicToken),
		cfg.RequestsPerWindow,
		cfg.Window,
	)
	if err != nil {
		return err
	}

	if !cfg.ClientEnabled {
		return nil
	}

	clientKey := strings.TrimSpace(trustedClientKey)
	if clientKey == "" {
		return nil
	}

	return uc.consumeResolveRateLimit(
		ctx,
		resolveRateLimitClientCacheKey(clientKey),
		cfg.ClientRequestsPerWindow,
		cfg.ClientWindow,
	)
}

func (uc *UseCase) consumeResolveRateLimit(
	ctx context.Context,
	key string,
	limit int,
	window time.Duration,
) error {
	const op = "merchantpaymentlinkuc.UseCase.consumeResolveRateLimit"

	count, err := uc.cache.Increment(ctx, key, 1, window)
	if err != nil {
		return cerr.ServiceUnavailable(fmt.Errorf("%s: increment rate limit counter: %w", op, err))
	}

	if count <= int64(limit) {
		return nil
	}

	retryAfter := int(math.Ceil(window.Seconds()))
	if retryAfter < 1 {
		retryAfter = 1
	}

	ttl, ttlErr := uc.cache.TTL(ctx, key)
	if ttlErr == nil && ttl > 0 {
		seconds := int(math.Ceil(ttl.Seconds()))
		if seconds > 0 {
			retryAfter = seconds
		}
	}

	return resolveRateLimitedError(
		fmt.Errorf("%s: rate limit exceeded for key fingerprint", op),
		retryAfter,
	)
}

func resolveRateLimitTokenCacheKey(publicToken string) string {
	return resolveRateLimitTokenKeyPrefix + sha256Hex(publicToken)
}

func resolveRateLimitClientCacheKey(clientKey string) string {
	return resolveRateLimitClientKeyPrefix + sha256Hex(clientKey)
}

func sha256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
