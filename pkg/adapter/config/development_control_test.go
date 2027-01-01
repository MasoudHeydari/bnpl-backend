package config

import (
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/internal/buildprofile"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestDevelopmentControlOptInAndProfileGuards(t *testing.T) {
	t.Parallel()

	var disabled Config
	settings, err := disabled.DevelopmentControlSettings()
	require.NoError(t, err)
	require.False(t, settings.Enabled)

	candidate := testDevelopmentControlConfig()
	for _, env := range []string{"production", "staging", "invalid", ""} {
		t.Run(env, func(t *testing.T) {
			cfg := candidate
			cfg.Runtime.Environment = env
			_, err := cfg.DevelopmentControlSettings()
			require.Error(t, err)
		})
	}

	for _, env := range []string{"development", "test"} {
		t.Run(env, func(t *testing.T) {
			cfg := candidate
			cfg.Runtime.Environment = env
			settings, err := cfg.DevelopmentControlSettings()
			if buildprofile.IsProduction() {
				require.Error(t, err)

				return
			}

			require.NoError(t, err)
			require.True(t, settings.Enabled)
			require.Equal(t, "http://127.0.0.1:19081/fake-payment", settings.PaymentBaseURL())
			require.False(t, strings.Contains(settings.Token.String(), candidate.Runtime.DevelopmentControl.Token.Reveal()))
		})
	}
}

func TestDevelopmentControlRejectsUnsafeConfiguration(t *testing.T) {
	t.Parallel()

	if buildprofile.IsProduction() {
		return
	}

	for _, tc := range []struct {
		name   string
		change func(*Config)
	}{
		{"wildcard", func(c *Config) { c.Runtime.DevelopmentControl.ListenAddress = "0.0.0.0:19081" }},
		{"dns alias", func(c *Config) { c.Runtime.DevelopmentControl.ListenAddress = "localhost:19081" }},
		{"unspecified port", func(c *Config) { c.Runtime.DevelopmentControl.ListenAddress = "127.0.0.1:0" }},
		{"weak token", func(c *Config) { c.Runtime.DevelopmentControl.Token = model.NewSecret("short") }},
		{"real Notification", func(c *Config) { c.External.Notification.Provider = "grpc" }},
		{"real Financial Core", func(c *Config) { c.External.FinancialCore.Provider = "grpc" }},
		{"no broker", func(c *Config) { c.Infrastructure.Messaging.Provider = "noop" }},
		{"no configured topic", func(c *Config) { c.Infrastructure.Messaging.Kafka.Topics.PaymentResults = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testDevelopmentControlConfig()
			tc.change(&cfg)
			_, err := cfg.DevelopmentControlSettings()
			require.Error(t, err)
		})
	}
}

func testDevelopmentControlConfig() Config {
	var raw [32]byte
	_, _ = rand.Read(raw[:])

	return Config{
		Runtime: Runtime{
			Environment: "development",
			DevelopmentControl: DevelopmentControl{
				Enabled:       true,
				ListenAddress: "127.0.0.1:19081",
				Token:         model.NewSecret(base64.RawURLEncoding.EncodeToString(raw[:])),
			},
		},
		External: External{
			FinancialCore: ExternalFinancialCore{Provider: "fake"},
			Notification:  ExternalNotification{Provider: "fake"},
		},
		Infrastructure: Infrastructure{
			Messaging: Messaging{
				Provider: "kafka",
				Kafka:    Kafka{Topics: Topics{PaymentResults: "isolated-result-topic"}},
			},
		},
	}
}
