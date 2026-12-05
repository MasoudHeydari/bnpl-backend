package bootstrap

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/checkoutsessionrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/merchantterminal"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

const partnerRoutePrefix = "/api/v1/partner/"

type protectedRoutePermission struct {
	Method            string
	GinPath           string
	SwaggerPath       string
	Permission        permission.Permission
	PermissionExample string
}

func protectedRoutePermissions() []protectedRoutePermission {
	return []protectedRoutePermission{
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/partner/checkout-sessions",
			SwaggerPath: "/api/v1/partner/checkout-sessions",
			Permission:  permission.CheckoutSessionsCreateMerchant,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/partner/checkout-sessions/" + uuid.NewString(),
			SwaggerPath: "/api/v1/partner/checkout-sessions/{checkout_session_id}",
			Permission:  permission.CheckoutSessionsReadMerchant,
		},
		{
			Method:      http.MethodPut,
			GinPath:     "/api/v1/partner/checkout-sessions/" + uuid.NewString() + "/credit-kind",
			SwaggerPath: "/api/v1/partner/checkout-sessions/{checkout_session_id}/credit-kind",
			Permission:  permission.CheckoutSessionsCreateMerchant,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/partner/checkout-sessions/" + uuid.NewString() + "/cancel",
			SwaggerPath: "/api/v1/partner/checkout-sessions/{checkout_session_id}/cancel",
			Permission:  permission.CheckoutSessionsCreateMerchant,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/partner/checkout-sessions/" + uuid.NewString() + "/verify",
			SwaggerPath: "/api/v1/partner/checkout-sessions/{checkout_session_id}/verify",
			Permission:  permission.CheckoutSessionsCreateMerchant,
		},
		{
			Method:      http.MethodPut,
			GinPath:     "/api/v1/partner/return-destinations/default",
			SwaggerPath: "/api/v1/partner/return-destinations/{destination_name}",
			Permission:  permission.CheckoutReturnDestinationsManageMerchant,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/checkout-decisions",
			SwaggerPath: "/api/v1/checkout-decisions",
			Permission:  permission.DecisionsCreateSelf,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/checkout-decisions/" + uuid.NewString() + "/contracts",
			SwaggerPath: "/api/v1/checkout-decisions/{decision_id}/contracts",
			Permission:  permission.ContractsCreateSelf,
		},
		{
			Method: http.MethodPost,
			GinPath: "/api/v1/contracts/" + uuid.NewString() + "/installments/" +
				uuid.NewString() + "/pay",
			SwaggerPath: "/api/v1/contracts/{contract_id}/installments/{installment_id}/pay",
			Permission:  permission.PaymentsStartSelf,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/contracts",
			SwaggerPath: "/api/v1/contracts",
			Permission:  permission.ContractsReadSelf,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/contracts/" + uuid.NewString() + "/installments",
			SwaggerPath: "/api/v1/contracts/{contract_id}/installments",
			Permission:  permission.InstallmentsReadSelf,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/installments",
			SwaggerPath: "/api/v1/installments",
			Permission:  permission.InstallmentsReadSelf,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/repayment-batches",
			SwaggerPath: "/api/v1/repayment-batches",
			Permission:  permission.PaymentsStartSelf,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/repayment-batches/" + uuid.NewString(),
			SwaggerPath: "/api/v1/repayment-batches/{id}",
			Permission:  permission.PaymentsReadSelf,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/repayment-batches/" + uuid.NewString() + "/start",
			SwaggerPath: "/api/v1/repayment-batches/{id}/start",
			Permission:  permission.PaymentsStartSelf,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/payments",
			SwaggerPath: "/api/v1/payments",
			Permission:  permission.PaymentsReadSelf,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/customer-credit",
			SwaggerPath: "/api/v1/customer-credit",
			Permission:  permission.CreditLimitsReadSelf,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/contracts/" + uuid.NewString() + "/cancel",
			SwaggerPath: "/api/v1/contracts/{contract_id}/cancel",
			Permission:  permission.ContractsCancelSelf,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/customer-credit/initiate",
			SwaggerPath: "/api/v1/customer-credit/initiate",
			Permission:  permission.CreditLimitsCreateSelf,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/merchant",
			SwaggerPath: "/api/v1/merchant",
			Permission:  permission.MerchantProfileReadMerchant,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/merchant/outlets",
			SwaggerPath: "/api/v1/merchant/outlets",
			Permission:  permission.OutletsReadMerchant,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/merchant/sales",
			SwaggerPath: "/api/v1/merchant/sales",
			Permission:  permission.ContractsReadMerchant,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/merchants/" + uuid.NewString() + "/credit-kinds",
			SwaggerPath: "/api/v1/admin/merchants/{merchant_profile_id}/credit-kinds",
			Permission:  permission.MerchantsReadAny,
		},
		{
			Method:      http.MethodPut,
			GinPath:     "/api/v1/admin/merchants/" + uuid.NewString() + "/credit-kinds/pay_next_month",
			SwaggerPath: "/api/v1/admin/merchants/{merchant_profile_id}/credit-kinds/{credit_kind}",
			Permission:  permission.MerchantsCreditProductsUpdateAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/credits/groups",
			SwaggerPath: "/api/v1/admin/credits/groups",
			Permission:  permission.CreditAllocationsReadAny,
		},
		{
			Method:      http.MethodPut,
			GinPath:     "/api/v1/admin/credits/groups/sample_group",
			SwaggerPath: "/api/v1/admin/credits/groups/{group_code}",
			Permission:  permission.CreditAllocationsManageAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/credits/eligibility",
			SwaggerPath: "/api/v1/admin/credits/eligibility",
			Permission:  permission.CreditAllocationsReadAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/credits/eligibility/" + uuid.NewString(),
			SwaggerPath: "/api/v1/admin/credits/eligibility/{eligibility_id}",
			Permission:  permission.CreditAllocationsReadAny,
		},
		{
			Method:      http.MethodPut,
			GinPath:     "/api/v1/admin/credits/eligibility",
			SwaggerPath: "/api/v1/admin/credits/eligibility",
			Permission:  permission.CreditAllocationsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/credits/eligibility/import",
			SwaggerPath: "/api/v1/admin/credits/eligibility/import",
			Permission:  permission.CreditAllocationsManageAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/credits/allocation/rules",
			SwaggerPath: "/api/v1/admin/credits/allocation/rules",
			Permission:  permission.CreditAllocationsReadAny,
		},
		{
			Method:      http.MethodPut,
			GinPath:     "/api/v1/admin/credits/allocation/rules",
			SwaggerPath: "/api/v1/admin/credits/allocation/rules",
			Permission:  permission.CreditAllocationsManageAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/credits/allocation/defaults",
			SwaggerPath: "/api/v1/admin/credits/allocation/defaults",
			Permission:  permission.CreditAllocationsReadAny,
		},
		{
			Method:      http.MethodPut,
			GinPath:     "/api/v1/admin/credits/allocation/defaults",
			SwaggerPath: "/api/v1/admin/credits/allocation/defaults",
			Permission:  permission.CreditAllocationsManageAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/credits/requests",
			SwaggerPath: "/api/v1/admin/credits/requests",
			Permission:  permission.CreditRequestsReadAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/merchant/outlets/" + uuid.NewString() + "/terminal",
			SwaggerPath: "/api/v1/merchant/outlets/{outlet_id}/terminal",
			Permission:  permission.MerchantTerminalsReadMerchant,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/merchant/outlets/" + uuid.NewString() + "/terminal",
			SwaggerPath: "/api/v1/merchant/outlets/{outlet_id}/terminal",
			Permission:  permission.MerchantTerminalsManageMerchant,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/merchant/outlets/" + uuid.NewString() + "/terminal/credentials/rotate",
			SwaggerPath: "/api/v1/merchant/outlets/{outlet_id}/terminal/credentials/rotate",
			Permission:  permission.MerchantTerminalsManageMerchant,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/merchant/outlets/" + uuid.NewString() + "/terminal/credentials/" + uuid.NewString() + "/retire",
			SwaggerPath: "/api/v1/merchant/outlets/{outlet_id}/terminal/credentials/{credential_id}/retire",
			Permission:  permission.MerchantTerminalsManageMerchant,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/policy/families",
			SwaggerPath: "/api/v1/admin/policy/families",
			Permission:  permission.PoliciesReadAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/policy/families/checkout/validate",
			SwaggerPath: "/api/v1/admin/policy/families/{family}/validate",
			Permission:  permission.PoliciesManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/policy/families/checkout/simulate",
			SwaggerPath: "/api/v1/admin/policy/families/{family}/simulate",
			Permission:  permission.PoliciesManageAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/policies",
			SwaggerPath: "/api/v1/admin/policies",
			Permission:  permission.PoliciesReadAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/policies",
			SwaggerPath: "/api/v1/admin/policies",
			Permission:  permission.PoliciesManageAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/policies/" + uuid.NewString(),
			SwaggerPath: "/api/v1/admin/policies/{policy_id}",
			Permission:  permission.PoliciesReadAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/policies/" + uuid.NewString() + "/versions",
			SwaggerPath: "/api/v1/admin/policies/{policy_id}/versions",
			Permission:  permission.PoliciesReadAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/policies/" + uuid.NewString() + "/versions",
			SwaggerPath: "/api/v1/admin/policies/{policy_id}/versions",
			Permission:  permission.PoliciesManageAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/policies/" + uuid.NewString() + "/versions/" + uuid.NewString(),
			SwaggerPath: "/api/v1/admin/policies/{policy_id}/versions/{version_id}",
			Permission:  permission.PoliciesReadAny,
		},
		{
			Method:      http.MethodPut,
			GinPath:     "/api/v1/admin/policies/" + uuid.NewString() + "/versions/" + uuid.NewString(),
			SwaggerPath: "/api/v1/admin/policies/{policy_id}/versions/{version_id}",
			Permission:  permission.PoliciesManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/policies/" + uuid.NewString() + "/versions/" + uuid.NewString() + "/publish",
			SwaggerPath: "/api/v1/admin/policies/{policy_id}/versions/{version_id}/publish",
			Permission:  permission.PoliciesPublishAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/policy/assignments",
			SwaggerPath: "/api/v1/admin/policy/assignments",
			Permission:  permission.PoliciesReadAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/policy/assignments",
			SwaggerPath: "/api/v1/admin/policy/assignments",
			Permission:  permission.PoliciesActivateAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/policy/assignments/reorder",
			SwaggerPath: "/api/v1/admin/policy/assignments/reorder",
			Permission:  permission.PoliciesActivateAny,
		},
		{
			Method:      http.MethodPut,
			GinPath:     "/api/v1/admin/policy/assignments/" + uuid.NewString() + "/expiration",
			SwaggerPath: "/api/v1/admin/policy/assignments/{assignment_id}/expiration",
			Permission:  permission.PoliciesActivateAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/financing-plans",
			SwaggerPath: "/api/v1/admin/financing-plans",
			Permission:  permission.FinancingPlansReadAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/financing-plans",
			SwaggerPath: "/api/v1/admin/financing-plans",
			Permission:  permission.FinancingPlansManageAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/financing-plans/" + uuid.NewString() + "",
			SwaggerPath: "/api/v1/admin/financing-plans/{plan_id}",
			Permission:  permission.FinancingPlansReadAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/financing-plans/" + uuid.NewString() + "/versions",
			SwaggerPath: "/api/v1/admin/financing-plans/{plan_id}/versions",
			Permission:  permission.FinancingPlansManageAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/financing-plans/" + uuid.NewString() + "/versions/" + uuid.NewString() + "",
			SwaggerPath: "/api/v1/admin/financing-plans/{plan_id}/versions/{version_id}",
			Permission:  permission.FinancingPlansReadAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/financing-plans/" + uuid.NewString() + "/versions/" + uuid.NewString() + "/publish",
			SwaggerPath: "/api/v1/admin/financing-plans/{plan_id}/versions/{version_id}/publish",
			Permission:  permission.FinancingPlansManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/financing-plans/" + uuid.NewString() + "/versions/" + uuid.NewString() + "/activate",
			SwaggerPath: "/api/v1/admin/financing-plans/{plan_id}/versions/{version_id}/activate",
			Permission:  permission.FinancingPlansManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/financing-plans/" + uuid.NewString() + "/retire",
			SwaggerPath: "/api/v1/admin/financing-plans/{plan_id}/retire",
			Permission:  permission.FinancingPlansManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/business-partners",
			SwaggerPath: "/api/v1/admin/business-partners",
			Permission:  permission.BusinessPartnersManageAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString(),
			SwaggerPath: "/api/v1/admin/business-partners/{id}",
			Permission:  permission.BusinessPartnersReadAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString() + "/memberships",
			SwaggerPath: "/api/v1/admin/business-partners/{id}/memberships",
			Permission:  permission.BusinessPartnersReadAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString() + "/memberships",
			SwaggerPath: "/api/v1/admin/business-partners/{id}/memberships",
			Permission:  permission.BusinessPartnerMembershipsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString() + "/memberships/eligibility",
			SwaggerPath: "/api/v1/admin/business-partners/{id}/memberships/eligibility",
			Permission:  permission.BusinessPartnerMembershipsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString() + "/memberships/transfer-to-organizational",
			SwaggerPath: "/api/v1/admin/business-partners/{id}/memberships/transfer-to-organizational",
			Permission:  permission.BusinessPartnerMembershipsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString() + "/memberships/" + uuid.NewString() + "/activate",
			SwaggerPath: "/api/v1/admin/business-partners/{id}/memberships/{membership_id}/activate",
			Permission:  permission.BusinessPartnerMembershipsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString() + "/memberships/" + uuid.NewString() + "/suspend",
			SwaggerPath: "/api/v1/admin/business-partners/{id}/memberships/{membership_id}/suspend",
			Permission:  permission.BusinessPartnerMembershipsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString() + "/memberships/" + uuid.NewString() + "/reactivate",
			SwaggerPath: "/api/v1/admin/business-partners/{id}/memberships/{membership_id}/reactivate",
			Permission:  permission.BusinessPartnerMembershipsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString() + "/memberships/" + uuid.NewString() + "/request-termination",
			SwaggerPath: "/api/v1/admin/business-partners/{id}/memberships/{membership_id}/request-termination",
			Permission:  permission.BusinessPartnerMembershipsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString() + "/memberships/" + uuid.NewString() + "/cancel-termination",
			SwaggerPath: "/api/v1/admin/business-partners/{id}/memberships/{membership_id}/cancel-termination",
			Permission:  permission.BusinessPartnerMembershipsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString() + "/memberships/" + uuid.NewString() + "/terminate",
			SwaggerPath: "/api/v1/admin/business-partners/{id}/memberships/{membership_id}/terminate",
			Permission:  permission.BusinessPartnerMembershipsManageAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/policy/decisions/" + uuid.NewString() + "/reasons",
			SwaggerPath: "/api/v1/admin/policy/decisions/{decision_id}/reasons",
			Permission:  permission.DecisionsReadAny,
		},
	}
}

func permissionExample(route protectedRoutePermission) string {
	if route.PermissionExample != "" {
		return route.PermissionExample
	}

	return route.Permission.String()
}

// allEndpointPermissions lists the distinct permission codes used by protected
// HTTP endpoints. Shared codes (for example InstallmentsReadSelf) appear once.
func allEndpointPermissions() []permission.Permission {
	return []permission.Permission{
		permission.DecisionsCreateSelf,
		permission.DecisionsCreateOnBehalf,
		permission.ContractsCreateSelf,
		permission.PaymentsStartSelf,
		permission.ContractsReadSelf,
		permission.InstallmentsReadSelf,
		permission.PaymentsReadSelf,
		permission.CreditLimitsCreateSelf,
		permission.CreditLimitsReadSelf,
		permission.ContractsCancelSelf,
		permission.ContractsReadMerchant,
		permission.OutletsReadMerchant,
		permission.CheckoutSessionsCreateMerchant,
		permission.CheckoutSessionsReadMerchant,
		permission.CheckoutReturnDestinationsManageMerchant,
		permission.MerchantProfileReadMerchant,
		permission.MerchantTerminalsReadMerchant,
		permission.MerchantTerminalsManageMerchant,
		permission.MerchantsReadAny,
		permission.MerchantsCreditProductsUpdateAny,
		permission.PoliciesReadAny,
		permission.PoliciesManageAny,
		permission.PoliciesPublishAny,
		permission.PoliciesActivateAny,
		permission.DecisionsReadAny,
		permission.FinancingPlansReadAny,
		permission.FinancingPlansManageAny,
		permission.BusinessPartnersReadAny,
		permission.BusinessPartnersManageAny,
		permission.BusinessPartnerMembershipsManageAny,
	}
}

func isPartnerRoute(route protectedRoutePermission) bool {
	return strings.HasPrefix(route.GinPath, partnerRoutePrefix)
}

// fakeTerminalAuthenticator authenticates every request as a fixed principal.
type fakeTerminalAuthenticator struct {
	permissions []string
}

func (f fakeTerminalAuthenticator) Authenticate(
	_ context.Context,
	terminalID model.TerminalID,
	_ string,
) (merchantterminal.MerchantPrincipal, error) {
	return merchantterminal.MerchantPrincipal{
		ExternalMerchantID: model.ExternalMerchantID(uuid.New()),
		TerminalID:         terminalID,
		Permissions:        f.permissions,
	}, nil
}

func TestRegisterRoutes_RequiresExactEndpointPermission(t *testing.T) {
	t.Parallel()

	cfg := noopTestConfig()
	cfg.Usecases.Health.Enabled = false
	cfg.Gin.Swagger.Enabled = false

	app := testAppWithInfrastructure(t, cfg)
	usecases, err := app.NewUseCases()
	require.NoError(t, err)
	app.UseCases = usecases

	engine, err := cfg.NewGinEngine(app.Infrastructure.Trace, app.Infrastructure.Logger, app.Infrastructure.ErrorReporter)
	require.NoError(t, err)
	require.NoError(t, app.RegisterRoutes(engine))

	for _, route := range protectedRoutePermissions() {
		route := route
		if isPartnerRoute(route) {
			continue
		}

		t.Run(route.Method+" "+route.SwaggerPath, func(t *testing.T) {
			permissions := permissionsExcept(route.Permission)
			req := httptest.NewRequest(route.Method, route.GinPath, http.NoBody)
			req.Header.Set(header.AuthSubjectID, uuid.NewString())
			req.Header.Set(header.AuthTenantID, uuid.NewString())
			req.Header.Set(header.AuthContextID, uuid.NewString())
			req.Header.Set(header.AuthPermissions, strings.Join(permissions, ","))

			recorder := httptest.NewRecorder()
			engine.ServeHTTP(recorder, req)

			require.Equalf(
				t,
				http.StatusForbidden,
				recorder.Code,
				"%s %s must reject every known endpoint permission except %s",
				route.Method,
				route.SwaggerPath,
				route.Permission.Code,
			)
		})
	}
}

func permissionsExcept(excluded permission.Permission) []string {
	permissions := make([]string, 0, len(allEndpointPermissions())-1)
	for _, candidate := range allEndpointPermissions() {
		if candidate.Code == excluded.Code {
			continue
		}

		permissions = append(permissions, candidate.Code)
	}

	return permissions
}

// TestRegisterRoutes_PartnerRoutesIgnoreGatewayHeaders asserts partner routes
// never accept gateway x-auth-* headers: without terminal credentials every
// partner route is unauthorized, even with every endpoint permission granted.
func TestRegisterRoutes_PartnerRoutesIgnoreGatewayHeaders(t *testing.T) {
	t.Parallel()

	cfg := noopTestConfig()
	cfg.Usecases.Health.Enabled = false
	cfg.Gin.Swagger.Enabled = false

	app := testAppWithInfrastructure(t, cfg)
	usecases, err := app.NewUseCases()
	require.NoError(t, err)
	app.UseCases = usecases

	engine, err := cfg.NewGinEngine(app.Infrastructure.Trace, app.Infrastructure.Logger, app.Infrastructure.ErrorReporter)
	require.NoError(t, err)
	require.NoError(t, app.RegisterRoutes(engine))

	routes := make([]protectedRoutePermission, 0)
	for _, route := range protectedRoutePermissions() {
		if isPartnerRoute(route) {
			routes = append(routes, route)
		}
	}

	allPermissions := make([]string, 0, len(allEndpointPermissions()))
	for _, perm := range allEndpointPermissions() {
		allPermissions = append(allPermissions, perm.Code)
	}

	for _, route := range routes {
		route := route
		t.Run(route.Method+" "+route.SwaggerPath, func(t *testing.T) {
			req := httptest.NewRequest(route.Method, route.GinPath, http.NoBody)
			req.Header.Set(header.AuthSubjectID, uuid.NewString())
			req.Header.Set(header.AuthTenantID, uuid.NewString())
			req.Header.Set(header.AuthContextID, uuid.NewString())
			req.Header.Set(header.AuthPermissions, strings.Join(allPermissions, ","))

			recorder := httptest.NewRecorder()
			engine.ServeHTTP(recorder, req)

			require.Equal(t, http.StatusUnauthorized, recorder.Code)
		})
	}
}

// TestRegisterPartnerRoutes_RequiresExactEndpointPermission asserts each partner
// checkout route rejects a terminal that holds every known endpoint permission
// except the one the route requires.
func TestRegisterPartnerRoutes_RequiresExactEndpointPermission(t *testing.T) {
	t.Parallel()

	cfg := noopTestConfig()
	cfg.Usecases.Health.Enabled = false
	cfg.Gin.Swagger.Enabled = false

	app := testAppWithInfrastructure(t, cfg)
	usecases, err := app.NewUseCases()
	require.NoError(t, err)

	for _, route := range protectedRoutePermissions() {
		route := route
		if !isPartnerRoute(route) {
			continue
		}

		t.Run(route.Method+" "+route.SwaggerPath, func(t *testing.T) {
			engine, engineErr := cfg.NewGinEngine(app.Infrastructure.Trace, app.Infrastructure.Logger, app.Infrastructure.ErrorReporter)
			require.NoError(t, engineErr)

			authenticator := fakeTerminalAuthenticator{permissions: permissionsExcept(route.Permission)}
			partner := engine.Group("/api/v1/partner", middleware.PartnerTerminalAuthWith(authenticator))
			checkoutsessionrs.RegisterPartner(partner, usecases.CheckoutSession, checkoutsessionrs.RegisterOptions{})

			req := httptest.NewRequest(route.Method, route.GinPath, http.NoBody)
			req.Header.Set(header.TerminalID, "4829174650293817")
			req.Header.Set(header.APIKey, "test-api-key")
			req.Header.Set(header.AuthTenantID, uuid.NewString())
			req.Header.Set(header.AuthContextID, uuid.NewString())

			recorder := httptest.NewRecorder()
			engine.ServeHTTP(recorder, req)

			require.Equalf(
				t,
				http.StatusForbidden,
				recorder.Code,
				"%s %s must reject every known endpoint permission except %s",
				route.Method,
				route.SwaggerPath,
				route.Permission.Code,
			)
		})
	}
}

// TestMerchantPanelRequiresResolvedWorkspace guards the pre-integration closed state.
func TestMerchantPanelRequiresResolvedWorkspace(t *testing.T) {
	cfg := noopTestConfig()
	cfg.Usecases.Health.Enabled = false
	cfg.Gin.Swagger.Enabled = false
	app := testAppWithInfrastructure(t, cfg)
	usecases, err := app.NewUseCases()
	require.NoError(t, err)
	app.UseCases = usecases
	engine, err := cfg.NewGinEngine(app.Infrastructure.Trace, app.Infrastructure.Logger, app.Infrastructure.ErrorReporter)
	require.NoError(t, err)
	require.NoError(t, app.RegisterRoutes(engine))

	for _, route := range protectedRoutePermissions() {
		if route.SwaggerPath != "/api/v1/merchant" && !strings.HasPrefix(route.SwaggerPath, "/api/v1/merchant/") {
			continue
		}

		t.Run(route.Method+" "+route.SwaggerPath, func(t *testing.T) {
			req := httptest.NewRequest(route.Method, route.GinPath, http.NoBody)
			req.Header.Set(header.AuthSubjectID, uuid.NewString())
			req.Header.Set(header.AuthTenantID, uuid.NewString())
			req.Header.Set(header.AuthContextID, uuid.NewString())
			req.Header.Set(header.AuthPermissions, route.Permission.Code)
			recorder := httptest.NewRecorder()
			engine.ServeHTTP(recorder, req)
			require.Equal(t, http.StatusUnauthorized, recorder.Code)

			if strings.Contains(route.SwaggerPath, "/terminal") {
				req = req.Clone(req.Context())
				req.Header.Set(header.AuthMerchantID, uuid.NewString())
				req.Header.Set(header.AuthOutletScope, "SELECTED_OUTLETS")
				req.Header.Set(header.AuthOutletIDs, "[]")
				recorder = httptest.NewRecorder()
				engine.ServeHTTP(recorder, req)
				require.Equal(t, http.StatusForbidden, recorder.Code)
			}
		})
	}
}
