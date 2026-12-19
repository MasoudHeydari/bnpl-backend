package config

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/internal/buildprofile"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/external/identityorg"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
)

func TestFakeFactoryRejectsUnapprovedRuntime(t *testing.T) {
	t.Parallel()

	for _, env := range []string{"production", "staging", "invalid", ""} {
		t.Run(fmt.Sprintf("%q", env), func(t *testing.T) {
			cfg := referenceFakeConfig(t, env)
			_, _, err := cfg.NewExternalCustomerClient(nil, nil)
			require.Error(t, err)
			_, _, err = cfg.NewExternalIdentityOrganizationClient(nil, nil)
			require.Error(t, err)
		})
	}
}

func TestFakeFactoriesRespectBuildProfileAndReturnExactReferences(t *testing.T) {
	t.Parallel()

	for _, env := range []string{"test", "development"} {
		t.Run(env, func(t *testing.T) {
			cfg := referenceFakeConfig(t, env)
			crs, crsCloser, err := cfg.NewExternalCustomerClient(nil, nil)
			if buildprofile.IsProduction() {
				require.Error(t, err)
				_, _, err = cfg.NewExternalIdentityOrganizationClient(nil, nil)
				require.Error(t, err)

				return
			}

			require.NoError(t, err)
			require.Nil(t, crsCloser)
			ctx := trace.WithCorrelationID(context.Background(), "customer-reference-fixture-test")
			active, err := crs.ResolveByMobile(ctx, customer.ResolveByMobileInput{MobileE164: "+12025550101"})
			require.NoError(t, err)
			require.Equal(t, "11111111-1111-4111-8111-111111111111", active.ExternalCustomerID.String())
			require.Equal(t, customer.ActiveStatus, active.Status)
			require.Equal(t, "1000000014", active.NationalCode)

			suspended, err := crs.ResolveByMobile(ctx, customer.ResolveByMobileInput{MobileE164: "+12025550102"})
			require.NoError(t, err)
			require.Equal(t, customer.SuspendedStatus, suspended.Status)
			require.Equal(t, active.NationalCode, suspended.NationalCode)
			require.NotEqual(t, active.ExternalCustomerID, suspended.ExternalCustomerID)

			unknown, err := crs.ResolveByMobile(ctx, customer.ResolveByMobileInput{MobileE164: "+12025550103"})
			require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound))
			require.True(t, unknown.ExternalCustomerID.IsZero())
			unavailable, err := crs.ResolveByMobile(ctx, customer.ResolveByMobileInput{MobileE164: "+12025550104"})
			require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable))
			require.True(t, unavailable.ExternalCustomerID.IsZero())

			org, orgCloser, err := cfg.NewExternalIdentityOrganizationClient(nil, nil)
			require.NoError(t, err)
			require.Nil(t, orgCloser)
			id, err := model.ParseExternalOrganizationID("33333333-3333-4333-8333-333333333333")
			require.NoError(t, err)
			ref, err := org.GetOrganization(ctx, id)
			require.NoError(t, err)
			require.Equal(t, id, ref.ExternalID)
			require.Equal(t, identityorg.StatusActive, ref.Status)
			require.EqualValues(t, 2, ref.AggregateVersion)
			missing, err := model.ParseExternalOrganizationID("44444444-4444-4444-8444-444444444444")
			require.NoError(t, err)
			_, err = org.GetOrganization(ctx, missing)
			require.ErrorIs(t, err, identityorg.ErrNotFound)
		})
	}
}

func TestExternalCustomerFakeRejectsInvalidFixturesWithoutLeakingValues(t *testing.T) {
	t.Parallel()

	if !buildprofile.IsDevelopment() {
		t.Skip("development fixture decoder intentionally not compiled into production")
	}

	cfg := referenceFakeConfig(t, "test")
	raw, err := os.ReadFile(cfg.External.Customer.Fake.FixturesFile)
	require.NoError(t, err)
	fixture := string(raw)
	for _, tc := range []struct {
		name, input string
	}{
		{"duplicate mobile", strings.Replace(fixture, "50102", "50101", 1)},
		{"duplicate id", strings.ReplaceAll(fixture, "22222222-2222-4222-8222-222222222222", "11111111-1111-4111-8111-111111111111")},
		{"invalid UUID", strings.Replace(fixture, "22222222-2222-4222-8222-222222222222", "private-value", 1)},
		{"invalid status", strings.Replace(fixture, "CUSTOMER_STATUS_SUSPENDED", "private-value", 1)},
		{"missing status", strings.Replace(fixture, "              status: CUSTOMER_STATUS_SUSPENDED\n", "", 1)},
		{"unknown key", strings.Replace(fixture, "status: CUSTOMER_STATUS_SUSPENDED", "private-value: CUSTOMER_STATUS_SUSPENDED", 1)},
		{"extra document", fixture + "\n---\n{}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := cfg
			file := filepath.Join(t.TempDir(), "customers.yaml")
			err := os.WriteFile(file, []byte(tc.input), 0o600)
			require.NoError(t, err)
			candidate.External.Customer.Fake.FixturesFile = file

			_, _, err = candidate.NewExternalCustomerClient(nil, nil)
			require.Error(t, err)
			require.NotContains(t, err.Error(), "private-value")
		})
	}
}

func referenceFakeConfig(t *testing.T, env string) Config {
	t.Helper()

	path, err := filepath.Abs("testdata/externalfake")
	require.NoError(t, err)

	return Config{
		Runtime: Runtime{Environment: env},
		External: External{
			Customer: ExternalCustomer{
				Provider: "fake",
				Fake:     ExternalFake{FixturesFile: filepath.Join(path, "customers.yaml")},
			},
			IdentityOrganization: ExternalIdentityOrganization{
				Provider: "fake",
				Fake:     ExternalFake{FixturesFile: filepath.Join(path, "organizations.yaml")},
			},
		},
	}
}

func TestEveryFakeFactoryRejectsDisallowedRuntimeDirectly(t *testing.T) {
	t.Parallel()

	for _, env := range []string{"staging", "production", "x", "development", "test"} {
		if buildprofile.IsDevelopment() && (env == "development" || env == "test") {
			continue
		}

		t.Run(env, func(t *testing.T) {
			cfg := referenceFakeConfig(t, env)
			cfg.External.Merchant.Provider = "fake"
			cfg.External.Merchant.Fake = cfg.External.Customer.Fake
			cfg.External.CreditAssessment.Provider = "fake"
			cfg.External.CreditAssessment.Fake = cfg.External.Customer.Fake
			cfg.External.Notification.Provider = "fake"
			cfg.External.FinancialCore.Provider = "fake"
			cfg.External.FinancialCore.MerchantSettlement.Provider = "fake"

			_, _, err := cfg.NewExternalMerchantClients(nil, nil)
			requireFakeRejection(t, err, env)
			_, err = cfg.NewExternalCreditAssessmentClient(nil, nil)
			requireFakeRejection(t, err, env)
			_, _, err = cfg.NewExternalNotificationClient(nil, nil, nil)
			requireFakeRejection(t, err, env)
			_, err = cfg.NewExternalFinancialCoreFake(nil)
			requireFakeRejection(t, err, env)
			_, _, err = cfg.NewExternalMerchantSettlementClient(nil, nil, nil)
			requireFakeRejection(t, err, env)
		})
	}
}

func requireFakeRejection(t *testing.T, err error, env string) {
	t.Helper()

	require.Error(t, err)
	if env == "x" {
		require.ErrorContains(t, err, "unsupported runtime environment")

		return
	}

	require.ErrorContains(t, err, "fake provider requires a development build")
}

func TestFakePathsResolveFromLoadedConfigurationDirectory(t *testing.T) {
	t.Parallel()

	if !buildprofile.IsDevelopment() {
		t.Skip("fake providers are not available in a production build")
	}

	cfg := referenceFakeConfig(t, "test")
	absolute := cfg.External.Customer.Fake.FixturesFile
	cfg.sourceDir = filepath.Dir(absolute)
	cfg.External.Customer.Fake.FixturesFile = filepath.Base(absolute)

	_, _, err := cfg.NewExternalCustomerClient(nil, nil)
	require.NoError(t, err)

	cfg.sourceDir = ""
	_, _, err = cfg.NewExternalCustomerClient(nil, nil)
	require.ErrorContains(t, err, "absolute fixtures_file")
}
