package config

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	merchantext "github.com/parstis/bnpl-backend/pkg/adapter/external/merchant"
	merchantgrpc "github.com/parstis/bnpl-backend/pkg/adapter/external/merchant/grpc"
	merchantnoop "github.com/parstis/bnpl-backend/pkg/adapter/external/merchant/noop"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/grpcclient"
	"github.com/parstis/bnpl-backend/pkg/core/circuitbreaker"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/log"
)

const (
	MerchantParticipationTopic          = "merchant.business.line.participation.requests.v1"
	MerchantLifecycleTopic              = "merchant.lifecycle.events.v1"
	MerchantOutletLifecycleTopic        = "merchant.outlet.lifecycle.events.v1"
	MerchantParticipationLifecycleTopic = "merchant.business.line.participation.events.v1"
)

// ExternalMerchant configures the private Merchant participation and reference integrations.
type ExternalMerchant struct {
	Provider string               `yaml:"provider"`
	Noop     ExternalMerchantNoop `yaml:"noop"`
	GRPC     ExternalMerchantGRPC `yaml:"grpc"`
}

// MerchantClients is the paired participation + reference surface over one dial.
type MerchantClients struct {
	Participation merchant.Client
	Reference     merchant.ReferenceClient
}

type ExternalMerchantNoop struct{}

// ExternalMerchantGRPC holds the transport settings.
type ExternalMerchantGRPC struct {
	Address           string                  `yaml:"address"`
	Timeout           time.Duration           `yaml:"timeout"`
	ConnectionTimeout time.Duration           `yaml:"connection_timeout"`
	TLS               ExternalMerchantGRPCTLS `yaml:"tls"`
}

type ExternalMerchantGRPCTLS struct {
	CAFile     string `yaml:"ca_file"`
	CertFile   string `yaml:"cert_file"`
	KeyFile    string `yaml:"key_file"`
	ServerName string `yaml:"server_name"`
}

// NewExternalMerchantClient uses the same lifecycle and TLS infrastructure as other external services.
// Deprecated path for callers that only need participation; prefer NewExternalMerchantClients.
func (c *Config) NewExternalMerchantClient(breaker circuitbreaker.CircuitBreaker, logger log.Logger) (merchant.Client, io.Closer, error) {
	clients, closer, err := c.NewExternalMerchantClients(breaker, logger)
	if err != nil {
		return nil, nil, err
	}

	return clients.Participation, closer, nil
}

// NewExternalMerchantClients constructs participation and reference clients sharing one dial.
func (c *Config) NewExternalMerchantClients(
	breaker circuitbreaker.CircuitBreaker,
	logger log.Logger,
) (MerchantClients, io.Closer, error) {
	const op = "config.Config.NewExternalMerchantClients"

	e := c.External.Merchant
	switch merchantext.Provider(e.Provider) {
	case "", merchantext.NoopProvider:
		return MerchantClients{
			Participation: merchantnoop.New(),
			Reference:     merchantnoop.NewReferenceClient(),
		}, nil, nil

	case merchantext.GRPCProvider:
		conn, err := merchantgrpc.Dial(e.GRPC.Address, merchantgrpc.TLSConfig{
			CAFile:     e.GRPC.TLS.CAFile,
			CertFile:   e.GRPC.TLS.CertFile,
			KeyFile:    e.GRPC.TLS.KeyFile,
			ServerName: e.GRPC.TLS.ServerName,
		})
		if err != nil {
			return MerchantClients{}, nil, fmt.Errorf("%s: dial merchant service: %w", op, err)
		}

		pingCtx, cancel := context.WithTimeout(context.Background(), e.GRPC.ConnectionTimeout)
		defer cancel()

		if err := grpcclient.Ping(pingCtx, conn); err != nil {
			logger.With("address", e.GRPC.Address).Warn(log.Msg("merchant grpc service not ready at startup; continuing"))
		}

		participation, err := merchantgrpc.New(conn, e.GRPC.Timeout, breaker)
		if err != nil {
			return MerchantClients{}, nil, errors.Join(fmt.Errorf("%s: construct merchant client: %w", op, err), conn.Close())
		}

		reference, err := merchantgrpc.NewReferenceClient(conn, e.GRPC.Timeout, breaker)
		if err != nil {
			return MerchantClients{}, nil, errors.Join(fmt.Errorf("%s: construct merchant reference client: %w", op, err), conn.Close())
		}

		return MerchantClients{
			Participation: participation,
			Reference:     reference,
		}, conn, nil

	default:
		return MerchantClients{}, nil, fmt.Errorf("%s: unsupported external merchant provider %q", op, e.Provider)
	}
}

func (c *Config) validateMerchantParticipation() error {
	const op = "config.Config.validateMerchantParticipation"

	e := c.External.Merchant
	k := c.Infrastructure.Messaging.Kafka
	topic := k.Topics.MerchantParticipationRequests
	task := c.Infrastructure.Task.Scheduled.MerchantProgressDelivery
	subscribed := false
	for _, name := range k.Consumer.SubscriptionTopics() {
		if name != "" && (name == topic || name == MerchantParticipationTopic) {
			subscribed = true
		}
	}

	switch merchantext.Provider(e.Provider) {
	case "", merchantext.NoopProvider:
		if subscribed || task.Enabled {
			return fmt.Errorf("%s: participation subscription and delivery require external.merchant.provider=grpc", op)
		}

	case merchantext.GRPCProvider:
		if strings.TrimSpace(e.GRPC.Address) == "" || e.GRPC.Timeout <= 0 || e.GRPC.ConnectionTimeout <= 0 ||
			strings.TrimSpace(e.GRPC.TLS.CAFile) == "" || strings.TrimSpace(e.GRPC.TLS.CertFile) == "" ||
			strings.TrimSpace(e.GRPC.TLS.KeyFile) == "" || strings.TrimSpace(e.GRPC.TLS.ServerName) == "" {
			return fmt.Errorf("%s: Merchant address, timeouts and all mTLS fields are required", op)
		}

		lifecycleTopics := []string{
			k.Topics.MerchantLifecycle,
			k.Topics.MerchantOutletLifecycle,
			k.Topics.MerchantParticipationLifecycle,
		}
		expectedLifecycle := []string{
			MerchantLifecycleTopic,
			MerchantOutletLifecycleTopic,
			MerchantParticipationLifecycleTopic,
		}
		for i, name := range lifecycleTopics {
			if name != expectedLifecycle[i] {
				return fmt.Errorf("%s: Merchant gRPC requires lifecycle topic %s", op, expectedLifecycle[i])
			}

			found := false
			for _, subscribedName := range k.Consumer.SubscriptionTopics() {
				if subscribedName == name {
					found = true
					break
				}
			}

			if !found {
				return fmt.Errorf("%s: Merchant gRPC requires subscription to %s", op, expectedLifecycle[i])
			}
		}

		if c.Infrastructure.Messaging.Provider != "kafka" || topic != MerchantParticipationTopic || !subscribed || !task.Enabled {
			return fmt.Errorf("%s: Merchant gRPC requires its Kafka subscription and scheduled progress delivery", op)
		}

		if c.Infrastructure.Task.Provider == "noop" || task.Handler != "merchant_progress_delivery" {
			return fmt.Errorf("%s: Merchant gRPC requires an active progress delivery handler", op)
		}

		if c.Infrastructure.CircuitBreaker.Provider != "gobreaker" {
			return fmt.Errorf("%s: Merchant gRPC requires the gobreaker provider", op)
		}

	default:
		return fmt.Errorf("%s: invalid external.merchant.provider %q", op, e.Provider)
	}

	return nil
}
