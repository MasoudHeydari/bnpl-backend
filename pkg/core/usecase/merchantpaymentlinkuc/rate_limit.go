package merchantpaymentlinkuc

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"math"
	"net/netip"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
)

const (
	resolveRateLimitTokenKeyPrefix  = "bnpl:payment_link:resolve:token:"
	resolveRateLimitClientKeyPrefix = "bnpl:payment_link:resolve:client:"
)

// TrustedClientKey normalizes the address of a client proven by the Gateway.
// Missing proof, invalid proof or a non-IP address never produces a key.
func (uc *UseCase) TrustedClientKey(clientAddress string, proxyProof string) string {
	expected := strings.TrimSpace(uc.cfg.ResolveRateLimit.TrustedProxyProof)
	proof := strings.TrimSpace(proxyProof)
	if expected == "" || subtle.ConstantTimeCompare([]byte(proof), []byte(expected)) != 1 {
		return ""
	}

	address, err := netip.ParseAddr(strings.TrimSpace(clientAddress))
	if err != nil || address.Zone() != "" {
		return ""
	}

	return address.Unmap().String()
}

// enforceResolveClientRateLimit protects the lookup path regardless of token
// format or existence. Production requires this bucket.
func (uc *UseCase) enforceResolveClientRateLimit(ctx context.Context, trustedClientKey string) error {
	const op = "merchantpaymentlinkuc.UseCase.enforceResolveClientRateLimit"

	cfg := uc.cfg.ResolveRateLimit
	if !cfg.Enabled {
		return nil
	}

	if !uc.rateLimitEnforcing {
		return cerr.ServiceUnavailable(fmt.Errorf("%s: resolve rate limiting cache cannot enforce limits", op))
	}

	if !cfg.ClientEnabled {
		return nil
	}

	if trustedClientKey == "" {
		return cerr.ServiceUnavailable(fmt.Errorf("%s: trusted gateway client context is required", op))
	}

	return uc.consumeResolveRateLimit(
		ctx,
		resolveRateLimitClientCacheKey(trustedClientKey),
		cfg.ClientRequestsPerWindow,
		cfg.ClientWindow,
	)
}

// enforceResolveTokenRateLimit caps demand on a known usable link, without
// allocating cache state for arbitrary or nonusable locators.
func (uc *UseCase) enforceResolveTokenRateLimit(ctx context.Context, publicToken string) error {
	cfg := uc.cfg.ResolveRateLimit
	if !cfg.Enabled {
		return nil
	}

	return uc.consumeResolveRateLimit(
		ctx,
		resolveRateLimitTokenCacheKey(publicToken),
		cfg.RequestsPerWindow,
		cfg.Window,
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
