package merchantpaymentlinkuc

import (
	"crypto/rand"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cache"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	maxIdempotencyKeyLength = 128

	createKeyPrefix = "create:"
	rotateKeyPrefix = "rotate:"
)

// ResolveRateLimitConfig tunes public ResolvePublic abuse controls via
// cache.Cache.Increment (ADR 0010). Noop cache cannot enforce limits.
type ResolveRateLimitConfig struct {
	// Enabled turns on use-case resolve rate limiting.
	Enabled bool

	// RequestsPerWindow is the maximum resolve attempts per usable token
	// fingerprint within Window.
	RequestsPerWindow int

	// Window is the fixed TTL window applied on first Increment for a key.
	Window time.Duration

	// ClientEnabled requires a gateway-proven client IP and caps its requests
	// before any token lookup. Production enables this control.
	ClientEnabled bool

	// ClientRequestsPerWindow caps resolve attempts per trusted client key.
	ClientRequestsPerWindow int

	// ClientWindow is the fixed TTL window for the client secondary bucket.
	ClientWindow time.Duration

	// TrustedProxyProof is the shared secret Envoy injects as
	// x-internal-payment-link-proxy-proof. Empty disables trusting client keys.
	TrustedProxyProof string
}

// Config tunes payment-link rotation and issuance replay.
type Config struct {
	// DefaultGrace is how long a rotated link stays accepted when the caller
	// does not choose a grace period. Suggested default: 3600s.
	DefaultGrace time.Duration

	// MaxGrace is the longest grace period a caller may request.
	MaxGrace time.Duration

	// IssuanceDeliveryTTL is how long an issued public token can be replayed
	// to an idempotent retry of Create or Rotate.
	IssuanceDeliveryTTL time.Duration

	// ExpireBatchSize bounds how many retiring links ExpireDue claims per run.
	ExpireBatchSize int

	// ResolveRateLimit controls public GET resolve rate limiting.
	ResolveRateLimit ResolveRateLimitConfig
}

// Validate checks that cfg describes usable durations.
func (c Config) Validate() error {
	const op = "merchantpaymentlinkuc.Config.Validate"

	if c.DefaultGrace < 0 {
		return fmt.Errorf("%s: default grace must not be negative", op)
	}

	if c.MaxGrace < c.DefaultGrace {
		return fmt.Errorf("%s: max grace must not be less than default grace", op)
	}

	if c.IssuanceDeliveryTTL <= 0 {
		return fmt.Errorf("%s: issuance delivery ttl must be positive", op)
	}

	if c.ExpireBatchSize <= 0 {
		return fmt.Errorf("%s: expire batch size must be positive", op)
	}

	if err := c.ResolveRateLimit.Validate(); err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	return nil
}

// Validate checks resolve rate-limit knobs when enabled.
func (c ResolveRateLimitConfig) Validate() error {
	const op = "merchantpaymentlinkuc.ResolveRateLimitConfig.Validate"

	if !c.Enabled {
		return nil
	}

	if c.RequestsPerWindow <= 0 {
		return fmt.Errorf("%s: requests_per_window must be positive when enabled", op)
	}

	if c.Window <= 0 {
		return fmt.Errorf("%s: window must be positive when enabled", op)
	}

	if !c.ClientEnabled {
		return nil
	}

	if c.ClientRequestsPerWindow <= 0 {
		return fmt.Errorf("%s: client_requests_per_window must be positive when client limiting is enabled", op)
	}

	if c.ClientWindow <= 0 {
		return fmt.Errorf("%s: client_window must be positive when client limiting is enabled", op)
	}

	if strings.TrimSpace(c.TrustedProxyProof) == "" {
		return fmt.Errorf("%s: trusted_proxy_proof is required when client limiting is enabled", op)
	}

	return nil
}

// UseCase manages merchant payment links.
//
// It records no business metrics, so it takes no metrics dependency.
type UseCase struct {
	pool               repo.Pool
	merchantProfile    repo.MerchantProfile
	merchantOutlet     repo.MerchantOutlet
	versions           repo.MerchantReferenceVersions
	paymentLink        repo.MerchantPaymentLink
	reference          merchant.ReferenceClient
	clock              clock.Clock
	cache              cache.Cache
	rateLimitEnforcing bool
	random             io.Reader
	cfg                Config
	pointIssuance      PointLinkIssuanceSources
}

// New constructs a merchant payment-link use case.
//
// cache is required. rateLimitEnforcing must be true only when the cache
// adapter retains Increment state across calls (Redis or in-memory). Noop
// cache cannot enforce limits: when ResolveRateLimit is enabled, ResolvePublic
// fails closed with ServiceUnavailable instead of silently allowing traffic.
func New(
	pool repo.Pool,
	merchantProfile repo.MerchantProfile,
	merchantOutlet repo.MerchantOutlet,
	versions repo.MerchantReferenceVersions,
	paymentLink repo.MerchantPaymentLink,
	reference merchant.ReferenceClient,
	clk clock.Clock,
	cacheStore cache.Cache,
	rateLimitEnforcing bool,
	cfg Config,
) (*UseCase, error) {
	const op = "merchantpaymentlinkuc.New"

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if merchantProfile == nil {
		return nil, fmt.Errorf("%s: merchant profile repository is required", op)
	}

	if merchantOutlet == nil {
		return nil, fmt.Errorf("%s: merchant outlet repository is required", op)
	}

	if versions == nil {
		return nil, fmt.Errorf("%s: merchant reference versions repository is required", op)
	}

	if paymentLink == nil {
		return nil, fmt.Errorf("%s: merchant payment link repository is required", op)
	}

	if reference == nil {
		return nil, fmt.Errorf("%s: merchant reference client is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	if cacheStore == nil {
		return nil, fmt.Errorf("%s: cache is required", op)
	}

	err := cfg.Validate()
	if err != nil {
		return nil, fmt.Errorf("%s: validate config: %w", op, err)
	}

	return &UseCase{
		pool:               pool,
		merchantProfile:    merchantProfile,
		merchantOutlet:     merchantOutlet,
		versions:           versions,
		paymentLink:        paymentLink,
		reference:          reference,
		clock:              clk,
		cache:              cacheStore,
		rateLimitEnforcing: rateLimitEnforcing,
		random:             rand.Reader,
		cfg:                cfg,
	}, nil
}
