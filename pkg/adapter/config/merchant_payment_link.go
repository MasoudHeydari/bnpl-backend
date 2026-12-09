package config

import (
	"fmt"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cache"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantpaymentlinkuc"
)

// MerchantPaymentLink configures merchant payment-link issuance and rotation.
type MerchantPaymentLink struct {
	// Rotation tunes payment-link token rotation grace periods.
	Rotation MerchantPaymentLinkRotation `yaml:"rotation"`

	// IssuanceDeliveryTTL is how long an issued public token can be replayed to
	// an idempotent retry of Create or Rotate.
	IssuanceDeliveryTTL time.Duration `yaml:"issuance_delivery_ttl"`

	// ExpireBatchSize bounds how many retiring links ExpireDue claims per run.
	ExpireBatchSize int `yaml:"expire_batch_size"`

	// ResolveRateLimit configures public GET resolve abuse controls via Redis
	// cache.Increment (ADR 0010). Noop cache cannot enforce limits.
	ResolveRateLimit MerchantPaymentLinkResolveRateLimit `yaml:"resolve_rate_limit"`
}

// MerchantPaymentLinkRotation tunes payment-link token rotation.
type MerchantPaymentLinkRotation struct {
	// DefaultGracePeriod is how long a rotated link stays accepted when the
	// caller does not choose a grace period. Suggested default: 3600s.
	DefaultGracePeriod time.Duration `yaml:"default_grace_period"`

	// MaxGracePeriod is the longest grace period a caller may request.
	MaxGracePeriod time.Duration `yaml:"max_grace_period"`
}

// MerchantPaymentLinkResolveRateLimit configures public resolve rate limits.
type MerchantPaymentLinkResolveRateLimit struct {
	// Enabled turns on use-case resolve rate limiting.
	Enabled bool `yaml:"enabled"`

	// RequestsPerWindow is the maximum resolve attempts per public-token
	// fingerprint within Window.
	RequestsPerWindow int `yaml:"requests_per_window"`

	// Window is the fixed Increment TTL window for the token bucket.
	Window time.Duration `yaml:"window"`

	// ClientEnabled requires the gateway-proven client counter before token lookup.
	ClientEnabled bool `yaml:"client_enabled"`

	// ClientRequestsPerWindow caps resolve attempts per trusted client key.
	ClientRequestsPerWindow int `yaml:"client_requests_per_window"`

	// ClientWindow is the fixed Increment TTL window for the client bucket.
	ClientWindow time.Duration `yaml:"client_window"`

	// TrustedProxyProof is the shared secret Envoy injects. Required when
	// ClientEnabled is true.
	TrustedProxyProof model.Secret `yaml:"trusted_proxy_proof"`
}

// UseCaseConfig returns the payment-link use-case settings.
func (m MerchantPaymentLink) UseCaseConfig() merchantpaymentlinkuc.Config {
	batch := m.ExpireBatchSize
	if batch <= 0 {
		batch = 100
	}

	return merchantpaymentlinkuc.Config{
		DefaultGrace:        m.Rotation.DefaultGracePeriod,
		MaxGrace:            m.Rotation.MaxGracePeriod,
		IssuanceDeliveryTTL: m.IssuanceDeliveryTTL,
		ExpireBatchSize:     batch,
		ResolveRateLimit: merchantpaymentlinkuc.ResolveRateLimitConfig{
			Enabled:                 m.ResolveRateLimit.Enabled,
			RequestsPerWindow:       m.ResolveRateLimit.RequestsPerWindow,
			Window:                  m.ResolveRateLimit.Window,
			ClientEnabled:           m.ResolveRateLimit.ClientEnabled,
			ClientRequestsPerWindow: m.ResolveRateLimit.ClientRequestsPerWindow,
			ClientWindow:            m.ResolveRateLimit.ClientWindow,
			TrustedProxyProof:       m.ResolveRateLimit.TrustedProxyProof.Reveal(),
		},
	}
}

func (m MerchantPaymentLink) newPaymentLinkUseCase(
	pool repo.Pool,
	merchantProfile repo.MerchantProfile,
	merchantOutlet repo.MerchantOutlet,
	merchantPresence repo.MerchantPresence,
	paymentLink repo.MerchantPaymentLink,
	presence merchant.PresenceClient,
	clk clock.Clock,
	cacheStore cache.Cache,
	rateLimitEnforcing bool,
) (*merchantpaymentlinkuc.UseCase, error) {
	return merchantpaymentlinkuc.New(
		pool,
		merchantProfile,
		merchantOutlet,
		merchantPresence,
		paymentLink,
		presence,
		clk,
		cacheStore,
		rateLimitEnforcing,
		m.UseCaseConfig(),
	)
}

func (m MerchantPaymentLink) validate() error {
	const op = "config.MerchantPaymentLink.validate"

	if m.Rotation.DefaultGracePeriod < 0 {
		return fmt.Errorf("%s: invalid usecases.merchant_payment_link.rotation.default_grace_period: must not be negative", op)
	}

	if m.Rotation.MaxGracePeriod < 0 {
		return fmt.Errorf("%s: invalid usecases.merchant_payment_link.rotation.max_grace_period: must not be negative", op)
	}

	if m.Rotation.DefaultGracePeriod > m.Rotation.MaxGracePeriod {
		return fmt.Errorf(
			"%s: invalid usecases.merchant_payment_link.rotation.default_grace_period: must not exceed max_grace_period",
			op,
		)
	}

	if m.IssuanceDeliveryTTL <= 0 {
		return fmt.Errorf("%s: invalid usecases.merchant_payment_link.issuance_delivery_ttl: must be positive", op)
	}

	if m.ExpireBatchSize < 0 {
		return fmt.Errorf("%s: invalid usecases.merchant_payment_link.expire_batch_size: must not be negative", op)
	}

	if err := m.ResolveRateLimit.validate(); err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	return nil
}

func (r MerchantPaymentLinkResolveRateLimit) validate() error {
	const op = "config.MerchantPaymentLinkResolveRateLimit.validate"

	if !r.Enabled {
		return nil
	}

	if r.RequestsPerWindow <= 0 {
		return fmt.Errorf(
			"%s: invalid usecases.merchant_payment_link.resolve_rate_limit.requests_per_window: must be positive when enabled",
			op,
		)
	}

	if r.Window <= 0 {
		return fmt.Errorf(
			"%s: invalid usecases.merchant_payment_link.resolve_rate_limit.window: must be positive when enabled",
			op,
		)
	}

	if !r.ClientEnabled {
		return nil
	}

	if r.ClientRequestsPerWindow <= 0 {
		return fmt.Errorf(
			"%s: invalid usecases.merchant_payment_link.resolve_rate_limit.client_requests_per_window: must be positive when client limiting is enabled",
			op,
		)
	}

	if r.ClientWindow <= 0 {
		return fmt.Errorf(
			"%s: invalid usecases.merchant_payment_link.resolve_rate_limit.client_window: must be positive when client limiting is enabled",
			op,
		)
	}

	proof := strings.TrimSpace(r.TrustedProxyProof.Reveal())
	if proof == "" || proof == "__REQUIRED_PAYMENT_LINK_RESOLVE_PROXY_PROOF__" {
		return fmt.Errorf(
			"%s: invalid usecases.merchant_payment_link.resolve_rate_limit.trusted_proxy_proof: a rendered secret is required when client limiting is enabled",
			op,
		)
	}

	return nil
}
