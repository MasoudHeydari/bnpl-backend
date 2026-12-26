//go:build development

package config

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	_ "github.com/parstis/bnpl-backend/gen/proto/merchant/participation/v1"
	_ "github.com/parstis/bnpl-backend/gen/proto/merchant/workspace/access/v1"
	"github.com/parstis/bnpl-backend/pkg/adapter/external/services/fakereply"
	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
)

func TestFakeConfigurationCoversOwnedRPCDescriptors(t *testing.T) {
	t.Parallel()

	const fixtures = "../../../configs/fakes"
	fixtureServices := map[string][]protoreflect.FullName{
		"customer.yaml": {
			"parstis.customer.reference.v1.CustomerReferenceService",
		},
		"merchant.yaml": {
			"parstis.merchant.reference.v1.MerchantReferenceService",
			"parstis.merchant.reference.v1.MerchantLegalReferenceService",
		},
		"identityorg.yaml": {
			"parstis.identity.organization.v1.OrganizationService",
		},
		"notification.yaml": {
			"parstis.notification.submission.v1.NotificationSubmission",
		},
		"financial-core.yaml": {
			"parstis.financial.payment.v1.CheckoutPaymentService",
			"parstis.financial.collectionobligation.v1.CollectionObligationService",
			"parstis.financial.collectionpayment.v1.CollectionPaymentService",
			"parstis.financial.merchantentitlement.v1.MerchantEntitlementService",
			"parstis.financial.merchantsettlement.v1.MerchantSettlementService",
		},
	}
	classified := map[protoreflect.FullName]string{
		"parstis.financial.businesssettlement.v1.BusinessSettlementService":         "FC-owned writes; gRPC contract tests only until a durable point settlement caller exists",
		"parstis.financial.businesssettlement.v1.SettlementPositionLookupService":   "FC-owned read contract imported from fcc7cdc83; classified before adapter wiring",
		"parstis.financial.businesssettlement.v1.SettlementPayoutStatusService":     "FC-owned read contract imported from fcc7cdc83; classified before adapter wiring",
		"parstis.financial.payoutdestination.v1.MerchantSettlementReadinessService": "FC-owned read; verified through gRPC contract tests; the fake provider does not assert settlement readiness",
		"parstis.merchant.workspace.access.v1.MerchantWorkspaceAccessService":       "gateway-owned, not a BNPL outbound RPC",
		"parstis.merchant.participation.v1.MerchantParticipationService":            "coordination contract, not registered or invoked by BNPL",
	}

	for file, names := range fixtureServices {
		descriptors := make([]protoreflect.ServiceDescriptor, 0, len(names))
		for _, name := range names {
			require.Empty(t, classified[name], "service classified twice: %s", name)
			classified[name] = file
			d, err := protoregistry.GlobalFiles.FindDescriptorByName(name)
			require.NoError(t, err, "classify the generated service descriptor for %s", name)
			service, ok := d.(protoreflect.ServiceDescriptor)
			require.True(t, ok, "%s is not a service", name)
			descriptors = append(descriptors, service)
		}

		// Finance enforces its own closed list of permitted state simulations;
		// stateless providers share the generated ClientConn transport.
		path := filepath.Join(fixtures, file)
		if file == "financial-core.yaml" {
			require.NoError(t, financialcorefake.ValidateFixture(path), file)

			continue
		}

		_, err := fakereply.Load(path, descriptors...)
		require.NoError(t, err, file)
	}

	// Inspect the committed sources as well as generated descriptors so adding
	// a service in a new file, or forgetting to regenerate a new method, fails.
	pkgLine := regexp.MustCompile(`(?m)^\s*package\s+([\w.]+)\s*;`)
	svcLine := regexp.MustCompile(`(?m)^\s*service\s+(\w+)\s*\{`)
	rpcLine := regexp.MustCompile(`(?m)^\s*rpc\s+(\w+)\s*\(`)
	const protoRoot = "../../../proto"
	found := make(map[protoreflect.FullName]bool)
	err := filepath.WalkDir(protoRoot, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		if entry.IsDir() || filepath.Ext(path) != ".proto" {
			return nil
		}

		payload, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}

		services := svcLine.FindAllSubmatch(payload, -1)
		if len(services) == 0 {
			return nil
		}

		pkg := pkgLine.FindSubmatch(payload)
		require.Len(t, pkg, 2, "proto package declaration in %s", path)

		expected := make(map[string]int)
		for _, service := range services {
			name := protoreflect.FullName(string(pkg[1]) + "." + string(service[1]))
			require.NotEmpty(t, classified[name], "new service needs explicit Fake/owner classification: %s", name)
			found[name] = true
			d, lookupErr := protoregistry.GlobalFiles.FindDescriptorByName(name)
			require.NoError(t, lookupErr, "regenerate and link descriptor for %s", name)
			actual, ok := d.(protoreflect.ServiceDescriptor)
			require.True(t, ok, "%s is not a service", name)
			methods := actual.Methods()
			for i := 0; i < methods.Len(); i++ {
				expected[string(methods.Get(i).Name())]++
			}
		}

		actual := make(map[string]int)
		for _, line := range rpcLine.FindAllSubmatch(payload, -1) {
			actual[string(line[1])]++
		}

		require.Equal(t, expected, actual, "RPC source/descriptor drift in %s", path)

		return nil
	})
	require.NoError(t, err)
	require.Len(t, found, len(classified), "a classified service was removed without updating coverage")
}
