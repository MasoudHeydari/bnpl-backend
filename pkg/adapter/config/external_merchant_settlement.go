package config

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"google.golang.org/grpc"

	checkoutpaymentgrpc "github.com/parstis/bnpl-backend/pkg/adapter/external/checkoutpayment/grpc"
	merchantsettlementgrpc "github.com/parstis/bnpl-backend/pkg/adapter/external/merchantsettlement/grpc"
	merchantsettlementnoop "github.com/parstis/bnpl-backend/pkg/adapter/external/merchantsettlement/noop"
	"github.com/parstis/bnpl-backend/pkg/core/circuitbreaker"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
)

// Merchant settlement provider identifiers.
const (
	// MerchantSettlementFakeProvider simulates settlement only in development.
	MerchantSettlementFakeProvider = "fake"

	// MerchantSettlementNoopProvider reports the capability as unsupported so
	// installments are never marked settled locally.
	MerchantSettlementNoopProvider = "noop"

	// MerchantSettlementGRPCProvider calls the proposed Financial Core
	// MerchantSettlementService over the Financial Core gRPC transport.
	MerchantSettlementGRPCProvider = "grpc"
)

// ExternalFinancialCoreMerchantSettlement selects the settlement adapter.
//
// The default (empty) provider is noop: Financial Core has not shipped the
// settlement RPCs, so payouts fail closed with ErrNotSupported until the
// deployment opts into grpc.
type ExternalFinancialCoreMerchantSettlement struct {
	// Provider is noop (default), grpc, or development-only fake.
	Provider string `yaml:"provider"`
	// FakeOutcome controls the development-only settlement result.
	FakeOutcome string `yaml:"fake_outcome"`
}

func (m ExternalFinancialCoreMerchantSettlement) provider() string {
	provider := strings.TrimSpace(m.Provider)
	if provider == "" {
		return MerchantSettlementNoopProvider
	}

	return provider
}

// Validate rejects unknown providers and grpc without the Financial Core
// gRPC provider.
func (m ExternalFinancialCoreMerchantSettlement) Validate(financialCoreProvider string) error {
	const op = "config.ExternalFinancialCoreMerchantSettlement.Validate"

	switch m.provider() {
	case MerchantSettlementNoopProvider:
		return nil

	case MerchantSettlementFakeProvider:
		if strings.TrimSpace(financialCoreProvider) != MerchantSettlementFakeProvider {
			return fmt.Errorf("%s: merchant_settlement.provider=fake requires financial_core.provider=fake", op)
		}

		return nil

	case MerchantSettlementGRPCProvider:
		if strings.TrimSpace(financialCoreProvider) != MerchantSettlementGRPCProvider {
			return fmt.Errorf("%s: merchant_settlement.provider=grpc requires financial_core.provider=grpc", op)
		}

		return nil

	default:
		return fmt.Errorf("%s: unsupported merchant_settlement.provider %q", op, m.Provider)
	}
}

// NewExternalMerchantSettlementClient builds the merchant settlement payout
// client. The returned closer is nil for noop.
func (c *Config) NewExternalMerchantSettlementClient(
	breaker circuitbreaker.CircuitBreaker,
	clk clock.Clock,
	entitlements FakeSettlementEntitlements,
	options ...grpc.DialOption,
) (extmerchantsettlement.Client, io.Closer, error) {
	const op = "config.Config.NewExternalMerchantSettlementClient"

	financialCore := c.External.FinancialCore
	if err := financialCore.MerchantSettlement.Validate(financialCore.Provider); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", op, err)
	}

	if financialCore.MerchantSettlement.provider() == MerchantSettlementNoopProvider {
		return merchantsettlementnoop.New(), nil, nil
	}

	if financialCore.MerchantSettlement.provider() == MerchantSettlementFakeProvider {
		err := c.requireFakeRuntime()
		if err != nil {
			return nil, nil, err
		}

		client, err := newMerchantSettlementFake(clk, financialCore.MerchantSettlement.FakeOutcome, entitlements)

		return client, nil, err
	}

	if strings.TrimSpace(financialCore.GRPC.Address) == "" {
		return nil, nil, fmt.Errorf("%s: invalid external.financial_core.grpc.address: empty", op)
	}

	conn, err := checkoutpaymentgrpc.Dial(
		financialCore.GRPC.Address,
		financialCore.GRPC.Insecure,
		checkoutpaymentgrpc.TLSConfig{
			CAFile:     financialCore.GRPC.TLS.CAFile,
			CertFile:   financialCore.GRPC.TLS.CertFile,
			KeyFile:    financialCore.GRPC.TLS.KeyFile,
			ServerName: financialCore.GRPC.TLS.ServerName,
		},
		options...,
	)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: dial financial core: %w", op, err)
	}

	client, err := merchantsettlementgrpc.New(conn, financialCore.GRPC.Timeout, breaker)
	if err != nil {
		return nil, nil, errors.Join(fmt.Errorf("%s: construct client: %w", op, err), conn.Close())
	}

	return client, conn, nil
}
