package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	merchantext "github.com/parstis/bnpl-backend/pkg/adapter/external/merchant"
	adaptermessaging "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging"
)

func TestConsumerSubscriptionTopicsDoesNotMutateConfiguration(t *testing.T) {
	consumer := Consumer{
		Topics:                     []string{"payment-results", "reconciliation-results"},
		MerchantParticipationTopic: "merchant.business.line.participation.requests.v1",
	}

	topics := consumer.SubscriptionTopics()
	require.Equal(t, []string{"payment-results", "reconciliation-results", "merchant.business.line.participation.requests.v1"}, topics)
	topics[0] = "changed"
	require.Equal(t, []string{"payment-results", "reconciliation-results"}, consumer.Topics)

	consumer.MerchantParticipationTopic = ""
	require.Equal(t, consumer.Topics, consumer.SubscriptionTopics())
}

func TestActiveConsumerSubscriptionTopics_NoopIgnoresMerchantTopics(t *testing.T) {
	t.Parallel()

	cfg := &Config{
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
						MerchantParticipationTopic:          "merchant.business.line.participation.requests.v1",
					},
				},
			},
		},
	}

	require.Equal(t, []string{"financial.core.payment.results.v1"}, cfg.ActiveConsumerSubscriptionTopics())
	require.NoError(t, cfg.validateMerchantParticipation())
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
						MerchantParticipationRequests:  "merchant.business.line.participation.requests.v1",
						MerchantLifecycle:              "merchant.lifecycle.events.v1",
						MerchantOutletLifecycle:        "merchant.outlet.lifecycle.events.v1",
						MerchantParticipationLifecycle: "merchant.business.line.participation.events.v1",
					},
					Consumer: Consumer{
						Topics:                              []string{"financial.core.payment.results.v1"},
						MerchantParticipationTopic:          "merchant.business.line.participation.requests.v1",
						MerchantLifecycleTopic:              "merchant.lifecycle.events.v1",
						MerchantOutletLifecycleTopic:        "merchant.outlet.lifecycle.events.v1",
						MerchantParticipationLifecycleTopic: "merchant.business.line.participation.events.v1",
					},
				},
			},
			Task: Task{
				Provider: "inprocess",
				Scheduled: ScheduledTasks{
					MerchantProgressDelivery: TaskDefinition{
						Enabled: true,
						Handler: "merchant_progress_delivery",
					},
				},
			},
			CircuitBreaker: CircuitBreaker{Provider: "gobreaker"},
		},
	}

	require.Equal(t, []string{
		"financial.core.payment.results.v1",
		"merchant.business.line.participation.requests.v1",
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
						MerchantParticipationRequests:  "custom.participation.requests",
						MerchantLifecycle:              "custom.merchant.lifecycle",
						MerchantOutletLifecycle:        "custom.outlet.lifecycle",
						MerchantParticipationLifecycle: "custom.participation.lifecycle",
					},
					Consumer: Consumer{
						Topics:                              []string{"financial.core.payment.results.v1"},
						MerchantParticipationTopic:          "custom.participation.requests",
						MerchantLifecycleTopic:              "custom.merchant.lifecycle",
						MerchantOutletLifecycleTopic:        "custom.outlet.lifecycle",
						MerchantParticipationLifecycleTopic: "custom.participation.lifecycle",
					},
				},
			},
			Task: Task{
				Provider: "inprocess",
				Scheduled: ScheduledTasks{
					MerchantProgressDelivery: TaskDefinition{
						Enabled: true,
						Handler: "merchant_progress_delivery",
					},
				},
			},
			CircuitBreaker: CircuitBreaker{Provider: "gobreaker"},
		},
	}

	require.NoError(t, cfg.validateMerchantParticipation())
}
