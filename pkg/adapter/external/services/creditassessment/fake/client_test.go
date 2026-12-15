//go:build development

package fake_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/external/services/creditassessment/fake"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/creditassessment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestFakeServesDistinctCreditScenarios(t *testing.T) {
	t.Parallel()

	client, now := newClient(t)

	success, err := client.FetchSignals(t.Context(), request(t, "11111111-1111-4111-8111-111111111111"))
	require.NoError(t, err)
	require.Equal(t, "fake", success.Provider)
	require.NotNil(t, success.ProviderReferenceID)
	require.Equal(t, "synthetic-preview-1", *success.ProviderReferenceID)
	require.Equal(t, now.Add(-15*time.Minute), success.FetchedAt)
	require.Equal(t, now.Add(45*time.Minute), success.ExpiresAt)
	require.Len(t, success.Signals, 1)
	require.Equal(t, "test_income_band", success.Signals[0].Code)
	require.Equal(t, "medium", success.Signals[0].Value)
	require.Equal(t, "synthetic-preview", success.Signals[0].Source)
	require.NotNil(t, success.Signals[0].ObservedAt)
	require.Equal(t, now.Add(-35*time.Minute), *success.Signals[0].ObservedAt)
	require.NotNil(t, success.Signals[0].ExpiresAt)
	require.Equal(t, now.Add(25*time.Minute), *success.Signals[0].ExpiresAt)

	empty, err := client.FetchSignals(t.Context(), request(t, "22222222-2222-4222-8222-222222222222"))
	require.NoError(t, err)
	require.Equal(t, now, empty.FetchedAt)
	require.Equal(t, now.Add(time.Hour), empty.ExpiresAt)
	require.NotNil(t, empty.Signals)
	require.Empty(t, empty.Signals)

	expired, err := client.FetchSignals(t.Context(), request(t, "33333333-3333-4333-8333-333333333333"))
	require.NoError(t, err)
	require.Equal(t, now.Add(-2*time.Hour), expired.FetchedAt)
	require.Equal(t, now.Add(-time.Hour), expired.ExpiresAt)
	require.Len(t, expired.Signals, 1)
	require.Equal(t, "low", expired.Signals[0].Value)
	require.NotNil(t, expired.Signals[0].ExpiresAt)
	require.Equal(t, now.Add(-time.Hour), *expired.Signals[0].ExpiresAt)
}

func TestFakeDistinguishesLookupAndTransportFailures(t *testing.T) {
	t.Parallel()

	client, _ := newClient(t)

	_, err := client.FetchSignals(t.Context(), request(t, "44444444-4444-4444-8444-444444444444"))
	require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable))
	require.NotErrorIs(t, err, context.DeadlineExceeded)

	_, err = client.FetchSignals(t.Context(), request(t, "55555555-5555-4555-8555-555555555555"))
	require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable))
	require.ErrorIs(t, err, context.DeadlineExceeded)

	_, err = client.FetchSignals(t.Context(), request(t, "66666666-6666-4666-8666-666666666666"))
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound))

	input := request(t, "11111111-1111-4111-8111-111111111111")
	input.Jurisdiction = "XX"
	_, err = client.FetchSignals(t.Context(), input)
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument))

	input.ExternalCustomerID = model.ExternalCustomerID{}
	input.Jurisdiction = model.IRJurisdiction
	_, err = client.FetchSignals(t.Context(), input)
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument))

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = client.FetchSignals(ctx, request(t, "11111111-1111-4111-8111-111111111111"))
	require.ErrorIs(t, err, context.Canceled)
}

func TestFakeRejectsInvalidFixtureData(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile(filepath.Join("testdata", "customers.yaml"))
	require.NoError(t, err)
	original := string(raw)
	successID := "11111111-1111-4111-8111-111111111111"
	clock := adapterclock.NewFixed(time.Date(2026, 12, 4, 17, 0, 0, 0, time.UTC), nil)

	_, err = fake.New(filepath.Join("testdata", "customers.yaml"), nil)
	require.ErrorContains(t, err, "clock is required")

	for _, tc := range []struct {
		name, data, message string
	}{
		{
			"invalid customer id",
			strings.Replace(original, successID, "private-invalid-value", 1),
			"invalid fixture document",
		},
		{
			"nil customer id",
			strings.Replace(original, successID, "00000000-0000-0000-0000-000000000000", 1),
			"external customer and supported jurisdiction are required",
		},
		{
			"unknown outcome",
			strings.Replace(original, "outcome: success", "outcome: private-invalid-value", 1),
			"invalid outcome",
		},
		{
			"invalid jurisdiction",
			strings.Replace(original, "jurisdiction: IR", "jurisdiction: XX", 1),
			"supported jurisdiction",
		},
		{
			"duplicate customer",
			strings.Replace(original, "22222222-2222-4222-8222-222222222222", successID, 1),
			"duplicates an external customer id",
		},
		{
			"missing signal field",
			strings.Replace(original, "value: medium", "value:", 1),
			"requires code, value and source",
		},
		{
			"signal expiry in past relative to fetch",
			strings.Replace(original, "expires_after: 40m", "expires_after: -1s", 1),
			"offsets must be nonnegative",
		},
		{
			"fresh result is stale",
			strings.Replace(original, "ttl: 1h", "ttl: 14m", 1),
			"a fresh snapshot requires",
		},
		{
			"expired result is fresh",
			strings.Replace(original, "fetched_ago: 2h", "fetched_ago: 5m", 1),
			"an expired snapshot requires",
		},
		{
			"error outcome with snapshot",
			strings.Replace(original, "outcome: success", "outcome: timeout", 1),
			"error outcomes cannot define snapshot data",
		},
		{
			"unknown decision fields",
			strings.Replace(original, "ttl: 1h", "ttl: 1h\n    approved_credit: 100", 1),
			"invalid fixture document",
		},
		{
			"empty customer list",
			"customers: []",
			"customers must contain at least one entry",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			filename := filepath.Join(t.TempDir(), "customers.yaml")
			err := os.WriteFile(filename, []byte(tc.data), 0o600)
			require.NoError(t, err)

			_, err = fake.New(filename, clock)
			require.ErrorContains(t, err, tc.message)
			require.NotContains(t, err.Error(), "private-invalid-value")
		})
	}
}

func TestFakeConcurrentResponsesCannotMutateSharedFixture(t *testing.T) {
	t.Parallel()

	client, now := newClient(t)
	input := request(t, "11111111-1111-4111-8111-111111111111")

	for i := range 12 {
		t.Run("reader", func(t *testing.T) {
			t.Parallel()

			result, err := client.FetchSignals(t.Context(), input)
			require.NoError(t, err)
			require.Equal(t, "medium", result.Signals[0].Value)
			require.NotNil(t, result.Signals[0].ObservedAt)
			require.Equal(t, now.Add(-35*time.Minute), *result.Signals[0].ObservedAt)
			require.NotNil(t, result.ProviderReferenceID)
			require.Equal(t, "synthetic-preview-1", *result.ProviderReferenceID)

			result.Signals[0].Value = "changed"
			*result.Signals[0].ObservedAt = now.Add(time.Duration(i) * time.Hour)
			*result.ProviderReferenceID = "changed"
		})
	}
}

func newClient(t *testing.T) (*fake.Client, time.Time) {
	t.Helper()

	now := time.Date(2026, 12, 13, 17, 0, 0, 0, time.UTC)
	clock := adapterclock.NewFixed(now, time.FixedZone("Tehran", 3*3600+30*60))
	client, err := fake.New(filepath.Join("testdata", "customers.yaml"), clock)
	require.NoError(t, err)

	return client, now
}

func request(t *testing.T, rawID string) creditassessment.FetchSignalsInput {
	t.Helper()

	id, err := model.ParseExternalCustomerID(rawID)
	require.NoError(t, err)

	return creditassessment.FetchSignalsInput{
		ExternalCustomerID: id,
		Jurisdiction:       model.IRJurisdiction,
		RequestedAt:        time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC),
	}
}
