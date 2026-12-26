package config

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/parstis/bnpl-backend/internal/buildprofile"
	checkoutpaymentext "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/external/contractcancellation"
	"github.com/parstis/bnpl-backend/pkg/core/external/installmentpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ExternalFake selects a startup fixture for a development external provider.
type ExternalFake struct {
	// FixturesFile is relative to the runtime YAML location unless absolute.
	FixturesFile string `yaml:"fixtures_file"`
}

func (f ExternalFake) validate(env model.RuntimeEnvironment) error {
	const op = "config.ExternalFake.validate"

	err := validateFakeRuntime(env)
	if err != nil {
		return err
	}

	if strings.TrimSpace(f.FixturesFile) == "" {
		return fmt.Errorf("%s: fixtures_file is required", op)
	}

	return nil
}

func validateFakeRuntime(env model.RuntimeEnvironment) error {
	const op = "config.validateFakeRuntime"

	if !buildprofile.IsDevelopment() ||
		(env != model.DevelopmentRuntimeEnvironment && env != model.TestRuntimeEnvironment) {
		return fmt.Errorf("%s: fake provider requires a development build and development or test runtime", op)
	}

	return nil
}

func (c *Config) requireFakeRuntime() error {
	env, err := c.Runtime.ParsedEnvironment()
	if err != nil {
		return err
	}

	return validateFakeRuntime(env)
}

func (c *Config) externalFakePath(f ExternalFake) (string, error) {
	const op = "config.Config.externalFakePath"

	env, err := c.Runtime.ParsedEnvironment()
	if err != nil {
		return "", fmt.Errorf("%s: validate runtime: %w", op, err)
	}

	err = f.validate(env)
	if err != nil {
		return "", fmt.Errorf("%s: validate fake configuration: %w", op, err)
	}

	if filepath.IsAbs(f.FixturesFile) {
		return filepath.Clean(f.FixturesFile), nil
	}

	if c.sourceDir == "" {
		return "", fmt.Errorf("%s: direct factories require an absolute fixtures_file", op)
	}

	return filepath.Join(c.sourceDir, f.FixturesFile), nil
}

// FakeSettlementEntitlements validates settlement against recognized fake Financial Core records.
type FakeSettlementEntitlements interface {
	ValidateSettlementEntitlement(merchantID, entitlementID, currency string, amount int64) error
}

// FinancialCoreFakeClient is one simulation shared by the four Financial Core ports.
type FinancialCoreFakeClient interface {
	FakeSettlementEntitlements
	checkoutpayment.Client
	collectionpayment.Client
	contractcancellation.Client
	installmentpayment.Client
}

// NewExternalFinancialCoreFake constructs one simulation for a development app.
// The standard grpc/noop factories never create a second instance.
func (c *Config) NewExternalFinancialCoreFake(clk clock.Clock) (FinancialCoreFakeClient, error) {
	const op = "config.Config.NewExternalFinancialCoreFake"

	if c.External.FinancialCore.Provider != string(checkoutpaymentext.FakeProvider) {
		return nil, fmt.Errorf("%s: fake financial core provider is not selected", op)
	}

	path, err := c.externalFakePath(ExternalFake{FixturesFile: c.External.FinancialCore.Fake.FixturesFile})
	if err != nil {
		return nil, err
	}

	settings, err := c.DevelopmentControlSettings()
	if err != nil {
		return nil, fmt.Errorf("%s: validate development control: %w", op, err)
	}

	fake := c.External.FinancialCore.Fake
	if settings.Enabled {
		fake.PaymentBaseURL = settings.PaymentBaseURL()
	}

	return newFinancialCoreFake(fake, clk, path, c.External.FinancialCore.CheckoutPaymentProviderCode)
}
