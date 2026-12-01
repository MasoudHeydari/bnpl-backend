package config

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"google.golang.org/grpc"

	merchantext "github.com/parstis/bnpl-backend/pkg/adapter/external/merchant"
	merchantgrpc "github.com/parstis/bnpl-backend/pkg/adapter/external/merchant/grpc"
	merchantnoop "github.com/parstis/bnpl-backend/pkg/adapter/external/merchant/noop"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/grpcclient"
	adaptermessaging "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/circuitbreaker"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/log"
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
	options ...grpc.DialOption,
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
		}, options...)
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

// merchantKafkaConsumersEnabled reports whether Merchant Kafka consumer bindings are active.
func (c *Config) merchantKafkaConsumersEnabled() bool {
	return merchantext.Provider(c.External.Merchant.Provider) == merchantext.GRPCProvider
}

// ActiveConsumerSubscriptionTopics returns topics the Kafka consumer should subscribe to.
//
// Merchant participation/lifecycle consumer topics are included only when
// external.merchant.provider=grpc. With noop they are ignored even if set in env,
// so local/shared topic defaults do not require clearing for noop startups.
func (c *Config) ActiveConsumerSubscriptionTopics() []string {
	consumer := c.Infrastructure.Messaging.Kafka.Consumer
	topics := append([]string(nil), consumer.Topics...)
	if !c.merchantKafkaConsumersEnabled() {
		return topics
	}

	for _, topic := range []string{
		consumer.MerchantParticipationTopic,
		consumer.MerchantLifecycleTopic,
		consumer.MerchantOutletLifecycleTopic,
		consumer.MerchantParticipationLifecycleTopic,
	} {
		if trimmed := strings.TrimSpace(topic); trimmed != "" {
			topics = append(topics, trimmed)
		}
	}

	return topics
}

func (c *Config) validateMerchantParticipation() error {
	const op = "config.Config.validateMerchantParticipation"

	e := c.External.Merchant
	k := c.Infrastructure.Messaging.Kafka
	task := c.Infrastructure.Task.Scheduled.MerchantProgressDelivery
	active := c.ActiveConsumerSubscriptionTopics()

	switch merchantext.Provider(e.Provider) {
	case "", merchantext.NoopProvider:
		if task.Enabled {
			return fmt.Errorf("%s: participation delivery requires external.merchant.provider=grpc", op)
		}

		return nil

	case merchantext.GRPCProvider:
		if strings.TrimSpace(e.GRPC.Address) == "" || e.GRPC.Timeout <= 0 || e.GRPC.ConnectionTimeout <= 0 ||
			strings.TrimSpace(e.GRPC.TLS.CAFile) == "" || strings.TrimSpace(e.GRPC.TLS.CertFile) == "" ||
			strings.TrimSpace(e.GRPC.TLS.KeyFile) == "" || strings.TrimSpace(e.GRPC.TLS.ServerName) == "" {
			return fmt.Errorf("%s: Merchant address, timeouts and all mTLS fields are required", op)
		}

		participationTopic := strings.TrimSpace(k.Topics.MerchantParticipationRequests)
		if participationTopic == "" {
			return fmt.Errorf("%s: KAFKA_TOPIC_MERCHANT_PARTICIPATION_REQUESTS must be set", op)
		}

		requiredTopics := []struct {
			env   string
			topic string
		}{
			{"KAFKA_TOPIC_MERCHANT_PARTICIPATION_REQUESTS", participationTopic},
			{"KAFKA_TOPIC_MERCHANT_LIFECYCLE", strings.TrimSpace(k.Topics.MerchantLifecycle)},
			{"KAFKA_TOPIC_MERCHANT_OUTLET_LIFECYCLE", strings.TrimSpace(k.Topics.MerchantOutletLifecycle)},
			{"KAFKA_TOPIC_MERCHANT_PARTICIPATION_LIFECYCLE", strings.TrimSpace(k.Topics.MerchantParticipationLifecycle)},
		}
		for _, item := range requiredTopics {
			if item.topic == "" {
				return fmt.Errorf("%s: %s must be set for Merchant gRPC", op, item.env)
			}

			if !containsSubscriptionTopic(active, item.topic) {
				return fmt.Errorf("%s: Merchant gRPC requires subscription to %q (from %s)", op, item.topic, item.env)
			}
		}

		if c.Infrastructure.Messaging.Provider != adaptermessaging.KafkaProvider || !task.Enabled {
			return fmt.Errorf("%s: Merchant gRPC requires Kafka and scheduled progress delivery", op)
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

func containsSubscriptionTopic(topics []string, want string) bool {
	for _, topic := range topics {
		if topic == want {
			return true
		}
	}

	return false
}
