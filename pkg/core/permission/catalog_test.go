package permission_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

func TestCatalogParity(t *testing.T) {
	t.Parallel()

	all := permission.All()
	require.NotEmpty(t, all)

	seenCodes := make(map[string]struct{}, len(all))
	for _, perm := range all {
		require.Regexp(t, `^bnpl(:[a-z0-9]+)+$`, perm.Code, "invalid permission code")
		require.NotEmpty(t, perm.Name, "permission %q name must not be empty", perm.Code)
		require.NotEmpty(t, perm.Description, "permission %q description must not be empty", perm.Code)
		require.Equal(t, perm.Code, perm.String())

		_, duplicate := seenCodes[perm.Code]
		require.False(t, duplicate, "duplicate permission code %q", perm.Code)
		seenCodes[perm.Code] = struct{}{}
	}

	require.Len(t, all, 101, "includes the independent merchant commercial terms maker/checker grants")
	require.Contains(t, seenCodes, "bnpl:creditlimits:create:self")
	require.Contains(t, seenCodes, "bnpl:decisions:read:self")
	require.Contains(t, seenCodes, "bnpl:contracts:approve")
	require.Contains(t, seenCodes, "bnpl:contracts:reject")
	require.Contains(t, seenCodes, "bnpl:checkoutreturndestinations:manage:merchant")
	require.Contains(t, seenCodes, "bnpl:merchantterminals:read:merchant")
	require.Contains(t, seenCodes, "bnpl:merchantterminals:manage:merchant")
	require.Contains(t, seenCodes, "bnpl:merchantpaymentlinks:read:merchant")
	require.Contains(t, seenCodes, "bnpl:merchantpaymentlinks:manage:merchant")
	require.Contains(t, seenCodes, "bnpl:merchants:read:any")
	require.Contains(t, seenCodes, "bnpl:credit:allocations:read:any")
	require.Contains(t, seenCodes, "bnpl:credit:allocations:manage:any")
	require.Contains(t, seenCodes, "bnpl:credit:requests:read:any")
	require.Contains(t, seenCodes, "bnpl:financingplans:read:any")
	require.Contains(t, seenCodes, "bnpl:financingplans:manage:any")
	require.Contains(t, seenCodes, "bnpl:merchant:participations:submit:merchant")
	require.Contains(t, seenCodes, "bnpl:merchant:participations:read:merchant")
	require.Contains(t, seenCodes, "bnpl:merchant:participations:read:any")
	require.Contains(t, seenCodes, "bnpl:merchant:participations:manage:any")
	require.Contains(t, seenCodes, "bnpl:merchant:participations:submit:any")
	require.Contains(t, seenCodes, "bnpl:merchantcommercialterms:propose:any")
	require.Contains(t, seenCodes, "bnpl:merchantcommercialterms:review:any")
	require.Contains(t, seenCodes, "bnpl:merchant:financingeligibilities:manage:any")
	require.Contains(t, seenCodes, "bnpl:merchant:purchasechanneleligibilities:manage:any")
	require.Contains(t, seenCodes, "bnpl:agreements:read:any")
	require.Contains(t, seenCodes, "bnpl:agreements:manage:any")
	require.Contains(t, seenCodes, "bnpl:agreements:accept:merchant")
	require.Contains(t, seenCodes, "bnpl:agreements:accept:businesspartner")
	require.Contains(t, seenCodes, "bnpl:agreements:read:businesspartner")
	require.Contains(t, seenCodes, "bnpl:obligations:read:businesspartner")
	require.Contains(t, seenCodes, "bnpl:payments:start:businesspartner")
	require.Contains(t, seenCodes, "bnpl:signingauthorities:read:any")
	require.Contains(t, seenCodes, "bnpl:signingauthorities:manage:any")
	require.Contains(t, seenCodes, "bnpl:signingauthorities:review:any")
	require.Contains(t, seenCodes, "bnpl:signingauthorities:review:any")
	require.Contains(t, seenCodes, "bnpl:merchantcommissions:read:any")
	require.Contains(t, seenCodes, "bnpl:merchantcommissions:read:merchant")
	require.Contains(t, seenCodes, "bnpl:merchantsettlements:read:any")
	require.Contains(t, seenCodes, "bnpl:merchantsettlements:read:merchant")
	require.Contains(t, seenCodes, "bnpl:merchant:financingeligibilities:read:any")
	require.Contains(t, seenCodes, "bnpl:merchant:purchasechanneleligibilities:read:any")
	require.Contains(t, seenCodes, "bnpl:merchant:financingeligibilities:request:merchant")
	require.Contains(t, seenCodes, "bnpl:merchant:purchasechanneleligibilities:request:merchant")
}

func TestCatalogGroupingsCoverAllWithoutDuplicates(t *testing.T) {
	t.Parallel()

	groups := [][]permission.Permission{
		permission.CustomerApp(),
		permission.MerchantPanel(),
		permission.OutletPanel(),
		permission.AdminPanel(),
		permission.BusinessPartnerPanel(),
	}

	seen := make(map[string]string)
	total := 0
	for i, group := range groups {
		require.NotEmpty(t, group)
		total += len(group)
		for _, perm := range group {
			if previous, ok := seen[perm.Code]; ok {
				t.Fatalf("permission %q appears in both group %s and group index %d", perm.Code, previous, i)
			}

			seen[perm.Code] = groupLabel(i)
		}
	}

	require.Equal(t, len(permission.All()), total)
	require.Len(t, seen, total)
}

func TestCatalogGettersReturnDefensiveCopies(t *testing.T) {
	t.Parallel()

	first := permission.All()
	first[0].Code = "mutated"
	second := permission.All()
	require.NotEqual(t, "mutated", second[0].Code)

	customer := permission.CustomerApp()
	customer[0].Code = "mutated-customer"
	require.NotEqual(t, "mutated-customer", permission.CustomerApp()[0].Code)
}

func groupLabel(index int) string {
	switch index {
	case 0:
		return "customerApp"

	case 1:
		return "merchantPanel"

	case 2:
		return "branchPanel"

	case 3:
		return "adminPanel"

	case 4:
		return "businessPartnerPanel"

	default:
		return "unknown"
	}
}
