package config

import (
	"encoding/base64"
	"fmt"
	"net/netip"
	"strings"

	checkoutpayment "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/checkoutpayment"
	notification "github.com/parstis/bnpl-backend/pkg/adapter/external/services/notification"
	adaptermessaging "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// DevelopmentControl configures the optional loopback-only fake control plane.
type DevelopmentControl struct {
	// Enabled opts in. A missing section or false value binds no listener.
	Enabled bool `yaml:"enabled"`

	// ListenAddress is a literal loopback IP and nonzero TCP port.
	ListenAddress string `yaml:"listen_address"`

	// Token holds a 32-byte random secret encoded as unpadded base64url.
	Token model.Secret `yaml:"token"`
}

// DevelopmentControlSettings validates the opt-in surface independently of
// Config.Load, including on callers that construct configuration directly.
func (c *Config) DevelopmentControlSettings() (DevelopmentControl, error) {
	const op = "config.Config.DevelopmentControlSettings"

	settings := c.Runtime.DevelopmentControl
	if !settings.Enabled {
		return settings, nil
	}

	err := c.requireFakeRuntime()
	if err != nil {
		return DevelopmentControl{}, fmt.Errorf("%s: %w", op, err)
	}

	addr, err := netip.ParseAddrPort(settings.ListenAddress)
	if err != nil || !addr.Addr().IsLoopback() || addr.Addr().Zone() != "" || addr.Port() == 0 {
		return DevelopmentControl{}, fmt.Errorf("%s: a literal loopback address with a nonzero port is required", op)
	}

	encoded := settings.Token.Reveal()
	secret, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil || len(secret) != 32 || base64.RawURLEncoding.EncodeToString(secret) != encoded {
		return DevelopmentControl{}, fmt.Errorf("%s: a 32-byte random base64url token is required", op)
	}

	if c.External.FinancialCore.Provider != string(checkoutpayment.FakeProvider) ||
		c.External.Notification.Provider != string(notification.FakeProvider) {
		return DevelopmentControl{}, fmt.Errorf("%s: fake Financial Core and fake Notification providers are required", op)
	}

	if c.Infrastructure.Messaging.Provider != adaptermessaging.KafkaProvider ||
		strings.TrimSpace(c.PaymentResultsTopic()) == "" {
		return DevelopmentControl{}, fmt.Errorf("%s: Kafka and a configured payment results topic are required", op)
	}

	settings.ListenAddress = addr.String()

	return settings, nil
}

// PaymentBaseURL is the sole origin used by fake links while control is enabled.
func (s DevelopmentControl) PaymentBaseURL() string {
	return "http://" + s.ListenAddress + "/fake-payment"
}
