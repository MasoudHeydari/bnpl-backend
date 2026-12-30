package bootstrap

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	adaptermessaging "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging/consumers"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging/consumers/collectionaccounted"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging/consumers/merchantlifecycle"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging/consumers/merchantoutletlifecycle"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging/consumers/merchantparticipationlifecycle"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging/consumers/merchantrefund"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging/consumers/paymentreconciliation"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging/consumers/paymentresult"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentbatchuc"
)

// RegisterConsumers registers startup-known Kafka message handlers.
//
// Topic → handler bindings are fixed at bootstrap from configuration. Dynamic
// or per-request consumer registration does not belong here.
//
// Financial Core confirmed there is no installment payment-session-created
// Kafka topic; session recovery is sync CreateCheckoutPayment with the original
// idempotency key (plus abandoned-created job failure). Only payment-result and
// reconciliation-result consumers and the Collection accounting wake-up are registered for payment flows.
func (a *App) RegisterConsumers() (*consumers.Registry, error) {
	const op = "bootstrap.App.RegisterConsumers"

	if err := validateConsumerSubscriptions(a.Config); err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	registry, err := consumers.NewRegistry(a.Infrastructure.Logger, a.Infrastructure.ErrorReporter)
	if err != nil {
		return nil, fmt.Errorf("%s: create consumer registry: %w", op, err)
	}

	if a.Config.External.Merchant.Provider == "grpc" {
		topics := a.Config.Infrastructure.Messaging.Kafka.Topics

		merchantLifecycleHandler, err := merchantlifecycle.New(
			a.UseCases.MerchantReference,
			a.Infrastructure.FingerprintHasher,
		)
		if err != nil {
			return nil, fmt.Errorf("%s: create merchant lifecycle handler: %w", op, err)
		}

		if err := registry.Register(topics.MerchantLifecycle, merchantLifecycleHandler.Handle); err != nil {
			return nil, fmt.Errorf("%s: register merchant lifecycle handler: %w", op, err)
		}

		outletLifecycleHandler, err := merchantoutletlifecycle.New(
			a.UseCases.MerchantReference,
			a.Infrastructure.FingerprintHasher,
		)
		if err != nil {
			return nil, fmt.Errorf("%s: create merchant outlet lifecycle handler: %w", op, err)
		}

		if err := registry.Register(topics.MerchantOutletLifecycle, outletLifecycleHandler.Handle); err != nil {
			return nil, fmt.Errorf("%s: register merchant outlet lifecycle handler: %w", op, err)
		}

		participationLifecycleHandler, err := merchantparticipationlifecycle.New(
			a.UseCases.MerchantReference,
			a.Infrastructure.FingerprintHasher,
		)
		if err != nil {
			return nil, fmt.Errorf("%s: create merchant participation lifecycle handler: %w", op, err)
		}

		if err := registry.Register(topics.MerchantParticipationLifecycle, participationLifecycleHandler.Handle); err != nil {
			return nil, fmt.Errorf("%s: register merchant participation lifecycle handler: %w", op, err)
		}
	}

	paymentResultHandler := paymentresult.New(
		a.UseCases.FinancialCorePaymentResult,
		a.Infrastructure.Logger,
	)

	if err := registry.Register(
		a.Config.PaymentResultsTopic(),
		paymentResultHandler.Handle,
	); err != nil {
		return nil, fmt.Errorf("%s: register payment result consumer: %w", op, err)
	}

	paymentReconciliationHandler := paymentreconciliation.New(
		a.UseCases.FinancialCorePaymentReconciliation,
		a.Infrastructure.Logger,
	)

	if err := registry.Register(
		a.Config.InstallmentPaymentReconciliationResultsTopic(),
		paymentReconciliationHandler.Handle,
	); err != nil {
		return nil, fmt.Errorf("%s: register payment reconciliation consumer: %w", op, err)
	}

	if topic := strings.TrimSpace(a.Config.Infrastructure.Messaging.Kafka.Topics.FinancialEvents); topic != "" {
		processor, err := repaymentbatchuc.NewAccountedNotificationProcessor(a.UseCases.RepaymentBatch, a.Repos.Inbox, a.Infrastructure.FingerprintHasher)
		if err != nil {
			return nil, fmt.Errorf("%s: create collection notification processor: %w", op, err)
		}

		handler, err := collectionaccounted.New(processor, a.Infrastructure.Logger)
		if err != nil {
			return nil, fmt.Errorf("%s: create collection accounted handler: %w", op, err)
		}

		if err := registry.Register(topic, handler.Handle); err != nil {
			return nil, fmt.Errorf("%s: register collection accounted handler: %w", op, err)
		}
	}

	if topic := strings.TrimSpace(a.Config.Infrastructure.Messaging.Kafka.Topics.MerchantRefundResults); topic != "" {
		handler, err := merchantrefund.New(a.UseCases.MerchantSettlement)
		if err != nil {
			return nil, fmt.Errorf("%s: create merchant refund handler: %w", op, err)
		}

		if err := registry.Register(topic, handler.Handle); err != nil {
			return nil, fmt.Errorf("%s: register merchant refund handler: %w", op, err)
		}
	}

	return registry, nil
}

// consumerTopicBinding pairs a handler registration topic (KAFKA_TOPIC_*) with
// the matching Kafka consumer subscription env (KAFKA_CONSUMER_TOPIC_*).
type consumerTopicBinding struct {
	name         string
	handlerEnv   string
	consumerEnv  string
	handlerTopic string
}

// validateConsumerSubscriptions makes unhandled or misconfigured Kafka topics a
// startup error rather than silently consuming and quarantining payment messages.
//
// Empty values and handler/consumer mismatches are reported separately so ops can
// tell a missing env from a typo between KAFKA_TOPIC_* and KAFKA_CONSUMER_TOPIC_*.
func validateConsumerSubscriptions(cfg *config.Config) error {
	const op = "consumer subscription validation"

	if cfg == nil {
		return fmt.Errorf("%s: config is required", op)
	}

	m := cfg.Infrastructure.Messaging
	if m.Provider != adaptermessaging.KafkaProvider {
		return nil
	}

	bindings := []consumerTopicBinding{
		{
			name:         "payment_results",
			handlerEnv:   "KAFKA_TOPIC_PAYMENT_RESULTS",
			consumerEnv:  "KAFKA_CONSUMER_TOPIC_PAYMENT_RESULTS",
			handlerTopic: strings.TrimSpace(cfg.PaymentResultsTopic()),
		},
		{
			name:         "installment_payment_reconciliation_results",
			handlerEnv:   "KAFKA_TOPIC_INSTALLMENT_PAYMENT_RECONCILIATION_RESULTS",
			consumerEnv:  "KAFKA_CONSUMER_TOPIC_INSTALLMENT_PAYMENT_RECONCILIATION_RESULTS",
			handlerTopic: strings.TrimSpace(cfg.InstallmentPaymentReconciliationResultsTopic()),
		},
	}

	if cfg.External.Merchant.Provider == "grpc" {
		bindings = append(bindings,
			consumerTopicBinding{
				name:         "merchant_lifecycle",
				handlerEnv:   "KAFKA_TOPIC_MERCHANT_LIFECYCLE",
				consumerEnv:  "KAFKA_CONSUMER_TOPIC_MERCHANT_LIFECYCLE",
				handlerTopic: strings.TrimSpace(m.Kafka.Topics.MerchantLifecycle),
			},
			consumerTopicBinding{
				name:         "merchant_outlet_lifecycle",
				handlerEnv:   "KAFKA_TOPIC_MERCHANT_OUTLET_LIFECYCLE",
				consumerEnv:  "KAFKA_CONSUMER_TOPIC_MERCHANT_OUTLET_LIFECYCLE",
				handlerTopic: strings.TrimSpace(m.Kafka.Topics.MerchantOutletLifecycle),
			},
			consumerTopicBinding{
				name:         "merchant_participation_lifecycle",
				handlerEnv:   "KAFKA_TOPIC_MERCHANT_PARTICIPATION_LIFECYCLE",
				consumerEnv:  "KAFKA_CONSUMER_TOPIC_MERCHANT_PARTICIPATION_LIFECYCLE",
				handlerTopic: strings.TrimSpace(m.Kafka.Topics.MerchantParticipationLifecycle),
			},
		)
	}

	for _, b := range bindings {
		if b.handlerTopic == "" {
			return fmt.Errorf(
				"%s: handler topic for %s is empty (%s must be set)",
				op,
				b.name,
				b.handlerEnv,
			)
		}
	}

	if topic := strings.TrimSpace(m.Kafka.Topics.FinancialEvents); topic != "" {
		bindings = append(bindings, consumerTopicBinding{
			name: "financial_events", handlerEnv: "KAFKA_TOPIC_FINANCIAL_EVENTS",
			consumerEnv: "infrastructure.messaging.kafka.consumer.financial_events_topic", handlerTopic: topic,
		})
	}

	if topic := strings.TrimSpace(m.Kafka.Topics.MerchantRefundResults); topic != "" {
		bindings = append(bindings, consumerTopicBinding{
			name:         "merchant_refund_results",
			handlerEnv:   "infrastructure.messaging.kafka.topics.merchant_refund_results",
			consumerEnv:  "infrastructure.messaging.kafka.consumer.topics",
			handlerTopic: topic,
		})
	}

	configured := make(map[string]consumerTopicBinding, len(bindings))
	for _, b := range bindings {
		if previous, exists := configured[b.handlerTopic]; exists {
			return fmt.Errorf("%s: handler topics must be distinct: %s and %s both resolve to %q", op, previous.handlerEnv, b.handlerEnv, b.handlerTopic)
		}

		configured[b.handlerTopic] = b
	}

	activeSubscriptions := cfg.ActiveConsumerSubscriptionTopics()
	subscribed := make([]string, 0, len(activeSubscriptions))
	seenSubscribed := make(map[string]struct{}, len(activeSubscriptions))

	for _, raw := range activeSubscriptions {
		topic := strings.TrimSpace(raw)
		if topic == "" {
			return fmt.Errorf(
				"%s: kafka.consumer.topics contains an empty entry (check %s and %s)",
				op,
				bindings[0].consumerEnv,
				bindings[1].consumerEnv,
			)
		}

		if _, dup := seenSubscribed[topic]; dup {
			return fmt.Errorf("%s: duplicate subscribed topic %q", op, topic)
		}

		seenSubscribed[topic] = struct{}{}
		subscribed = append(subscribed, topic)
	}

	if len(subscribed) == 0 {
		return fmt.Errorf(
			"%s: kafka.consumer.topics is empty (set %s and %s)",
			op,
			bindings[0].consumerEnv,
			bindings[1].consumerEnv,
		)
	}

	handlerByTopic := make(map[string]consumerTopicBinding, len(bindings))
	for _, b := range bindings {
		handlerByTopic[b.handlerTopic] = b
	}

	for _, topic := range subscribed {
		if _, ok := handlerByTopic[topic]; ok {
			continue
		}

		return fmt.Errorf(
			"%s: subscribed topic %q has no matching handler topic "+
				"(configured handlers: %s=%q from %s, %s=%q from %s; "+
				"each %s must equal its matching %s — this is usually a typo or env mismatch)",
			op,
			topic,
			bindings[0].name,
			bindings[0].handlerTopic,
			bindings[0].handlerEnv,
			bindings[1].name,
			bindings[1].handlerTopic,
			bindings[1].handlerEnv,
			"KAFKA_CONSUMER_TOPIC_*",
			"KAFKA_TOPIC_*",
		)
	}

	for _, b := range bindings {
		if _, ok := seenSubscribed[b.handlerTopic]; ok {
			continue
		}

		return fmt.Errorf(
			"%s: handler topic for %s is %q (%s) but it is not subscribed in kafka.consumer.topics "+
				"(set %s to the same value; currently subscribed: %s)",
			op,
			b.name,
			b.handlerTopic,
			b.handlerEnv,
			b.consumerEnv,
			formatTopicList(subscribed),
		)
	}

	return nil
}

func formatTopicList(topics []string) string {
	if len(topics) == 0 {
		return "(none)"
	}

	quoted := make([]string, 0, len(topics))
	for _, topic := range topics {
		quoted = append(quoted, strconv.Quote(topic))
	}

	return strings.Join(quoted, ", ")
}
