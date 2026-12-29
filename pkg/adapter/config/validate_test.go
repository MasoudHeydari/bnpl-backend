package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/internal/buildprofile"
	creditassessmentext "github.com/parstis/bnpl-backend/pkg/adapter/external/services/creditassessment"
	customerext "github.com/parstis/bnpl-backend/pkg/adapter/external/services/customer"
	checkoutpaymentext "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/checkoutpayment"
	merchantext "github.com/parstis/bnpl-backend/pkg/adapter/external/services/merchant"
	notificationext "github.com/parstis/bnpl-backend/pkg/adapter/external/services/notification"
	adaptercache "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/cache"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker"
	adaptererrorreporting "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/errorreporting"
	adapterhttpclient "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/httpclient"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging"
	adapterpdf "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/pdf"
	taskadapter "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/task"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	coretask "github.com/parstis/bnpl-backend/pkg/core/task"
)

// skipIfProductionBinary skips tests that assert development-only allowances.
// Production-capability binaries enforce production safety even when
// runtime.environment is development.
func skipIfProductionBinary(t *testing.T) {
	t.Helper()

	if buildprofile.IsProduction() {
		t.Skip("requires development build profile")
	}
}

// requireProductionIdentityAndNotification configures non-noop Identity and
// Notification gRPC settings required for production validation fixtures.
func requireProductionIdentityAndNotification(cfg *Config) {
	cfg.External.Customer.Provider = string(customerext.GRPCProvider)
	cfg.External.Customer.GRPC.Address = "127.0.0.1:50053"
	cfg.External.Customer.GRPC.Timeout = time.Second
	cfg.External.Customer.GRPC.ConnectionTimeout = 10 * time.Second
	cfg.External.Notification.Provider = string(notificationext.GRPCProvider)
	cfg.External.Notification.GRPC.Address = "127.0.0.1:50054"
	cfg.External.Notification.GRPC.Timeout = time.Second
	cfg.External.Notification.GRPC.ConnectionTimeout = 10 * time.Second
}

// requireProductionPaymentLinkResolveRateLimit enables public resolve rate
// limiting with a Redis cache provider, as required in production.
func requireProductionPaymentLinkResolveRateLimit(cfg *Config) {
	cfg.Usecases.MerchantPaymentLink.ResolveRateLimit = MerchantPaymentLinkResolveRateLimit{
		Enabled:                 true,
		RequestsPerWindow:       60,
		Window:                  time.Minute,
		ClientEnabled:           true,
		ClientRequestsPerWindow: 120,
		ClientWindow:            time.Minute,
		TrustedProxyProof:       model.NewSecret("test-gateway-proof"),
	}
	cfg.Infrastructure.Cache.Provider = adaptercache.RedisProvider
	cfg.Infrastructure.Cache.Redis.Addr = "127.0.0.1:6379"
}

// requireProductionMerchant configures Merchant gRPC + lifecycle topics required
// when runtime.environment is production.
func requireProductionMerchant(cfg *Config) {
	cfg.External.Merchant = ExternalMerchant{
		Provider: string(merchantext.GRPCProvider),
		GRPC: ExternalMerchantGRPC{
			Address:           "127.0.0.1:50055",
			Timeout:           time.Second,
			ConnectionTimeout: 10 * time.Second,
			TLS: ExternalMerchantGRPCTLS{
				CAFile:     "ca.crt",
				CertFile:   "cert.crt",
				KeyFile:    "key.pem",
				ServerName: "merchant",
			},
		},
	}
	cfg.Infrastructure.Messaging.Kafka.Topics.MerchantLifecycle = "merchant.lifecycle.events.v1"
	cfg.Infrastructure.Messaging.Kafka.Topics.MerchantOutletLifecycle = "merchant.outlet.lifecycle.events.v1"
	cfg.Infrastructure.Messaging.Kafka.Topics.MerchantParticipationLifecycle = "merchant.business.line.participation.events.v1"
	cfg.Infrastructure.Messaging.Kafka.Consumer.MerchantLifecycleTopic = "merchant.lifecycle.events.v1"
	cfg.Infrastructure.Messaging.Kafka.Consumer.MerchantOutletLifecycleTopic = "merchant.outlet.lifecycle.events.v1"
	cfg.Infrastructure.Messaging.Kafka.Consumer.MerchantParticipationLifecycleTopic = "merchant.business.line.participation.events.v1"
}

func enabledSagaExecutorTask(provider taskadapter.Provider) Task {
	return Task{
		Provider: provider,
		InProcess: InProcess{
			DefaultTimezone: "UTC",
		},
		Scheduled: ScheduledTasks{
			CollectionsAssessment:     TaskDefinition{Enabled: true, Handler: "collections_assessment", Trigger: TaskTrigger{Type: "interval", Interval: "15m"}},
			RepaymentReminderDispatch: TaskDefinition{Enabled: true, Handler: "repayment_reminder_dispatch", Trigger: TaskTrigger{Type: "interval", Interval: "5m"}},
			SagaExecutor: TaskDefinition{
				Enabled: true,
				Handler: "saga_executor",
				Trigger: TaskTrigger{
					Type:     "interval",
					Interval: "10s",
				},
			},
			PaymentAttemptReconciliation: TaskDefinition{
				Enabled: true,
				Handler: "payment_attempt_reconciliation",
				Trigger: TaskTrigger{
					Type:     "interval",
					Interval: "30s",
				},
			},
			ContractPaymentPendingExpiry: TaskDefinition{
				Enabled: true,
				Handler: "contract_payment_pending_expiry",
				Trigger: TaskTrigger{
					Type:     "interval",
					Interval: "1m",
				},
			},
			MerchantTerminalIssuanceScrub: TaskDefinition{
				Enabled: true,
				Handler: "merchant_terminal_issuance_scrub",
				Trigger: TaskTrigger{
					Type:     "interval",
					Interval: "5m",
				},
			},
		},
	}
}

func validHTTPClient() HTTPClient {
	return HTTPClient{
		Provider: adapterhttpclient.StandardProvider,
		Standard: HTTPClientStandard{
			MaxInFlight:      50,
			MaxQueueSize:     100,
			QueueWaitTimeout: 500 * time.Millisecond,
			Timeout:          5 * time.Second,
			Transport: HTTPClientTransport{
				DialTimeout:           2 * time.Second,
				TLSHandshakeTimeout:   2 * time.Second,
				ResponseHeaderTimeout: 3 * time.Second,
				IdleConnTimeout:       90 * time.Second,
				MaxIdleConns:          100,
				MaxIdleConnsPerHost:   20,
				MaxConnsPerHost:       50,
			},
		},
	}
}

func validConfig() *Config {
	cfg := &Config{
		Runtime: Runtime{Environment: "development"},
		Domain: Domain{
			SupportedJurisdictions: []model.Jurisdiction{model.IRJurisdiction},
		},
		Database: Database{
			Host: "localhost",
			Port: 5432,
			Name: "bnpl",
			PGPassEntries: struct {
				Normal model.Secret `yaml:"normal"`
			}{
				Normal: model.NewSecret("localhost:5432:bnpl:bnpl:secret"),
			},
		},
		Usecases: Usecases{
			CheckoutSession: CheckoutSession{
				PublicOrigin: "https://bnpl.example",
				PublicOriginPolicy: PublicOriginPolicyConfig{
					AllowedHosts: []string{"bnpl.example"},
				},
				TTL:                        30 * time.Minute,
				ExpiryBatchSize:            100,
				LifecycleEventsDestination: "bnpl.merchant.checkout.events.v1",
				CustomerPhoneEncryptionKeys: KeyEntries{
					{ID: "p1", Secret: model.NewSecret("ZGV2LW9ubHktY3VzdG9tZXItcGhvbmUta2V5LTAxMjM=")},
				},
				OTPPepperKeys: KeyEntries{
					{ID: "o1", Secret: model.NewSecret("test-checkout-otp-pepper-0123456789ab")},
				},
			},
			OutboxPublisher: OutboxPublisher{
				WorkerID:               "worker-1",
				BatchSize:              10,
				RetryBaseDelay:         time.Second,
				RetryMaxDelay:          time.Minute,
				ProcessingLeaseTimeout: time.Minute,
			},
			Installment: Installment{
				MarkDueBatchSize:       100,
				MarkOverdueBatchSize:   100,
				AssessLateFeeBatchSize: 100,
			},
			Contract: Contract{
				PaymentResultProcessingGracePeriod: time.Minute,
				ExpiryBatchSize:                    100,
			},
			PaymentAttemptReconciliation: PaymentAttemptReconciliation{
				BatchSize:      100,
				RetryBaseDelay: time.Second,
				RetryMaxDelay:  time.Minute,
			},
			PaymentAttemptExpiration: PaymentAttemptExpiration{
				BatchSize:        100,
				SafetyAfterLease: time.Minute,
			},
			Collections: Collections{
				BatchSize: 100,
			},
			MerchantTerminal: MerchantTerminal{
				APIKeyPepper: model.NewSecret("test-merchant-terminal-api-key-pepper-32b"),
				Rotation: MerchantTerminalRotation{
					DefaultGracePeriod: 24 * time.Hour,
					MaxGracePeriod:     7 * 24 * time.Hour,
				},
				IssuanceDeliveryTTL: 24 * time.Hour,
				IssuanceEncryptionKeys: KeyEntries{
					{ID: "m1", Secret: model.NewSecret("dGVzdC1tZXJjaGFudC1hdXRoLWlzc3VhbmNlLWtleSE=")},
				},
			},
			MerchantPaymentLink: MerchantPaymentLink{
				Rotation: MerchantPaymentLinkRotation{
					DefaultGracePeriod: time.Hour,
					MaxGracePeriod:     24 * time.Hour,
				},
				IssuanceDeliveryTTL: 24 * time.Hour,
				ExpireBatchSize:     100,
			},
		},
		Infrastructure: Infrastructure{
			Clock: Clock{
				Location:         "UTC",
				BusinessLocation: "UTC",
			},
			Logger:         Logger{Provider: log.NoopProvider},
			HTTPClient:     validHTTPClient(),
			Cache:          Cache{Provider: adaptercache.NoopProvider},
			Messaging:      Messaging{Provider: messaging.NoopProvider},
			Task:           enabledSagaExecutorTask(taskadapter.InProcessProvider),
			CircuitBreaker: CircuitBreaker{Provider: circuitbreaker.NoopProvider},
			Renderer: Renderer{
				Provider: adapterpdf.GotenbergProvider,
				Gotenberg: RendererGotenberg{
					BaseURL: "http://gotenberg:3000",
				},
			},
		},
		External: External{
			CreditAssessment: ExternalCreditAssessment{
				Provider: string(creditassessmentext.NoopProvider),
			},
			FinancialCore: ExternalFinancialCore{
				Provider:         string(checkoutpaymentext.NoopProvider),
				PaymentReturnURL: "https://bnpl.example/payments/return",
			},
			Customer: ExternalCustomer{
				Provider: string(customerext.NoopProvider),
			},
			Notification: ExternalNotification{
				Provider: string(notificationext.NoopProvider),
			},
		},
		Versions: Versions{
			Config:   Version,
			Database: DatabaseVersion,
		},
	}
	cfg.Usecases.ShortLink.PublicHost = "short.bnpl.test"
	cfg.Usecases.ShortLink.RepaymentDestinationURL = "https://frontend.bnpl.test/repayment"
	cfg.Usecases.ShortLink.AllowedDestinationHosts = []string{"frontend.bnpl.test"}

	// Production binaries reject noop providers regardless of runtime.environment.
	// Keep the shared fixture Validate()-clean under both build profiles.
	if buildprofile.IsProduction() {
		hardenValidConfigForProductionBinary(cfg)
	}

	return cfg
}

func hardenValidConfigForProductionBinary(cfg *Config) {
	cfg.Infrastructure.Logger.Provider = log.SlogProvider
	cfg.Infrastructure.Messaging = Messaging{
		Provider: messaging.KafkaProvider,
		Kafka: Kafka{
			Brokers:  []string{"localhost:9092"},
			ClientID: "bnpl",
			GroupID:  "bnpl",
			Topics: Topics{
				PaymentResults:                                   "payment.results",
				AuditEvents:                                      "audit.events",
				PaymentApplicationResults:                        "payment.application.results",
				InstallmentPaymentRequests:                       "installment.payment.requests",
				InstallmentPaymentReconciliationRequests:         "installment.payment.reconciliation.requests",
				InstallmentPaymentReconciliationResults:          "installment.payment.reconciliation.results",
				InstallmentPaymentReconciliationAcknowledgements: "installment.payment.reconciliation.acknowledgements",
				NotificationSMSRequests:                          "notification.sms.requests",
				NotificationCommands:                             "notification.commands.v1",
			},
		},
	}
	cfg.Infrastructure.CircuitBreaker.Provider = circuitbreaker.GoBreakerProvider
	cfg.External.CreditAssessment.Provider = string(creditassessmentext.CreditBureauProvider)
	cfg.External.FinancialCore.Provider = string(checkoutpaymentext.GRPCProvider)
	cfg.External.FinancialCore.GRPC.Address = "127.0.0.1:50052"
	cfg.External.FinancialCore.GRPC.Timeout = time.Second
	cfg.External.FinancialCore.GRPC.ConnectionTimeout = 10 * time.Second
	requireProductionIdentityAndNotification(cfg)
	requireProductionMerchant(cfg)
	requireProductionPaymentLinkResolveRateLimit(cfg)
}

func TestErrorReportingValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		config  ErrorReporting
		wantErr string
	}{
		{
			name:   "empty provider defaults to noop",
			config: ErrorReporting{},
		},
		{
			name:   "explicit noop",
			config: ErrorReporting{Provider: adaptererrorreporting.NoopProvider},
		},
		{
			name: "sentry requires dsn",
			config: ErrorReporting{
				Provider: adaptererrorreporting.SentryProvider,
				Sentry:   SentryErrorReporting{SampleRate: 1},
			},
			wantErr: "sentry.dsn",
		},
		{
			name: "sentry requires positive sample rate",
			config: ErrorReporting{
				Provider: adaptererrorreporting.SentryProvider,
				Sentry:   SentryErrorReporting{DSN: "https://public@example.invalid/1"},
			},
			wantErr: "sample_rate",
		},
		{
			name: "sentry accepts valid configuration",
			config: ErrorReporting{
				Provider: adaptererrorreporting.SentryProvider,
				Sentry: SentryErrorReporting{
					DSN:        "https://public@example.invalid/1",
					SampleRate: 1,
				},
			},
		},
		{
			name:    "unknown provider rejected",
			config:  ErrorReporting{Provider: "unknown"},
			wantErr: "unsupported value",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.config.validate()
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}

			require.Error(t, err)
			require.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestValidateHTTPSURL(t *testing.T) {
	t.Parallel()

	require.NoError(t, validateHTTPSURL("external.financial_core.payment_return_url", "https://bnpl.example/return"))

	err := validateHTTPSURL("external.financial_core.payment_return_url", "http://bnpl.example/return")
	require.Error(t, err)
	require.Contains(t, err.Error(), "HTTPS")
}

func TestConfig_Validate_ProductionRequiresIssuanceScrub(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.Runtime.Environment = "production"
	cfg.External.FinancialCore.Provider = string(checkoutpaymentext.GRPCProvider)
	cfg.External.FinancialCore.GRPC.Address = "127.0.0.1:50052"
	cfg.External.FinancialCore.GRPC.Timeout = time.Second
	cfg.External.FinancialCore.GRPC.ConnectionTimeout = 10 * time.Second
	requireProductionIdentityAndNotification(cfg)
	cfg.External.CreditAssessment.Provider = string(creditassessmentext.CreditBureauProvider)
	cfg.Infrastructure.Logger.Provider = log.SlogProvider
	cfg.Infrastructure.Messaging = Messaging{
		Provider: messaging.KafkaProvider,
		Kafka: Kafka{
			Brokers:  []string{"localhost:9092"},
			ClientID: "bnpl",
			GroupID:  "bnpl",
			Topics: Topics{
				PaymentResults:                                   "payment.results",
				AuditEvents:                                      "audit.events",
				PaymentApplicationResults:                        "payment.application.results",
				InstallmentPaymentRequests:                       "installment.payment.requests",
				InstallmentPaymentReconciliationRequests:         "installment.payment.reconciliation.requests",
				InstallmentPaymentReconciliationResults:          "installment.payment.reconciliation.results",
				InstallmentPaymentReconciliationAcknowledgements: "installment.payment.reconciliation.acknowledgements",
				NotificationSMSRequests:                          "notification.sms.requests",
				NotificationCommands:                             "notification.commands.v1",
			},
		},
	}
	cfg.Infrastructure.Task = enabledSagaExecutorTask(taskadapter.InProcessProvider)
	cfg.Infrastructure.CircuitBreaker.Provider = circuitbreaker.GoBreakerProvider
	requireProductionMerchant(cfg)
	requireProductionPaymentLinkResolveRateLimit(cfg)
	require.NoError(t, cfg.Validate())

	cfg.Infrastructure.Task.Scheduled.MerchantTerminalIssuanceScrub.Enabled = false
	err := cfg.Validate()
	require.Error(t, err)
	require.Contains(t, err.Error(), "merchant_terminal_issuance_scrub.enabled must be true in production")
}

func TestConfig_Validate_DevelopmentAllowsDisabledIssuanceScrub(t *testing.T) {
	t.Parallel()
	skipIfProductionBinary(t)

	cfg := validConfig()
	cfg.Runtime.Environment = "development"
	cfg.Infrastructure.Task.Scheduled.MerchantTerminalIssuanceScrub.Enabled = false
	require.NoError(t, cfg.Validate())
}

func TestConfig_Validate_ProductionNoopGuards(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.Runtime.Environment = "production"
	cfg.External.FinancialCore.Provider = string(checkoutpaymentext.GRPCProvider)
	cfg.External.FinancialCore.GRPC.Address = "127.0.0.1:50052"
	cfg.External.FinancialCore.GRPC.Timeout = time.Second
	cfg.External.FinancialCore.GRPC.ConnectionTimeout = 10 * time.Second
	requireProductionIdentityAndNotification(cfg)
	cfg.External.CreditAssessment.Provider = string(creditassessmentext.CreditBureauProvider)
	cfg.Infrastructure.Logger.Provider = log.SlogProvider
	cfg.Infrastructure.Messaging = Messaging{
		Provider: messaging.KafkaProvider,
		Kafka: Kafka{
			Brokers:  []string{"localhost:9092"},
			ClientID: "bnpl",
			GroupID:  "bnpl",
			Topics: Topics{
				PaymentResults:                                   "payment.results",
				AuditEvents:                                      "audit.events",
				PaymentApplicationResults:                        "payment.application.results",
				InstallmentPaymentRequests:                       "installment.payment.requests",
				InstallmentPaymentReconciliationRequests:         "installment.payment.reconciliation.requests",
				InstallmentPaymentReconciliationResults:          "installment.payment.reconciliation.results",
				InstallmentPaymentReconciliationAcknowledgements: "installment.payment.reconciliation.acknowledgements",
				NotificationSMSRequests:                          "notification.sms.requests",
				NotificationCommands:                             "notification.commands.v1",
			},
		},
	}
	cfg.Infrastructure.Task = enabledSagaExecutorTask(taskadapter.InProcessProvider)
	cfg.Infrastructure.CircuitBreaker.Provider = circuitbreaker.GoBreakerProvider
	requireProductionMerchant(cfg)
	requireProductionPaymentLinkResolveRateLimit(cfg)

	require.NoError(t, cfg.Validate())

	cfg.Infrastructure.Messaging.Provider = messaging.NoopProvider
	err := cfg.Validate()
	require.Error(t, err)
	require.Contains(t, err.Error(), `messaging provider "noop" is not allowed in production`)

	cfg.Infrastructure.Messaging.Provider = messaging.KafkaProvider
	cfg.Infrastructure.Messaging.Kafka = Kafka{
		Brokers:  []string{"localhost:9092"},
		ClientID: "bnpl",
		GroupID:  "bnpl",
		Topics: Topics{
			PaymentResults:                                   "payment.results",
			AuditEvents:                                      "audit.events",
			PaymentApplicationResults:                        "payment.application.results",
			InstallmentPaymentRequests:                       "installment.payment.requests",
			InstallmentPaymentReconciliationRequests:         "installment.payment.reconciliation.requests",
			InstallmentPaymentReconciliationResults:          "installment.payment.reconciliation.results",
			InstallmentPaymentReconciliationAcknowledgements: "installment.payment.reconciliation.acknowledgements",
			NotificationSMSRequests:                          "notification.sms.requests",
			NotificationCommands:                             "notification.commands.v1",
		},
	}
	cfg.Infrastructure.Task.Provider = taskadapter.NoopProvider
	err = cfg.Validate()
	require.Error(t, err)
	require.Contains(t, err.Error(), `task provider "noop" is not allowed in production`)
}

func TestConfig_validatePaymentLinkResolveRateLimit_RequiresEnabledRedisInProduction(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.Infrastructure.Cache.Provider = adaptercache.RedisProvider
	cfg.Infrastructure.Cache.Redis.Addr = "127.0.0.1:6379"
	cfg.Usecases.MerchantPaymentLink.ResolveRateLimit = MerchantPaymentLinkResolveRateLimit{
		Enabled:           false,
		RequestsPerWindow: 60,
		Window:            time.Minute,
	}

	err := cfg.validatePaymentLinkResolveRateLimit(model.ProductionRuntimeEnvironment)
	require.Error(t, err)
	require.Contains(t, err.Error(), "resolve_rate_limit.enabled must be true")

	err = cfg.validatePaymentLinkResolveRateLimit(model.DevelopmentRuntimeEnvironment)
	if buildprofile.IsProduction() {
		require.ErrorContains(t, err, "resolve_rate_limit.enabled must be true")
	} else {
		require.NoError(t, err)
	}

	cfg.Usecases.MerchantPaymentLink.ResolveRateLimit.Enabled = true
	cfg.Infrastructure.Cache.Provider = adaptercache.NoopProvider

	err = cfg.validatePaymentLinkResolveRateLimit(model.ProductionRuntimeEnvironment)
	require.Error(t, err)
	require.Contains(t, err.Error(), "noop")

	cfg.Infrastructure.Cache.Provider = adaptercache.RedisProvider

	err = cfg.validatePaymentLinkResolveRateLimit(model.ProductionRuntimeEnvironment)
	require.ErrorContains(t, err, "resolve_rate_limit.client_enabled must be true")

	cfg.Usecases.MerchantPaymentLink.ResolveRateLimit.ClientEnabled = true
	require.NoError(t, cfg.validatePaymentLinkResolveRateLimit(model.ProductionRuntimeEnvironment))
}

func TestConfig_Validate_PaymentReturnURLRequired(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.External.FinancialCore.PaymentReturnURL = ""

	err := cfg.Validate()
	require.Error(t, err)
	require.Contains(t, err.Error(), "external.financial_core.payment_return_url")
}

func TestConfig_Validate_SwaggerConfigurableInBothProfiles(t *testing.T) {
	t.Parallel()

	for _, environment := range []string{"development", "production"} {
		for _, enabled := range []bool{false, true} {
			cfg := validConfig()
			cfg.Gin.Swagger.Enabled = enabled
			require.NoError(t, cfg.Gin.validate(environment))
		}
	}
}

func TestConfig_Validate_ProductionCircuitBreakerNoopForbidden(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.Runtime.Environment = "production"
	cfg.Infrastructure.Logger.Provider = log.SlogProvider
	cfg.Infrastructure.Messaging.Provider = messaging.KafkaProvider
	cfg.Infrastructure.Messaging.Kafka = Kafka{
		Brokers: []string{"localhost:9092"}, ClientID: "bnpl", GroupID: "bnpl",
		Topics: Topics{
			PaymentResults: "payment.results", AuditEvents: "audit.events",
			PaymentApplicationResults:                        "payment.application.results",
			InstallmentPaymentRequests:                       "installment.payment.requests",
			InstallmentPaymentReconciliationRequests:         "installment.payment.reconciliation.requests",
			InstallmentPaymentReconciliationResults:          "installment.payment.reconciliation.results",
			InstallmentPaymentReconciliationAcknowledgements: "installment.payment.reconciliation.acknowledgements",
			NotificationSMSRequests:                          "notification.sms.requests",
			NotificationCommands:                             "notification.commands.v1",
		},
	}
	cfg.Infrastructure.Task = enabledSagaExecutorTask(taskadapter.InProcessProvider)
	cfg.External.CreditAssessment.Provider = string(creditassessmentext.CreditBureauProvider)
	cfg.External.FinancialCore.Provider = string(checkoutpaymentext.GRPCProvider)
	cfg.External.FinancialCore.GRPC.Address = "127.0.0.1:50052"
	cfg.External.FinancialCore.GRPC.Timeout = time.Second
	cfg.External.FinancialCore.GRPC.ConnectionTimeout = 10 * time.Second
	requireProductionIdentityAndNotification(cfg)
	cfg.Infrastructure.CircuitBreaker.Provider = circuitbreaker.NoopProvider

	err := cfg.Validate()
	require.Error(t, err)
	require.Contains(t, err.Error(), `circuit breaker provider "noop" is not allowed in production`)
}

func TestConfig_Validate_ProductionHTTPClientNoopForbidden(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.Runtime.Environment = "production"
	cfg.Infrastructure.Logger.Provider = log.SlogProvider
	cfg.Infrastructure.HTTPClient.Provider = adapterhttpclient.NoopProvider

	err := cfg.Validate()
	require.Error(t, err)
	require.Contains(t, err.Error(), `http client provider "noop" is not allowed in production`)
}

func TestExternalNotificationValidate(t *testing.T) {
	t.Parallel()

	t.Run("unsupported provider", func(t *testing.T) {
		t.Parallel()

		err := ExternalNotification{Provider: "unknown"}.validate(model.DevelopmentRuntimeEnvironment)
		require.Error(t, err)
		require.Contains(t, err.Error(), "unsupported value")
	})

	t.Run("grpc requires address", func(t *testing.T) {
		t.Parallel()

		err := ExternalNotification{
			Provider: string(notificationext.GRPCProvider),
			GRPC:     ExternalNotificationGRPC{Timeout: time.Second},
		}.validate(model.DevelopmentRuntimeEnvironment)
		require.Error(t, err)
		require.Contains(t, err.Error(), "external.notification.grpc.address")
	})

	t.Run("grpc requires positive timeout", func(t *testing.T) {
		t.Parallel()

		err := ExternalNotification{
			Provider: string(notificationext.GRPCProvider),
			GRPC: ExternalNotificationGRPC{
				Address: "127.0.0.1:50054",
			},
		}.validate(model.DevelopmentRuntimeEnvironment)
		require.Error(t, err)
		require.Contains(t, err.Error(), "external.notification.grpc.timeout")
	})

	t.Run("grpc requires positive connection_timeout", func(t *testing.T) {
		t.Parallel()

		err := ExternalNotification{
			Provider: string(notificationext.GRPCProvider),
			GRPC: ExternalNotificationGRPC{
				Address: "127.0.0.1:50054",
				Timeout: time.Second,
			},
		}.validate(model.DevelopmentRuntimeEnvironment)
		require.Error(t, err)
		require.Contains(t, err.Error(), "external.notification.grpc.connection_timeout")
	})

	t.Run("noop forbidden in production", func(t *testing.T) {
		t.Parallel()

		err := ExternalNotification{
			Provider: string(notificationext.NoopProvider),
		}.validate(model.ProductionRuntimeEnvironment)
		require.Error(t, err)
		require.Contains(t, err.Error(), `provider "noop" is not allowed in production`)
	})

	t.Run("insecure forbidden in production", func(t *testing.T) {
		t.Parallel()

		err := ExternalNotification{
			Provider: string(notificationext.GRPCProvider),
			GRPC: ExternalNotificationGRPC{
				Address:           "127.0.0.1:50054",
				Timeout:           time.Second,
				ConnectionTimeout: 10 * time.Second,
				Insecure:          true,
			},
		}.validate(model.ProductionRuntimeEnvironment)
		require.Error(t, err)
		require.Contains(t, err.Error(), "external.notification.grpc.insecure must be false in production")
	})
}

func TestHTTPClientValidate_StandardRequiresPositiveCapacityAndTimeouts(t *testing.T) {
	t.Parallel()

	httpClient := validHTTPClient()
	httpClient.Standard.MaxInFlight = 0

	err := httpClient.validate(model.DevelopmentRuntimeEnvironment)
	require.Error(t, err)
	require.Contains(t, err.Error(), "max_in_flight")

	httpClient = validHTTPClient()
	httpClient.Standard.QueueWaitTimeout = 0
	err = httpClient.validate(model.DevelopmentRuntimeEnvironment)
	require.Error(t, err)
	require.Contains(t, err.Error(), "queue_wait_timeout")
}

func TestConfig_Validate_ProductionFinancialCoreInsecureGRPCForbidden(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.Runtime.Environment = "production"
	cfg.Infrastructure.Logger.Provider = log.SlogProvider
	cfg.Infrastructure.Messaging = Messaging{
		Provider: messaging.KafkaProvider,
		Kafka: Kafka{
			Brokers: []string{"localhost:9092"}, ClientID: "bnpl", GroupID: "bnpl",
			Topics: Topics{
				PaymentResults: "payment.results", AuditEvents: "audit.events",
				PaymentApplicationResults:                        "payment.application.results",
				InstallmentPaymentRequests:                       "installment.payment.requests",
				InstallmentPaymentReconciliationRequests:         "installment.payment.reconciliation.requests",
				InstallmentPaymentReconciliationResults:          "installment.payment.reconciliation.results",
				InstallmentPaymentReconciliationAcknowledgements: "installment.payment.reconciliation.acknowledgements",
				NotificationSMSRequests:                          "notification.sms.requests",
				NotificationCommands:                             "notification.commands.v1",
			},
		},
	}
	cfg.Infrastructure.Task = enabledSagaExecutorTask(taskadapter.InProcessProvider)
	cfg.Infrastructure.CircuitBreaker.Provider = circuitbreaker.GoBreakerProvider
	cfg.External.CreditAssessment.Provider = string(creditassessmentext.CreditBureauProvider)
	cfg.External.FinancialCore.Provider = string(checkoutpaymentext.GRPCProvider)
	cfg.External.FinancialCore.GRPC.Address = "financial-core:50052"
	cfg.External.FinancialCore.GRPC.Timeout = time.Second
	cfg.External.FinancialCore.GRPC.ConnectionTimeout = 10 * time.Second
	cfg.External.FinancialCore.GRPC.Insecure = true

	err := cfg.Validate()
	require.Error(t, err)
	require.Contains(t, err.Error(), "external.financial_core.grpc.insecure must be false in production")
}

func TestConfig_Validate_ProductionDatabaseQueryLoggingForbidden(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.Runtime.Environment = "production"
	cfg.Database.QueryLogging = QueryLogging{
		Enabled:          true,
		IncludeArguments: true,
	}

	err := cfg.Validate()
	require.Error(t, err)
	require.Contains(t, err.Error(), "database.query_logging.enabled must be false in production")
}

func TestConfig_Validate_DatabaseQueryLoggingRequiresRealLogger(t *testing.T) {
	t.Parallel()
	skipIfProductionBinary(t)

	cfg := validConfig()
	cfg.Database.QueryLogging.Enabled = true
	cfg.Infrastructure.Logger.Provider = log.NoopProvider

	err := cfg.Validate()
	require.Error(t, err)
	require.Contains(t, err.Error(), "database.query_logging.enabled requires a non-noop infrastructure logger")

	cfg.Infrastructure.Logger.Provider = log.SlogProvider
	require.NoError(t, cfg.Validate())
}

func TestConfig_Validate_KafkaNewestInitialOffsetForbiddenInProduction(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.Runtime.Environment = "production"
	cfg.Infrastructure.Logger.Provider = log.SlogProvider
	cfg.Infrastructure.Messaging = Messaging{
		Provider: messaging.KafkaProvider,
		Kafka: Kafka{
			Brokers:  []string{"localhost:9092"},
			ClientID: "bnpl",
			GroupID:  "bnpl",
			Topics: Topics{
				PaymentResults:                                   "payment.results",
				AuditEvents:                                      "audit.events",
				PaymentApplicationResults:                        "payment.application.results",
				InstallmentPaymentRequests:                       "installment.payment.requests",
				InstallmentPaymentReconciliationRequests:         "installment.payment.reconciliation.requests",
				InstallmentPaymentReconciliationResults:          "installment.payment.reconciliation.results",
				InstallmentPaymentReconciliationAcknowledgements: "installment.payment.reconciliation.acknowledgements",
				NotificationSMSRequests:                          "notification.sms.requests",
				NotificationCommands:                             "notification.commands.v1",
			},
			Consumer: Consumer{
				InitialOffset:            "newest",
				AllowNewestInitialOffset: true,
			},
		},
	}
	cfg.Infrastructure.Task = enabledSagaExecutorTask(taskadapter.InProcessProvider)
	cfg.Infrastructure.CircuitBreaker.Provider = circuitbreaker.GoBreakerProvider
	cfg.External.CreditAssessment.Provider = string(creditassessmentext.CreditBureauProvider)
	cfg.External.FinancialCore.Provider = string(checkoutpaymentext.GRPCProvider)
	cfg.External.FinancialCore.GRPC.Address = "financial-core:50052"
	cfg.External.FinancialCore.GRPC.Timeout = time.Second
	cfg.External.FinancialCore.GRPC.ConnectionTimeout = 10 * time.Second

	err := cfg.Validate()
	require.Error(t, err)
	require.Contains(t, err.Error(), "initial_offset newest is not allowed in production")
}

func TestConfig_Validate_KafkaNewestInitialOffsetRequiresExplicitAllow(t *testing.T) {
	t.Parallel()
	skipIfProductionBinary(t)

	cfg := validConfig()
	cfg.Infrastructure.Messaging = Messaging{
		Provider: messaging.KafkaProvider,
		Kafka: Kafka{
			Brokers:  []string{"localhost:9092"},
			ClientID: "bnpl",
			GroupID:  "bnpl",
			Topics: Topics{
				PaymentResults:                                   "payment.results",
				AuditEvents:                                      "audit.events",
				PaymentApplicationResults:                        "payment.application.results",
				InstallmentPaymentRequests:                       "installment.payment.requests",
				InstallmentPaymentReconciliationRequests:         "installment.payment.reconciliation.requests",
				InstallmentPaymentReconciliationResults:          "installment.payment.reconciliation.results",
				InstallmentPaymentReconciliationAcknowledgements: "installment.payment.reconciliation.acknowledgements",
				NotificationSMSRequests:                          "notification.sms.requests",
				NotificationCommands:                             "notification.commands.v1",
			},
			Consumer: Consumer{InitialOffset: "newest"},
		},
	}

	err := cfg.Validate()
	require.Error(t, err)
	require.Contains(t, err.Error(), "allow_newest_initial_offset=true")

	cfg.Infrastructure.Messaging.Kafka.Consumer.AllowNewestInitialOffset = true
	require.NoError(t, cfg.Validate())
}

func TestTaskValidate_TemporalRequiresConnectionAndActivityTimeout(t *testing.T) {
	t.Parallel()

	taskCfg := enabledSagaExecutorTask(taskadapter.TemporalProvider)

	err := taskCfg.validate(model.DevelopmentRuntimeEnvironment)
	require.Error(t, err)
	require.Contains(t, err.Error(), "infrastructure.task.temporal.address")

	taskCfg.Temporal = Temporal{
		Address:                     "127.0.0.1:7233",
		Namespace:                   "default",
		TaskQueue:                   "bnpl",
		ActivityStartToCloseTimeout: time.Hour,
	}
	require.NoError(t, taskCfg.validate(model.DevelopmentRuntimeEnvironment))
}

func TestTaskValidate_CompositeRequiresExecutionForEnabledTasks(t *testing.T) {
	t.Parallel()

	taskCfg := enabledSagaExecutorTask(taskadapter.CompositeProvider)
	taskCfg.Temporal = Temporal{
		Address:                     "127.0.0.1:7233",
		Namespace:                   "default",
		TaskQueue:                   "bnpl",
		ActivityStartToCloseTimeout: time.Hour,
	}

	err := taskCfg.validate(model.DevelopmentRuntimeEnvironment)
	require.Error(t, err)
	require.Contains(t, err.Error(), ".execution")
	require.Contains(t, err.Error(), "value is required when provider=composite")

	taskCfg.Scheduled.SagaExecutor.Execution = coretask.ExecutionModeTemporal
	taskCfg.Scheduled.PaymentAttemptReconciliation.Execution = coretask.ExecutionModeTemporal
	taskCfg.Scheduled.ContractPaymentPendingExpiry.Execution = coretask.ExecutionModeTemporal
	taskCfg.Scheduled.MerchantTerminalIssuanceScrub.Execution = coretask.ExecutionModeTemporal
	taskCfg.Scheduled.CollectionsAssessment.Execution = coretask.ExecutionModeTemporal
	taskCfg.Scheduled.RepaymentReminderDispatch.Execution = coretask.ExecutionModeTemporal
	require.NoError(t, taskCfg.validate(model.DevelopmentRuntimeEnvironment))
}

func TestTaskValidate_StandaloneProviderRejectsExecutionRouting(t *testing.T) {
	t.Parallel()

	taskCfg := enabledSagaExecutorTask(taskadapter.InProcessProvider)
	taskCfg.Scheduled.SagaExecutor.Execution = coretask.ExecutionModeInProcess

	err := taskCfg.validate(model.DevelopmentRuntimeEnvironment)
	require.Error(t, err)
	require.Contains(t, err.Error(), "must be empty when provider=inprocess")
}

func TestRendererValidate(t *testing.T) {
	t.Parallel()

	dev := model.DevelopmentRuntimeEnvironment
	prod := model.ProductionRuntimeEnvironment

	devErr := (Renderer{Provider: adapterpdf.NoopProvider}).validate(dev)
	if buildprofile.IsProduction() {
		require.ErrorContains(t, devErr, "not allowed in production")
	} else {
		require.NoError(t, devErr)
	}

	require.Error(t, (Renderer{Provider: adapterpdf.NoopProvider}).validate(prod))
	require.Error(t, (Renderer{}).validate(dev))
	require.Error(t, (Renderer{Provider: "unknown"}).validate(dev))

	require.Error(t, (Renderer{Provider: adapterpdf.GotenbergProvider}).validate(dev))
	require.Error(t, (Renderer{
		Provider:  adapterpdf.GotenbergProvider,
		Gotenberg: RendererGotenberg{BaseURL: "gotenberg:3000"},
	}).validate(dev))
	require.Error(t, (Renderer{
		Provider:  adapterpdf.GotenbergProvider,
		Gotenberg: RendererGotenberg{BaseURL: "http://gotenberg:3000/forms"},
	}).validate(dev))
	require.Error(t, (Renderer{
		Provider: adapterpdf.GotenbergProvider,
		Gotenberg: RendererGotenberg{
			BaseURL: "http://gotenberg:3000",
			Timeout: -time.Second,
		},
	}).validate(dev))
	require.NoError(t, (Renderer{
		Provider:  adapterpdf.GotenbergProvider,
		Gotenberg: RendererGotenberg{BaseURL: "http://gotenberg:3000"},
	}).validate(dev))
	require.NoError(t, (Renderer{
		Provider:  adapterpdf.GotenbergProvider,
		Gotenberg: RendererGotenberg{BaseURL: "https://gotenberg.internal:3000/"},
	}).validate(prod))
}

func TestMerchantPaymentLinkResolveRateLimit_ClientProofMustBeRendered(t *testing.T) {
	t.Parallel()

	cfg := MerchantPaymentLinkResolveRateLimit{
		Enabled:                 true,
		RequestsPerWindow:       60,
		Window:                  time.Minute,
		ClientEnabled:           true,
		ClientRequestsPerWindow: 120,
		ClientWindow:            time.Minute,
	}

	for _, proof := range []string{"", "  ", "__REQUIRED_PAYMENT_LINK_RESOLVE_PROXY_PROOF__"} {
		cfg.TrustedProxyProof = model.NewSecret(proof)
		require.ErrorContains(t, cfg.validate(), "a rendered secret is required")
	}

	cfg.TrustedProxyProof = model.NewSecret("synthetic-local-gateway-proof")
	require.NoError(t, cfg.validate())
}
