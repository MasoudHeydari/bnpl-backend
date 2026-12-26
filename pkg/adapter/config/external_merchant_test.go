package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/internal/buildprofile"
	merchantext "github.com/parstis/bnpl-backend/pkg/adapter/external/services/merchant"
	adaptermessaging "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestConsumerSubscriptionTopicsDoesNotMutateConfiguration(t *testing.T) {
	consumer := Consumer{
		Topics:                              []string{"payment-results", "reconciliation-results"},
		MerchantLifecycleTopic:              "merchant.lifecycle.events.v1",
		MerchantParticipationLifecycleTopic: "merchant.business.line.participation.events.v1",
	}

	topics := consumer.SubscriptionTopics()
	require.Equal(t, []string{
		"payment-results",
		"reconciliation-results",
		"merchant.lifecycle.events.v1",
		"merchant.business.line.participation.events.v1",
	}, topics)
	topics[0] = "changed"
	require.Equal(t, []string{"payment-results", "reconciliation-results"}, consumer.Topics)

	consumer.MerchantLifecycleTopic = ""
	consumer.MerchantParticipationLifecycleTopic = ""
	require.Equal(t, consumer.Topics, consumer.SubscriptionTopics())
}

func TestActiveConsumerSubscriptionTopics_NoopIgnoresMerchantTopics(t *testing.T) {
	t.Parallel()

	cfg := &Config{
		Runtime: Runtime{Environment: string(model.DevelopmentRuntimeEnvironment)},
		External: External{
			Merchant: ExternalMerchant{Provider: string(merchantext.NoopProvider)},
		},
		Infrastructure: Infrastructure{
			Messaging: Messaging{
				Kafka: Kafka{
					Consumer: Consumer{
						Topics:                              []string{"financial.core.payment.results.v1"},
						MerchantLifecycleTopic:              "merchant.lifecycle.events.v1",
						MerchantOutletLifecycleTopic:        "merchant.outlet.lifecycle.events.v1",
						MerchantParticipationLifecycleTopic: "merchant.business.line.participation.events.v1",
					},
				},
			},
		},
	}

	require.Equal(t, []string{"financial.core.payment.results.v1"}, cfg.ActiveConsumerSubscriptionTopics())
	err := cfg.validateMerchantParticipation()
	if buildprofile.IsProduction() {
		require.ErrorContains(t, err, `external merchant provider "noop" is not allowed in production`)
	} else {
		require.NoError(t, err)
	}
}

func TestValidateMerchantParticipation_RejectsNoopInProduction(t *testing.T) {
	t.Parallel()

	cfg := &Config{
		Runtime: Runtime{Environment: string(model.ProductionRuntimeEnvironment)},
		External: External{
			Merchant: ExternalMerchant{Provider: string(merchantext.NoopProvider)},
		},
	}

	err := cfg.validateMerchantParticipation()
	require.Error(t, err)
	require.Contains(t, err.Error(), `external merchant provider "noop" is not allowed in production`)
}

func TestActiveConsumerSubscriptionTopics_GRPCIncludesMerchantTopics(t *testing.T) {
	t.Parallel()

	cfg := &Config{
		External: External{
			Merchant: ExternalMerchant{
				Provider: string(merchantext.GRPCProvider),
				GRPC: ExternalMerchantGRPC{
					Address:           "merchant:9090",
					Timeout:           5 * time.Second,
					ConnectionTimeout: 5 * time.Second,
					TLS: ExternalMerchantGRPCTLS{
						CAFile:     "ca.crt",
						CertFile:   "cert.crt",
						KeyFile:    "key.pem",
						ServerName: "merchant",
					},
				},
			},
		},
		Infrastructure: Infrastructure{
			Messaging: Messaging{
				Provider: adaptermessaging.KafkaProvider,
				Kafka: Kafka{
					Topics: Topics{
						MerchantLifecycle:              "merchant.lifecycle.events.v1",
						MerchantOutletLifecycle:        "merchant.outlet.lifecycle.events.v1",
						MerchantParticipationLifecycle: "merchant.business.line.participation.events.v1",
					},
					Consumer: Consumer{
						Topics:                              []string{"financial.core.payment.results.v1"},
						MerchantLifecycleTopic:              "merchant.lifecycle.events.v1",
						MerchantOutletLifecycleTopic:        "merchant.outlet.lifecycle.events.v1",
						MerchantParticipationLifecycleTopic: "merchant.business.line.participation.events.v1",
					},
				},
			},
			CircuitBreaker: CircuitBreaker{Provider: "gobreaker"},
		},
	}

	require.Equal(t, []string{
		"financial.core.payment.results.v1",
		"merchant.lifecycle.events.v1",
		"merchant.outlet.lifecycle.events.v1",
		"merchant.business.line.participation.events.v1",
	}, cfg.ActiveConsumerSubscriptionTopics())
	require.NoError(t, cfg.validateMerchantParticipation())
}

func TestValidateMerchantParticipation_GRPCUsesConfiguredTopicNames(t *testing.T) {
	t.Parallel()

	cfg := &Config{
		External: External{
			Merchant: ExternalMerchant{
				Provider: string(merchantext.GRPCProvider),
				GRPC: ExternalMerchantGRPC{
					Address:           "merchant:9090",
					Timeout:           5 * time.Second,
					ConnectionTimeout: 5 * time.Second,
					TLS: ExternalMerchantGRPCTLS{
						CAFile:     "ca.crt",
						CertFile:   "cert.crt",
						KeyFile:    "key.pem",
						ServerName: "merchant",
					},
				},
			},
		},
		Infrastructure: Infrastructure{
			Messaging: Messaging{
				Provider: adaptermessaging.KafkaProvider,
				Kafka: Kafka{
					Topics: Topics{
						MerchantLifecycle:              "custom.merchant.lifecycle",
						MerchantOutletLifecycle:        "custom.outlet.lifecycle",
						MerchantParticipationLifecycle: "custom.participation.lifecycle",
					},
					Consumer: Consumer{
						Topics:                              []string{"financial.core.payment.results.v1"},
						MerchantLifecycleTopic:              "custom.merchant.lifecycle",
						MerchantOutletLifecycleTopic:        "custom.outlet.lifecycle",
						MerchantParticipationLifecycleTopic: "custom.participation.lifecycle",
					},
				},
			},
			CircuitBreaker: CircuitBreaker{Provider: "gobreaker"},
		},
	}

	require.NoError(t, cfg.validateMerchantParticipation())
}
