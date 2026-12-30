package config

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	adaptercache "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/cache"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	errorreportingnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/errorreporting/noop"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/health"
	adapterhttpclient "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/httpclient"
	adapterlog "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging"
	metricsnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/metrics/noop"
	taskadapter "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/task"
	"github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/task"
)

func TestHTTPClient_newHTTPClientInfrastructure_UnknownProvider(t *testing.T) {
	t.Parallel()

	_, err := (HTTPClient{Provider: "unknown"}).newHTTPClientInfrastructure(
		adapterclock.NewSystem(time.UTC, time.UTC),
		lognoop.New(),
		metricsnoop.New(),
		nil,
	)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unsupported http client provider: "unknown"`)
}

func TestHTTPClient_newHTTPClientInfrastructure_Noop(t *testing.T) {
	t.Parallel()

	metrics := metricsnoop.New()
	httpMetrics := metrics

	client, err := (HTTPClient{Provider: adapterhttpclient.NoopProvider}).newHTTPClientInfrastructure(
		adapterclock.NewSystem(time.UTC, time.UTC),
		lognoop.New(),
		httpMetrics,
		nil,
	)
	require.NoError(t, err)
	require.NotNil(t, client)
	require.NoError(t, client.Close())
}

func TestHTTPClient_newHTTPClientInfrastructure_Standard(t *testing.T) {
	t.Parallel()

	metrics := metricsnoop.New()
	httpMetrics := metrics

	cfg := validHTTPClient()
	client, err := cfg.newHTTPClientInfrastructure(
		adapterclock.NewSystem(time.UTC, time.UTC),
		lognoop.New(),
		httpMetrics,
		nil,
	)
	require.NoError(t, err)
	require.NotNil(t, client)
	require.NoError(t, client.Close())
}

func TestCache_newCacheInfrastructure_UnknownProvider(t *testing.T) {
	t.Parallel()

	_, err := (Cache{Provider: "memcached"}).newCacheInfrastructure(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unsupported cache provider: "memcached"`)
}

func TestCache_newNoopCacheInfrastructure(t *testing.T) {
	t.Parallel()

	cacheInfra, err := (Cache{Provider: adaptercache.NoopProvider}).newCacheInfrastructure(context.Background())
	require.NoError(t, err)
	require.NotNil(t, cacheInfra)
}

func TestCache_newRedisInfrastructure_EmptyAddr(t *testing.T) {
	t.Parallel()

	_, err := (Cache{
		Provider: adaptercache.RedisProvider,
	}).newRedisInfrastructure(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid cache.redis.addr: empty")
}

func TestCache_newRedisInfrastructure_Miniredis(t *testing.T) {
	t.Parallel()

	server, err := miniredis.Run()
	require.NoError(t, err)
	t.Cleanup(server.Close)

	cacheInfra, err := (Cache{
		Provider: adaptercache.RedisProvider,
		Redis: Redis{
			Addr:        server.Addr(),
			DialTimeout: time.Second,
			ReadTimeout: time.Second,
		},
	}).newCacheInfrastructure(context.Background())
	require.NoError(t, err)
	require.NotNil(t, cacheInfra)

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	require.NoError(t, cacheInfra.Set(ctx, "config:test", []byte("ok"), time.Minute))
}

func TestCache_newRedisInfrastructure_UnreachableAddr(t *testing.T) {
	t.Parallel()

	_, err := (Cache{
		Provider: adaptercache.RedisProvider,
		Redis: Redis{
			Addr:        "127.0.0.1:1",
			DialTimeout: 100 * time.Millisecond,
		},
	}).newCacheInfrastructure(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "connect redis cache")
}

func TestMessaging_newPublisherInfrastructure_UnknownProvider(t *testing.T) {
	t.Parallel()

	_, err := (Messaging{Provider: "nats"}).newPublisherInfrastructure()
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unsupported messaging provider: "nats"`)
}

func TestMessaging_newPublisherInfrastructure_Noop(t *testing.T) {
	t.Parallel()

	publisher, err := (Messaging{Provider: messaging.NoopProvider}).newPublisherInfrastructure()
	require.NoError(t, err)
	require.NotNil(t, publisher)
	require.NoError(t, publisher.Close())
}

func kafkaMessagingWithoutBrokers() Messaging {
	return Messaging{
		Provider: messaging.KafkaProvider,
		Kafka: Kafka{
			Topics: Topics{
				PaymentResults:                                   "financial-core.payment-results",
				PaymentApplicationResults:                        "financial-core.payment-application-results",
				InstallmentPaymentRequests:                       "bnpl.installment-payment-requests",
				InstallmentPaymentReconciliationRequests:         "bnpl.installment-payment-reconciliation-requests",
				InstallmentPaymentReconciliationResults:          "financial-core.installment-payment-reconciliation-results",
				InstallmentPaymentReconciliationAcknowledgements: "bnpl.installment-payment-reconciliation-acknowledgements",
				NotificationCommands:                             "notification.commands",
			},
			Consumer: Consumer{
				RetryInitialBackoff: time.Second,
				RetryMaxBackoff:     time.Second,
			},
		},
	}
}

func TestMessaging_newPublisherInfrastructure_KafkaEmptyBrokers(t *testing.T) {
	t.Parallel()

	publisher, err := kafkaMessagingWithoutBrokers().newPublisherInfrastructure()
	require.ErrorContains(t, err, "kafka producer brokers: empty")
	require.True(t, publisher == nil, "failed constructor must return a nil interface, not a typed nil")
}

func TestMessaging_validateKafkaTopics_MissingPaymentApplicationResults(t *testing.T) {
	t.Parallel()

	err := (Messaging{
		Provider: messaging.KafkaProvider,
		Kafka: Kafka{
			Topics: Topics{
				PaymentResults: "financial-core.payment-results",
			},
		},
	}).validateKafkaTopics()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "payment_application_results")
}

func TestConfig_PaymentApplicationResultsTopic(t *testing.T) {
	t.Parallel()

	cfg := &Config{
		Infrastructure: Infrastructure{
			Messaging: Messaging{
				Kafka: Kafka{
					Topics: Topics{
						PaymentApplicationResults: "financial_core.payment_application_results",
					},
				},
			},
		},
	}

	assert.Equal(t, "financial_core.payment_application_results", cfg.PaymentApplicationResultsTopic())
}

func TestMessaging_newSubscriberInfrastructure_UnknownProvider(t *testing.T) {
	t.Parallel()

	logger := mock.NewLogger(t)

	_, err := (Messaging{Provider: "nats"}).newSubscriberInfrastructure(logger, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unsupported messaging provider: "nats"`)
}

func TestMessaging_newSubscriberInfrastructure_Noop(t *testing.T) {
	t.Parallel()

	logger := mock.NewLogger(t)

	subscriber, err := (Messaging{Provider: messaging.NoopProvider}).newSubscriberInfrastructure(logger, nil)
	require.NoError(t, err)
	require.NotNil(t, subscriber)
	require.NoError(t, subscriber.Close())
}

func TestMessaging_newSubscriberInfrastructure_KafkaEmptyBrokers(t *testing.T) {
	t.Parallel()

	logger := mock.NewLogger(t)
	subscriber, err := kafkaMessagingWithoutBrokers().newSubscriberInfrastructure(
		logger,
		nil,
	)
	require.ErrorContains(t, err, "kafka consumer brokers: empty")
	require.True(t, subscriber == nil, "failed constructor must return a nil interface, not a typed nil")
}

func TestMessaging_newHealthInfrastructure_UnknownProvider(t *testing.T) {
	t.Parallel()

	_, err := (Messaging{Provider: "nats"}).newHealthInfrastructure()
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unknown messaging provider "nats"`)
}

func TestMessaging_newHealthInfrastructure_Noop(t *testing.T) {
	t.Parallel()

	checker, err := (Messaging{Provider: messaging.NoopProvider}).newHealthInfrastructure()
	require.NoError(t, err)
	require.NotNil(t, checker)
}

func TestMessaging_newHealthInfrastructure_KafkaEmptyBrokers(t *testing.T) {
	t.Parallel()

	_, err := (Messaging{
		Provider: messaging.KafkaProvider,
		Kafka:    Kafka{Brokers: []string{}},
	}).newHealthInfrastructure()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create kafka health client")
}

func TestLogger_newLoggerInfrastructure_UnknownProvider(t *testing.T) {
	t.Parallel()

	_, err := (Logger{Provider: "zap"}).newLoggerInfrastructure()
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unsupported log provider: "zap"`)
}

func TestLogger_newNoopLoggerInfrastructure(t *testing.T) {
	t.Parallel()

	logger, err := (Logger{Provider: adapterlog.NoopProvider}).newLoggerInfrastructure()
	require.NoError(t, err)
	require.NotNil(t, logger)
}

func TestLogger_newSlogLoggerInfrastructure(t *testing.T) {
	t.Parallel()

	logger, err := (Logger{
		Provider: adapterlog.SlogProvider,
		Slog: Slog{
			Level:       log.InfoLevel,
			Format:      log.JSONFormat,
			PrettyPrint: false,
		},
	}).newLoggerInfrastructure()
	require.NoError(t, err)
	require.NotNil(t, logger)
}

func TestLogger_newSlogLoggerInfrastructure_PrettyPrintDoesNotRequireDebug(t *testing.T) {
	t.Parallel()

	logger, err := (Logger{
		Provider: adapterlog.SlogProvider,
		Slog: Slog{
			Level:       log.InfoLevel,
			Format:      log.JSONFormat,
			PrettyPrint: true,
		},
	}).newLoggerInfrastructure()
	require.NoError(t, err)
	require.NotNil(t, logger)
}

func TestLogger_slogLevel_Invalid(t *testing.T) {
	t.Parallel()

	_, err := (Logger{
		Slog: Slog{Level: "verbose"},
	}).slogLevel()
	require.Error(t, err)
	assert.Contains(t, err.Error(), `invalid log level: "verbose"`)
}

func TestLogger_logFormat_Invalid(t *testing.T) {
	t.Parallel()

	_, err := (Logger{
		Slog: Slog{Format: "xml"},
	}).logFormat()
	require.Error(t, err)
	assert.Contains(t, err.Error(), `invalid log format: "xml"`)
}

func TestTask_newTaskInfrastructure_UnknownProvider(t *testing.T) {
	t.Parallel()

	logger := mock.NewLogger(t)

	_, err := (Task{Provider: "cron"}).newTaskInfrastructure(logger, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unsupported task provider: "cron"`)
}

func TestTask_newNoopTaskInfrastructure(t *testing.T) {
	t.Parallel()

	logger := mock.NewLogger(t)

	runtime, err := (Task{Provider: taskadapter.NoopProvider}).newTaskInfrastructure(logger, nil)
	require.NoError(t, err)
	require.NotNil(t, runtime)
}

func TestTask_newInProcessTaskInfrastructure(t *testing.T) {
	t.Parallel()

	logger := mock.NewLogger(t)

	runtime, err := (Task{
		Provider: taskadapter.InProcessProvider,
		InProcess: InProcess{
			DefaultTimezone: "UTC",
		},
	}).newTaskInfrastructure(logger, errorreportingnoop.New())
	require.NoError(t, err)
	require.NotNil(t, runtime)
}

func TestTask_getTaskDefinitions(t *testing.T) {
	t.Parallel()

	taskCfg := Task{
		Scheduled: ScheduledTasks{
			RuntimeGoroutineMetrics: TaskDefinition{
				Enabled: true,
				Handler: "metrics",
			},
			OutboxPublisher: TaskDefinition{
				Enabled: false,
				Handler: "outbox",
			},
		},
	}

	definitions, err := taskCfg.getTaskDefinitions()
	require.NoError(t, err)
	require.Len(t, definitions, 17)
	assert.Equal(t, "runtime_goroutine_metrics", definitions[0].Name)
	assert.True(t, definitions[0].Enabled)
	assert.Equal(t, "outbox_publisher", definitions[1].Name)
	assert.False(t, definitions[1].Enabled)
	assert.Equal(t, "installment_offer_expiry", definitions[2].Name)
	assert.False(t, definitions[2].Enabled)
	assert.Equal(t, "contract_payment_pending_expiry", definitions[3].Name)
	assert.False(t, definitions[3].Enabled)
	assert.Equal(t, "checkout_session_expiry", definitions[4].Name)
	assert.False(t, definitions[4].Enabled)
	assert.Equal(t, "checkout_session_confirming_recovery", definitions[5].Name)
	assert.False(t, definitions[5].Enabled)
	assert.Equal(t, "checkout_verification_expiry", definitions[6].Name)
	assert.False(t, definitions[6].Enabled)
	assert.Equal(t, "merchant_terminal_issuance_scrub", definitions[7].Name)
	assert.False(t, definitions[7].Enabled)
	assert.Equal(t, "merchant_payment_link_expiry", definitions[8].Name)
	assert.False(t, definitions[8].Enabled)
	assert.Equal(t, "saga_executor", definitions[9].Name)
	assert.False(t, definitions[9].Enabled)
	assert.Equal(t, "installment_mark_due", definitions[10].Name)
	assert.False(t, definitions[10].Enabled)
	assert.Equal(t, "installment_mark_overdue", definitions[11].Name)
	assert.False(t, definitions[11].Enabled)
	assert.Equal(t, "installment_assess_late_fees", definitions[12].Name)
	assert.False(t, definitions[12].Enabled)
	assert.Equal(t, "payment_attempt_reconciliation", definitions[13].Name)
	assert.False(t, definitions[13].Enabled)
	assert.Equal(t, "payment_attempt_expiration", definitions[14].Name)
	assert.False(t, definitions[14].Enabled)
	assert.Equal(t, "repayment_reminder_dispatch", definitions[15].Name)
	assert.False(t, definitions[15].Enabled)
	assert.Equal(t, "collections_assessment", definitions[16].Name)
	assert.False(t, definitions[16].Enabled)
}

func TestTaskTrigger_ToCore_InvalidInterval(t *testing.T) {
	t.Parallel()

	_, err := (TaskTrigger{
		Type:     task.TriggerInterval,
		Interval: "not-a-duration",
	}).ToCore()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "parse task interval")
}

func TestTaskTrigger_ToCore_ValidInterval(t *testing.T) {
	t.Parallel()

	trigger, err := (TaskTrigger{
		Type:     task.TriggerInterval,
		Interval: "30s",
	}).ToCore()
	require.NoError(t, err)
	assert.Equal(t, 30*time.Second, trigger.Interval)
}

func TestCircuitBreaker_newCircuitBreakerInfrastructure_UnknownProvider(t *testing.T) {
	t.Parallel()

	_, err := (CircuitBreaker{Provider: "hystrix"}).newCircuitBreakerInfrastructure()
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unsupported circuit breaker provider: "hystrix"`)
}

func TestCircuitBreaker_newNoopCircuitBreakerInfrastructure(t *testing.T) {
	t.Parallel()

	cb, err := (CircuitBreaker{Provider: circuitbreaker.NoopProvider}).newCircuitBreakerInfrastructure()
	require.NoError(t, err)
	require.NotNil(t, cb)
}

func TestCircuitBreaker_newGoBreakerCircuitBreakerInfrastructure(t *testing.T) {
	t.Parallel()

	cb, err := (CircuitBreaker{
		Provider: circuitbreaker.GoBreakerProvider,
		GoBreaker: GoBreakerCircuitBreaker{
			MaxRequests:      3,
			Interval:         time.Minute,
			Timeout:          30 * time.Second,
			FailureThreshold: 5,
		},
	}).newCircuitBreakerInfrastructure()
	require.NoError(t, err)
	require.NotNil(t, cb)
}

func TestClock_newSystemClockInfrastructure_InvalidLocation(t *testing.T) {
	t.Parallel()

	_, err := (Clock{Location: "Invalid/Timezone"}).newSystemClockInfrastructure()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid infrastructure.clock.location")
}

func TestClock_newSystemClockInfrastructure_InvalidBusinessLocation(t *testing.T) {
	t.Parallel()

	_, err := (Clock{
		Location:         "UTC",
		BusinessLocation: "Invalid/Timezone",
	}).newSystemClockInfrastructure()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid infrastructure.clock.business_location")
}

func TestClock_newSystemClockInfrastructure_Valid(t *testing.T) {
	t.Parallel()

	clockInfra, err := (Clock{
		Location:         "UTC",
		BusinessLocation: "Asia/Tehran",
	}).newSystemClockInfrastructure()
	require.NoError(t, err)
	require.NotNil(t, clockInfra)
}

func TestTrace_newTraceInfrastructure(t *testing.T) {
	t.Parallel()

	provider, err := (Trace{}).newTraceInfrastructure(context.Background(), "development")
	require.NoError(t, err)
	require.NotNil(t, provider)
}

func TestHealthCheck_newDependencyCheckerInfrastructure_UnknownCheck(t *testing.T) {
	t.Parallel()

	_, err := (HealthCheck{
		Checks: []health.Check{"unknown"},
	}).newDependencyCheckerInfrastructure(nil, nil, nil, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unknown health check "unknown"`)
}

func TestHealthCheck_newDependencyCheckerInfrastructure_KnownChecks(t *testing.T) {
	t.Parallel()

	pool := mock.NewPool(t)
	healthRepo := mock.NewRepoHealth(t)
	cacheInfra := mock.NewCache(t)
	messagingHealth := mock.NewMessagingHealth(t)

	checker, err := (HealthCheck{
		Checks: []health.Check{
			health.DatabaseCheck,
			health.CacheCheck,
			health.MessagingCheck,
		},
	}).newDependencyCheckerInfrastructure(pool, healthRepo, cacheInfra, messagingHealth)
	require.NoError(t, err)
	require.NotNil(t, checker)
}

func TestConfig_NewTaskInfrastructure_ProductionRejectsNoop(t *testing.T) {
	t.Parallel()

	cfg := &Config{
		Runtime: Runtime{Environment: "production"},
		Infrastructure: Infrastructure{
			Task: Task{Provider: taskadapter.NoopProvider},
		},
	}

	_, err := cfg.NewTaskInfrastructure(mock.NewLogger(t), nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), `task provider "noop" is not allowed in production`)
}

func TestTask_MerchantOnboardingContinuation(t *testing.T) {
	cfg := Task{Scheduled: ScheduledTasks{
		MerchantOnboardingContinuation: TaskDefinition{
			Enabled: true, Handler: "merchant_onboarding_continuation",
			Trigger: TaskTrigger{Type: task.TriggerInterval, Interval: "15s", RunOnStart: true},
		},
	}}
	definitions, err := cfg.getTaskDefinitions()
	require.NoError(t, err)
	require.Len(t, definitions, 18)
	entry := definitions[len(definitions)-1]
	require.Equal(t, "merchant_onboarding_continuation", entry.Name)
	require.True(t, entry.Enabled)
	trigger, err := entry.Trigger.ToCore()
	require.NoError(t, err)
	require.Equal(t, 15*time.Second, trigger.Interval)
	require.True(t, trigger.RunOnStart)
}
