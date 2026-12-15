//go:build development

package fake

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestMerchantFakeReturnsOnlyOwnedFacts(t *testing.T) {
	t.Parallel()

	c, ids := newTestClient(t)
	ctx := t.Context()
	reference, err := c.GetMerchant(ctx, ids.individual)
	require.NoError(t, err)
	require.Equal(t, ids.individualSubject, reference.ContractingSubjectID)
	require.Equal(t, merchant.OperationalStatusActive, reference.CommercialStatus)
	require.EqualValues(t, 12, reference.AggregateVersion)

	physicalVirtual, err := c.GetOutlet(ctx, ids.individual, ids.firstOutlet)
	require.NoError(t, err)
	require.Equal(t, merchant.VirtualPresenceAttested, physicalVirtual.VirtualPresenceAttestation)
	require.Equal(t, []model.OutletPresence{model.OutletPresencePhysical, model.OutletPresenceVirtual}, physicalVirtual.Presences)
	require.EqualValues(t, 8, physicalVirtual.Versions.OutletAggregateVersion)
	require.Zero(t, physicalVirtual.Versions.MerchantAggregateVersion)
	require.False(t, physicalVirtual.OrderPreparationOnly)

	preparationOnly, err := c.GetOutlet(ctx, ids.individual, ids.secondOutlet)
	require.NoError(t, err)
	require.True(t, preparationOnly.OrderPreparationOnly)
	require.Equal(t, merchant.OperationalStatusSuspended, preparationOnly.Status)

	_, err = c.GetOutlet(ctx, ids.company, ids.firstOutlet)
	require.ErrorIs(t, err, merchant.ErrReferenceNotFound)

	_, err = c.GetMerchant(ctx, model.ExternalMerchantID{})
	require.ErrorIs(t, err, merchant.ErrInvalidRequest)

	missing, err := model.ParseExternalMerchantID("99999999-9999-4999-8999-999999999999")
	require.NoError(t, err)
	_, err = c.GetMerchant(ctx, missing)
	require.ErrorIs(t, err, merchant.ErrReferenceNotFound)
}

func TestMerchantFakePaginationIsStableAndMerchantScoped(t *testing.T) {
	t.Parallel()

	c, ids := newTestClient(t)
	ctx := t.Context()
	first, err := c.ListMerchantOutlets(ctx, ids.individual, 1, "")
	require.NoError(t, err)
	require.Len(t, first.Outlets, 1)
	require.Equal(t, ids.firstOutlet, first.Outlets[0].OutletID)
	require.NotEmpty(t, first.NextPageToken)
	require.Equal(t, first.ObservedAt, first.Outlets[0].ObservedAt)

	second, err := c.ListMerchantOutlets(ctx, ids.individual, 1, first.NextPageToken)
	require.NoError(t, err)
	require.Len(t, second.Outlets, 1)
	require.Equal(t, ids.secondOutlet, second.Outlets[0].OutletID)
	require.Empty(t, second.NextPageToken)

	repeat, err := c.ListMerchantOutlets(ctx, ids.individual, 1, "")
	require.NoError(t, err)
	require.Equal(t, first, repeat)
	all, err := c.ListMerchantOutlets(ctx, ids.individual, 0, "")
	require.NoError(t, err)
	require.Len(t, all.Outlets, 2)
	require.Empty(t, all.NextPageToken)

	none, err := c.ListMerchantOutlets(ctx, ids.company, 1, "")
	require.NoError(t, err)
	require.NotNil(t, none.Outlets)
	require.Empty(t, none.Outlets)

	for _, test := range []struct {
		merchant model.ExternalMerchantID
		size     uint32
		token    string
	}{
		{ids.company, 1, first.NextPageToken},
		{ids.individual, 2, first.NextPageToken},
		{ids.individual, 1, "invalid-token"},
	} {
		_, err := c.ListMerchantOutlets(ctx, test.merchant, test.size, test.token)
		require.ErrorIs(t, err, merchant.ErrInvalidPageToken)
	}

	_, err = c.ListMerchantOutlets(ctx, ids.company, 101, "")
	require.ErrorIs(t, err, merchant.ErrInvalidRequest)
}

func TestMerchantFakeLegalReferenceRequiresExactSubject(t *testing.T) {
	t.Parallel()

	c, ids := newTestClient(t)
	ctx := t.Context()
	individual, err := c.GetMerchantLegalReference(ctx, ids.individual, ids.individualSubject)
	require.NoError(t, err)
	require.Equal(t, ids.individualSubject, individual.ContractingSubjectID)
	require.Nil(t, individual.Company)
	require.NotNil(t, individual.Individual)
	require.Equal(t, "0100000005", individual.Individual.NationalCode)
	require.Equal(t, "synthetic-merchant-evidence-1", individual.EvidenceReference)
	require.NotNil(t, individual.ValidUntil)
	require.True(t, individual.ValidUntil.After(individual.ObservedAt))

	company, err := c.GetMerchantLegalReference(ctx, ids.company, ids.companySubject)
	require.NoError(t, err)
	require.Nil(t, company.Individual)
	require.NotNil(t, company.Company)
	require.Equal(t, "Synthetic Company Legal Name", company.Company.RegisteredName)

	_, err = c.GetMerchantLegalReference(ctx, ids.individual, ids.companySubject)
	require.ErrorIs(t, err, merchant.ErrContractingSubjectMismatch)

	_, err = c.GetMerchantLegalReference(ctx, ids.noLegal, ids.noLegalSubject)
	require.ErrorIs(t, err, merchant.ErrLegalDataNotVerified)
}

func TestMerchantFakeReturnsIndependentConcurrentSnapshots(t *testing.T) {
	t.Parallel()

	c, ids := newTestClient(t)
	for range 24 {
		t.Run("reader", func(t *testing.T) {
			t.Parallel()

			page, err := c.ListMerchantOutlets(t.Context(), ids.individual, 1, "")
			require.NoError(t, err)
			require.Equal(t, model.OutletPresencePhysical, page.Outlets[0].Presences[0])
			page.Outlets[0].Presences[0] = model.OutletPresenceVirtual

			get, err := c.GetOutlet(t.Context(), ids.individual, ids.firstOutlet)
			require.NoError(t, err)
			require.Equal(t, model.OutletPresencePhysical, get.Presences[0])
			get.Presences[0] = model.OutletPresenceVirtual

			individual, err := c.GetMerchantLegalReference(t.Context(), ids.individual, ids.individualSubject)
			require.NoError(t, err)
			require.Equal(t, "Test Given", individual.Individual.GivenName)
			require.Equal(t, "Synthetic customer address", *individual.LegalAddress)
			require.Equal(t, "0000000000", *individual.PostalCode)
			require.Equal(t, 2027, individual.ValidUntil.Year())
			individual.Individual.GivenName = "changed"
			*individual.LegalAddress = "changed"
			*individual.PostalCode = "changed"
			*individual.ValidUntil = time.Time{}

			company, err := c.GetMerchantLegalReference(t.Context(), ids.company, ids.companySubject)
			require.NoError(t, err)
			require.Equal(t, "synthetic-registration", *company.Company.RegistrationNumber)
			*company.Company.RegistrationNumber = "changed"
		})
	}
}

func TestMerchantFakeRejectsInvalidStartupFixture(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("testdata/merchants.yaml")
	require.NoError(t, err)
	for _, test := range []struct {
		name, from, to string
	}{
		{"duplicate merchant", "55555555-5555-4555-8555-555555555555", "11111111-1111-4111-8111-111111111111"},
		{"duplicate outlet", "44444444-4444-4444-8444-444444444444", "33333333-3333-4333-8333-333333333333"},
		{"unsupported status", "operational_status: MERCHANT_OPERATIONAL_STATUS_ACTIVE", "operational_status: other"},
		{"unsupported presence", "- OUTLET_PRESENCE_VIRTUAL", "- OTHER"},
		{"duplicated presence", "- OUTLET_PRESENCE_VIRTUAL", "- OUTLET_PRESENCE_PHYSICAL"},
		{"attestation mismatch", "VIRTUAL_PRESENCE_ATTESTATION_ATTESTED", "VIRTUAL_PRESENCE_ATTESTATION_NOT_APPLICABLE"},
		{"missing preparation-only", "order_preparation_only: false", ""},
		{"invalid subject", "22222222-2222-4222-8222-222222222222", "INVALID_SENSITIVE_MARKER"},
		{"zero merchant", "11111111-1111-4111-8111-111111111111", "00000000-0000-0000-0000-000000000000"},
		{"zero version", "merchant_version: 12", "merchant_version: 0"},
		{"missing observation", "observed_at: '2026-12-01T09:00:00Z'", ""},
		{"invalid timestamp ordering", "verified_at: '2026-12-01T08:00:00Z'", "verified_at: 2026-12-02T08:00:00Z"},
		{"invalid evidence validity", "valid_until: '2027-12-01T10:00:00Z'", "valid_until: 2026-12-01T10:00:00Z"},
		{"unknown key", "order_preparation_only: false", "bnpl_eligibility: true"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "merchant.yaml")
			mutant := strings.ReplaceAll(string(data), test.from, test.to)
			require.NotEqual(t, string(data), mutant)
			err := os.WriteFile(path, []byte(mutant), 0o600)
			require.NoError(t, err)

			client, err := New(path)
			require.Nil(t, client)
			require.Error(t, err)
			require.NotContains(t, err.Error(), "INVALID_SENSITIVE_MARKER")
		})
	}
}

type testIDs struct {
	individual, company, noLegal                      model.ExternalMerchantID
	individualSubject, companySubject, noLegalSubject model.ExternalSubjectID
	firstOutlet, secondOutlet                         model.ExternalOutletID
}

func newTestClient(t *testing.T) (*Client, testIDs) {
	t.Helper()

	client, err := New("testdata/merchants.yaml")
	require.NoError(t, err)
	var ids testIDs
	ids.individual, err = model.ParseExternalMerchantID("11111111-1111-4111-8111-111111111111")
	require.NoError(t, err)
	ids.company, err = model.ParseExternalMerchantID("55555555-5555-4555-8555-555555555555")
	require.NoError(t, err)
	ids.noLegal, err = model.ParseExternalMerchantID("77777777-7777-4777-8777-777777777777")
	require.NoError(t, err)
	ids.individualSubject, err = model.ParseExternalSubjectID("22222222-2222-4222-8222-222222222222")
	require.NoError(t, err)
	ids.companySubject, err = model.ParseExternalSubjectID("66666666-6666-4666-8666-666666666666")
	require.NoError(t, err)
	ids.noLegalSubject, err = model.ParseExternalSubjectID("88888888-8888-4888-8888-888888888888")
	require.NoError(t, err)
	ids.firstOutlet, err = model.ParseExternalOutletID("33333333-3333-4333-8333-333333333333")
	require.NoError(t, err)
	ids.secondOutlet, err = model.ParseExternalOutletID("44444444-4444-4444-8444-444444444444")
	require.NoError(t, err)

	return client, ids
}

func TestSampleMerchantRequiresBothExactServiceContracts(t *testing.T) {
	t.Parallel()

	_, err := New("../../../../../../configs/fakes/merchant.yaml")
	require.NoError(t, err)
}
