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
		{Method: http.MethodGet, GinPath: "/api/v1/admin/merchant/acceptance-point-suspension-reviews", SwaggerPath: "/api/v1/admin/merchant/acceptance-point-suspension-reviews", Permission: permission.MerchantParticipationsReadAny},
		{Method: http.MethodGet, GinPath: "/api/v1/merchant/acceptance-points/" + uuid.NewString() + "/lifecycle", SwaggerPath: "/api/v1/merchant/acceptance-points/{acceptance_point_id}/lifecycle", Permission: permission.MerchantParticipationsReadMerchant},
		{Method: http.MethodGet, GinPath: "/api/v1/admin/merchant/acceptance-points/" + uuid.NewString() + "/lifecycle", SwaggerPath: "/api/v1/admin/merchant/acceptance-points/{acceptance_point_id}/lifecycle", Permission: permission.MerchantParticipationsReadAny},
		{Method: http.MethodPost, GinPath: "/api/v1/merchant/acceptance-points/" + uuid.NewString() + "/suspension-reviews", SwaggerPath: "/api/v1/merchant/acceptance-points/{acceptance_point_id}/suspension-reviews", Permission: permission.MerchantParticipationsSubmitMerchant},
		{Method: http.MethodPost, GinPath: "/api/v1/admin/merchant/acceptance-points/" + uuid.NewString() + "/suspension-reviews/" + uuid.NewString() + "/decision", SwaggerPath: "/api/v1/admin/merchant/acceptance-points/{acceptance_point_id}/suspension-reviews/{review_id}/decision", Permission: permission.MerchantParticipationsManageAny},
		{Method: http.MethodPost, GinPath: "/api/v1/merchant/onboarding/applications/" + uuid.NewString() + "/financing-plans", SwaggerPath: "/api/v1/merchant/onboarding/applications/{application_id}/financing-plans", Permission: permission.MerchantParticipationsSubmitMerchant, PermissionExample: permission.MerchantParticipationsSubmitMerchant.Code + "," + permission.MerchantParticipationsReadMerchant.Code},
		{Method: http.MethodPost, GinPath: "/api/v1/merchant/acceptance-points/" + uuid.NewString() + "/lifecycle", SwaggerPath: "/api/v1/merchant/acceptance-points/{acceptance_point_id}/lifecycle", Permission: permission.MerchantParticipationsSubmitMerchant},
		{Method: http.MethodPost, GinPath: "/api/v1/admin/merchant/acceptance-points/" + uuid.NewString() + "/lifecycle", SwaggerPath: "/api/v1/admin/merchant/acceptance-points/{acceptance_point_id}/lifecycle", Permission: permission.MerchantParticipationsManageAny},
		{Method: http.MethodPost, GinPath: "/api/v1/merchant/acceptance-points/" + uuid.NewString() + "/financing-plans/" + uuid.NewString() + "/lifecycle", SwaggerPath: "/api/v1/merchant/acceptance-points/{acceptance_point_id}/financing-plans/{financing_plan_id}/lifecycle", Permission: permission.MerchantParticipationsSubmitMerchant},
		{Method: http.MethodPost, GinPath: "/api/v1/admin/merchant/acceptance-points/" + uuid.NewString() + "/financing-plans/" + uuid.NewString() + "/lifecycle", SwaggerPath: "/api/v1/admin/merchant/acceptance-points/{acceptance_point_id}/financing-plans/{financing_plan_id}/lifecycle", Permission: permission.MerchantParticipationsManageAny},
		{Method: http.MethodPost, GinPath: "/api/v1/merchant/onboarding/applications/" + uuid.NewString() + "/advance", SwaggerPath: "/api/v1/merchant/onboarding/applications/{application_id}/advance", Permission: permission.MerchantParticipationsSubmitMerchant, PermissionExample: permission.MerchantParticipationsSubmitMerchant.Code + "," + permission.MerchantParticipationsReadMerchant.Code},
		{Method: http.MethodGet, GinPath: "/api/v1/admin/merchant/onboarding/applications", SwaggerPath: "/api/v1/admin/merchant/onboarding/applications", Permission: permission.MerchantParticipationsReadAny},
		{Method: http.MethodGet, GinPath: "/api/v1/admin/merchant/onboarding/applications/" + uuid.NewString(), SwaggerPath: "/api/v1/admin/merchant/onboarding/applications/{application_id}", Permission: permission.MerchantParticipationsReadAny},
		{Method: http.MethodGet, GinPath: "/api/v1/admin/merchant/onboarding/applications/" + uuid.NewString() + "/reviews", SwaggerPath: "/api/v1/admin/merchant/onboarding/applications/{application_id}/reviews", Permission: permission.MerchantParticipationsReadAny},
		{Method: http.MethodPost, GinPath: "/api/v1/admin/merchant/onboarding/applications/" + uuid.NewString() + "/review", SwaggerPath: "/api/v1/admin/merchant/onboarding/applications/{application_id}/review", Permission: permission.MerchantParticipationsManageAny},
		{Method: http.MethodPost, GinPath: "/api/v1/admin/acceptance-point-annexes", SwaggerPath: "/api/v1/admin/acceptance-point-annexes", Permission: permission.AgreementsManageAny},
		{Method: http.MethodPost, GinPath: "/api/v1/admin/acceptance-point-annexes/" + uuid.NewString() + "/issue", SwaggerPath: "/api/v1/admin/acceptance-point-annexes/{agreement_id}/issue", Permission: permission.AgreementsManageAny},
		{Method: http.MethodPost, GinPath: "/api/v1/merchant/acceptance-point-annexes/" + uuid.NewString() + "/accept", SwaggerPath: "/api/v1/merchant/acceptance-point-annexes/{agreement_id}/accept", Permission: permission.AgreementsAcceptMerchant},
		{Method: http.MethodPost, GinPath: "/api/v1/admin/acceptance-point-annexes/" + uuid.NewString() + "/activate", SwaggerPath: "/api/v1/admin/acceptance-point-annexes/{agreement_id}/activate", Permission: permission.AgreementsManageAny},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/partner/checkout-sessions",
			SwaggerPath: "/api/v1/partner/checkout-sessions",
			Permission:  permission.CheckoutSessionsCreateMerchant,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/partner/checkout-sessions/" + uuid.NewString(),
			SwaggerPath: "/api/v1/partner/checkout-sessions/{checkout_session_token}",
			Permission:  permission.CheckoutSessionsReadMerchant,
		},
		{
			Method:      http.MethodPut,
			GinPath:     "/api/v1/partner/checkout-sessions/" + uuid.NewString() + "/credit-kind",
			SwaggerPath: "/api/v1/partner/checkout-sessions/{checkout_session_token}/credit-kind",
			Permission:  permission.CheckoutSessionsCreateMerchant,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/partner/checkout-sessions/" + uuid.NewString() + "/cancel",
			SwaggerPath: "/api/v1/partner/checkout-sessions/{checkout_session_token}/cancel",
			Permission:  permission.CheckoutSessionsCreateMerchant,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/partner/checkout-sessions/" + uuid.NewString() + "/verify",
			SwaggerPath: "/api/v1/partner/checkout-sessions/{checkout_session_token}/verify",
			Permission:  permission.CheckoutSessionsCreateMerchant,
		},
		{
			Method:      http.MethodPut,
			GinPath:     "/api/v1/partner/return-destinations/default",
			SwaggerPath: "/api/v1/partner/return-destinations/{destination_name}",
			Permission:  permission.CheckoutReturnDestinationsManageMerchant,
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
			SwaggerPath: "/api/v1/repayment-batches/{batch_id}",
			Permission:  permission.PaymentsReadSelf,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/repayment-batches/" + uuid.NewString() + "/start",
			SwaggerPath: "/api/v1/repayment-batches/{batch_id}/start",
			Permission:  permission.PaymentsStartSelf,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/repayment-batches/" + uuid.NewString() + "/retry",
			SwaggerPath: "/api/v1/repayment-batches/{batch_id}/retry",
			Permission:  permission.PaymentsStartSelf,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/repayment-batches/" + uuid.NewString() + "/release",
			SwaggerPath: "/api/v1/repayment-batches/{batch_id}/release",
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
			GinPath:     "/api/v1/credits",
			SwaggerPath: "/api/v1/credits",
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
			GinPath:     "/api/v1/credit-requests",
			SwaggerPath: "/api/v1/credit-requests",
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
			GinPath:     "/api/v1/admin/contracts/" + uuid.NewString() + "/merchant-commission",
			SwaggerPath: "/api/v1/admin/contracts/{contract_id}/merchant-commission",
			Permission:  permission.MerchantCommissionsReadAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/contracts/" + uuid.NewString() + "/merchant-settlement-plan",
			SwaggerPath: "/api/v1/admin/contracts/{contract_id}/merchant-settlement-plan",
			Permission:  permission.MerchantSettlementsReadAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/merchant/contracts/" + uuid.NewString() + "/commission",
			SwaggerPath: "/api/v1/merchant/contracts/{contract_id}/commission",
			Permission:  permission.MerchantCommissionsReadMerchant,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/merchant/contracts/" + uuid.NewString() + "/settlement-plan",
			SwaggerPath: "/api/v1/merchant/contracts/{contract_id}/settlement-plan",
			Permission:  permission.MerchantSettlementsReadMerchant,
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
			GinPath:     "/api/v1/admin/credits/eligibility-entries",
			SwaggerPath: "/api/v1/admin/credits/eligibility-entries",
			Permission:  permission.CreditAllocationsReadAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/credits/eligibility-entries/" + uuid.NewString(),
			SwaggerPath: "/api/v1/admin/credits/eligibility-entries/{eligibility_id}",
			Permission:  permission.CreditAllocationsReadAny,
		},
		{
			Method:      http.MethodPut,
			GinPath:     "/api/v1/admin/credits/eligibility-entries",
			SwaggerPath: "/api/v1/admin/credits/eligibility-entries",
			Permission:  permission.CreditAllocationsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/credits/eligibility-entries/import",
			SwaggerPath: "/api/v1/admin/credits/eligibility-entries/import",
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
			SwaggerPath: "/api/v1/merchant/outlets/{external_outlet_id}/terminal",
			Permission:  permission.MerchantTerminalsReadMerchant,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/merchant/outlets/" + uuid.NewString() + "/terminal",
			SwaggerPath: "/api/v1/merchant/outlets/{external_outlet_id}/terminal",
			Permission:  permission.MerchantTerminalsManageMerchant,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/merchant/outlets/" + uuid.NewString() + "/terminal/credentials/rotate",
			SwaggerPath: "/api/v1/merchant/outlets/{external_outlet_id}/terminal/credentials/rotate",
			Permission:  permission.MerchantTerminalsManageMerchant,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/merchant/outlets/" + uuid.NewString() + "/terminal/credentials/" + uuid.NewString() + "/retire",
			SwaggerPath: "/api/v1/merchant/outlets/{external_outlet_id}/terminal/credentials/{credential_id}/retire",
			Permission:  permission.MerchantTerminalsManageMerchant,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/merchant/payment-links",
			SwaggerPath: "/api/v1/merchant/payment-links",
			Permission:  permission.MerchantPaymentLinksReadMerchant,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/merchant/payment-links",
			SwaggerPath: "/api/v1/merchant/payment-links",
			Permission:  permission.MerchantPaymentLinksManageMerchant,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/merchant/payment-links/" + uuid.NewString(),
			SwaggerPath: "/api/v1/merchant/payment-links/{payment_link_id}",
			Permission:  permission.MerchantPaymentLinksReadMerchant,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/merchant/payment-links/" + uuid.NewString() + "/rotate",
			SwaggerPath: "/api/v1/merchant/payment-links/{payment_link_id}/rotate",
			Permission:  permission.MerchantPaymentLinksManageMerchant,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/merchant/payment-links/" + uuid.NewString() + "/revoke",
			SwaggerPath: "/api/v1/merchant/payment-links/{payment_link_id}/revoke",
			Permission:  permission.MerchantPaymentLinksManageMerchant,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/merchant/payment-links/" + uuid.NewString() + "/history",
			SwaggerPath: "/api/v1/merchant/payment-links/{payment_link_id}/history",
			Permission:  permission.MerchantPaymentLinksReadMerchant,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/payment-links/" + uuid.NewString() + "/checkout-sessions",
			SwaggerPath: "/api/v1/payment-links/{payment_link_token}/checkout-sessions",
			Permission:  permission.CheckoutSessionsStartSelf,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/payment-links/" + uuid.NewString() + "/checkout-sessions/" + uuid.NewString(),
			SwaggerPath: "/api/v1/payment-links/{payment_link_token}/checkout-sessions/{checkout_session_token}",
			Permission:  permission.CheckoutSessionsReadSelf,
		},
		{
			Method:      http.MethodPut,
			GinPath:     "/api/v1/payment-links/" + uuid.NewString() + "/checkout-sessions/" + uuid.NewString() + "/selection",
			SwaggerPath: "/api/v1/payment-links/{payment_link_token}/checkout-sessions/{checkout_session_token}/selection",
			Permission:  permission.CheckoutSessionsStartSelf,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/payment-links/" + uuid.NewString() + "/checkout-sessions/" + uuid.NewString() + "/confirm",
			SwaggerPath: "/api/v1/payment-links/{payment_link_token}/checkout-sessions/{checkout_session_token}/confirm",
			Permission:  permission.CheckoutSessionsStartSelf,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/payment-links/checkout-sessions/" + uuid.NewString(),
			SwaggerPath: "/api/v1/payment-links/checkout-sessions/{checkout_session_token}",
			Permission:  permission.CheckoutSessionsReadSelf,
		},
		{
			Method:      http.MethodPut,
			GinPath:     "/api/v1/payment-links/checkout-sessions/" + uuid.NewString() + "/selection",
			SwaggerPath: "/api/v1/payment-links/checkout-sessions/{checkout_session_token}/selection",
			Permission:  permission.CheckoutSessionsStartSelf,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/payment-links/checkout-sessions/" + uuid.NewString() + "/confirm",
			SwaggerPath: "/api/v1/payment-links/checkout-sessions/{checkout_session_token}/confirm",
			Permission:  permission.CheckoutSessionsStartSelf,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/payment-links/" + uuid.NewString() + "/checkout-sessions/" + uuid.NewString() + "/cancel",
			SwaggerPath: "/api/v1/payment-links/{payment_link_token}/checkout-sessions/{checkout_session_token}/cancel",
			Permission:  permission.CheckoutSessionsStartSelf,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/payment-links/checkout-sessions/" + uuid.NewString() + "/cancel",
			SwaggerPath: "/api/v1/payment-links/checkout-sessions/{checkout_session_token}/cancel",
			Permission:  permission.CheckoutSessionsStartSelf,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/merchants/" + uuid.NewString() + "/commercial-terms/proposals",
			SwaggerPath: "/api/v1/admin/merchants/{merchant_profile_id}/commercial-terms/proposals",
			Permission:  permission.MerchantCommercialTermsProposeAny,
		},
		{
			Method: http.MethodPost,
			GinPath: "/api/v1/admin/merchants/" + uuid.NewString() +
				"/commercial-terms/proposals/" + uuid.NewString() + "/review",
			SwaggerPath: "/api/v1/admin/merchants/" +
				"{merchant_profile_id}/commercial-terms/proposals/{proposal_id}/review",
			Permission: permission.MerchantCommercialTermsReviewAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/policies/families",
			SwaggerPath: "/api/v1/admin/policies/families",
			Permission:  permission.PoliciesReadAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/policies/families/checkout/validate",
			SwaggerPath: "/api/v1/admin/policies/families/{family_code}/validate",
			Permission:  permission.PoliciesManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/policies/families/checkout/simulate",
			SwaggerPath: "/api/v1/admin/policies/families/{family_code}/simulate",
			Permission:  permission.PoliciesManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/policies/families/checkout/simulate-runtime",
			SwaggerPath: "/api/v1/admin/policies/families/{family_code}/simulate-runtime",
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
			SwaggerPath: "/api/v1/admin/policies/{policy_id}/versions/{policy_version_id}",
			Permission:  permission.PoliciesReadAny,
		},
		{
			Method:      http.MethodPut,
			GinPath:     "/api/v1/admin/policies/" + uuid.NewString() + "/versions/" + uuid.NewString(),
			SwaggerPath: "/api/v1/admin/policies/{policy_id}/versions/{policy_version_id}",
			Permission:  permission.PoliciesManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/policies/" + uuid.NewString() + "/versions/" + uuid.NewString() + "/publish",
			SwaggerPath: "/api/v1/admin/policies/{policy_id}/versions/{policy_version_id}/publish",
			Permission:  permission.PoliciesPublishAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/policies/assignments",
			SwaggerPath: "/api/v1/admin/policies/assignments",
			Permission:  permission.PoliciesReadAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/policies/assignments",
			SwaggerPath: "/api/v1/admin/policies/assignments",
			Permission:  permission.PoliciesActivateAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/policies/assignments/reorder",
			SwaggerPath: "/api/v1/admin/policies/assignments/reorder",
			Permission:  permission.PoliciesActivateAny,
		},
		{
			Method:      http.MethodPut,
			GinPath:     "/api/v1/admin/policies/assignments/" + uuid.NewString() + "/expiration",
			SwaggerPath: "/api/v1/admin/policies/assignments/{assignment_id}/expiration",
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
			SwaggerPath: "/api/v1/admin/financing-plans/{financing_plan_id}",
			Permission:  permission.FinancingPlansReadAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/financing-plans/" + uuid.NewString() + "/versions",
			SwaggerPath: "/api/v1/admin/financing-plans/{financing_plan_id}/versions",
			Permission:  permission.FinancingPlansManageAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/financing-plans/" + uuid.NewString() + "/versions/" + uuid.NewString() + "",
			SwaggerPath: "/api/v1/admin/financing-plans/{financing_plan_id}/versions/{financing_plan_version_id}",
			Permission:  permission.FinancingPlansReadAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/financing-plans/" + uuid.NewString() + "/versions/" + uuid.NewString() + "/publish",
			SwaggerPath: "/api/v1/admin/financing-plans/{financing_plan_id}/versions/{financing_plan_version_id}/publish",
			Permission:  permission.FinancingPlansManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/financing-plans/" + uuid.NewString() + "/versions/" + uuid.NewString() + "/activate",
			SwaggerPath: "/api/v1/admin/financing-plans/{financing_plan_id}/versions/{financing_plan_version_id}/activate",
			Permission:  permission.FinancingPlansManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/financing-plans/" + uuid.NewString() + "/retire",
			SwaggerPath: "/api/v1/admin/financing-plans/{financing_plan_id}/retire",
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
			SwaggerPath: "/api/v1/admin/business-partners/{business_partner_id}",
			Permission:  permission.BusinessPartnersReadAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString() + "/memberships",
			SwaggerPath: "/api/v1/admin/business-partners/{business_partner_id}/memberships",
			Permission:  permission.BusinessPartnersReadAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString() + "/memberships",
			SwaggerPath: "/api/v1/admin/business-partners/{business_partner_id}/memberships",
			Permission:  permission.BusinessPartnerMembershipsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString() + "/memberships/eligibility",
			SwaggerPath: "/api/v1/admin/business-partners/{business_partner_id}/memberships/eligibility",
			Permission:  permission.BusinessPartnerMembershipsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString() + "/memberships/transfer-to-organizational-credit",
			SwaggerPath: "/api/v1/admin/business-partners/{business_partner_id}/memberships/transfer-to-organizational-credit",
			Permission:  permission.BusinessPartnerMembershipsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString() + "/memberships/" + uuid.NewString() + "/activate",
			SwaggerPath: "/api/v1/admin/business-partners/{business_partner_id}/memberships/{membership_id}/activate",
			Permission:  permission.BusinessPartnerMembershipsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString() + "/memberships/" + uuid.NewString() + "/suspend",
			SwaggerPath: "/api/v1/admin/business-partners/{business_partner_id}/memberships/{membership_id}/suspend",
			Permission:  permission.BusinessPartnerMembershipsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString() + "/memberships/" + uuid.NewString() + "/reactivate",
			SwaggerPath: "/api/v1/admin/business-partners/{business_partner_id}/memberships/{membership_id}/reactivate",
			Permission:  permission.BusinessPartnerMembershipsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString() + "/memberships/" + uuid.NewString() + "/request-termination",
			SwaggerPath: "/api/v1/admin/business-partners/{business_partner_id}/memberships/{membership_id}/request-termination",
			Permission:  permission.BusinessPartnerMembershipsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString() + "/memberships/" + uuid.NewString() + "/cancel-termination",
			SwaggerPath: "/api/v1/admin/business-partners/{business_partner_id}/memberships/{membership_id}/cancel-termination",
			Permission:  permission.BusinessPartnerMembershipsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString() + "/memberships/" + uuid.NewString() + "/terminate",
			SwaggerPath: "/api/v1/admin/business-partners/{business_partner_id}/memberships/{membership_id}/terminate",
			Permission:  permission.BusinessPartnerMembershipsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/merchant/participation-requests",
			SwaggerPath: "/api/v1/merchant/participation-requests",
			Permission:  permission.MerchantParticipationsSubmitMerchant,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/merchant/participation-requests",
			SwaggerPath: "/api/v1/merchant/participation-requests",
			Permission:  permission.MerchantParticipationsReadMerchant,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/merchant/participation-requests/" + uuid.NewString(),
			SwaggerPath: "/api/v1/merchant/participation-requests/{request_id}",
			Permission:  permission.MerchantParticipationsReadMerchant,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/merchant/participation/status",
			SwaggerPath: "/api/v1/merchant/participation/status",
			Permission:  permission.MerchantParticipationsReadMerchant,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/merchant/participation-requests",
			SwaggerPath: "/api/v1/admin/merchant/participation-requests",
			Permission:  permission.MerchantParticipationsReadAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/merchant/participation-requests",
			SwaggerPath: "/api/v1/admin/merchant/participation-requests",
			Permission:  permission.MerchantParticipationsSubmitAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/merchant/participation-requests/" + uuid.NewString(),
			SwaggerPath: "/api/v1/admin/merchant/participation-requests/{request_id}",
			Permission:  permission.MerchantParticipationsReadAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/merchant/participation-requests/" + uuid.NewString() + "/review",
			SwaggerPath: "/api/v1/admin/merchant/participation-requests/{request_id}/review",
			Permission:  permission.MerchantParticipationsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/merchant/participation-requests/" + uuid.NewString() + "/approve",
			SwaggerPath: "/api/v1/admin/merchant/participation-requests/{request_id}/approve",
			Permission:  permission.MerchantParticipationsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/merchant/participation-requests/" + uuid.NewString() + "/reject",
			SwaggerPath: "/api/v1/admin/merchant/participation-requests/{request_id}/reject",
			Permission:  permission.MerchantParticipationsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/merchant/participation-requests/" + uuid.NewString() + "/activate",
			SwaggerPath: "/api/v1/admin/merchant/participation-requests/{request_id}/activate",
			Permission:  permission.MerchantParticipationsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/merchant/participation-requests/" + uuid.NewString() + "/suspend",
			SwaggerPath: "/api/v1/admin/merchant/participation-requests/{request_id}/suspend",
			Permission:  permission.MerchantParticipationsManageAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/merchant/financing-eligibilities",
			SwaggerPath: "/api/v1/merchant/financing-eligibilities",
			Permission:  permission.MerchantFinancingEligibilitiesReadMerchant,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/merchant/financing-eligibilities",
			SwaggerPath: "/api/v1/merchant/financing-eligibilities",
			Permission:  permission.MerchantFinancingEligibilitiesRequestMerchant,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/merchant/purchase-channel-eligibilities",
			SwaggerPath: "/api/v1/merchant/purchase-channel-eligibilities",
			Permission:  permission.MerchantPurchaseChannelEligibilitiesReadMerchant,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/merchant/purchase-channel-eligibilities",
			SwaggerPath: "/api/v1/merchant/purchase-channel-eligibilities",
			Permission:  permission.MerchantPurchaseChannelEligibilitiesRequestMerchant,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/merchant/financing-eligibilities/" + uuid.NewString() + "/financing-plans/" + uuid.NewString() + "/approve",
			SwaggerPath: "/api/v1/admin/merchant/financing-eligibilities/{merchant_profile_id}/financing-plans/{financing_plan_id}/approve",
			Permission:  permission.MerchantFinancingEligibilitiesManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/merchant/financing-eligibilities/" + uuid.NewString() + "/financing-plans/" + uuid.NewString() + "/reject",
			SwaggerPath: "/api/v1/admin/merchant/financing-eligibilities/{merchant_profile_id}/financing-plans/{financing_plan_id}/reject",
			Permission:  permission.MerchantFinancingEligibilitiesManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/merchant/financing-eligibilities/" + uuid.NewString() + "/financing-plans/" + uuid.NewString() + "/suspend",
			SwaggerPath: "/api/v1/admin/merchant/financing-eligibilities/{merchant_profile_id}/financing-plans/{financing_plan_id}/suspend",
			Permission:  permission.MerchantFinancingEligibilitiesManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/merchant/financing-eligibilities/" + uuid.NewString() + "/financing-plans/" + uuid.NewString() + "/revoke",
			SwaggerPath: "/api/v1/admin/merchant/financing-eligibilities/{merchant_profile_id}/financing-plans/{financing_plan_id}/revoke",
			Permission:  permission.MerchantFinancingEligibilitiesManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/merchant/purchase-channel-eligibilities/" + uuid.NewString() + "/channels/pos/approve",
			SwaggerPath: "/api/v1/admin/merchant/purchase-channel-eligibilities/{merchant_profile_id}/channels/{purchase_channel}/approve",
			Permission:  permission.MerchantPurchaseChannelEligibilitiesManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/merchant/purchase-channel-eligibilities/" + uuid.NewString() + "/channels/pos/reject",
			SwaggerPath: "/api/v1/admin/merchant/purchase-channel-eligibilities/{merchant_profile_id}/channels/{purchase_channel}/reject",
			Permission:  permission.MerchantPurchaseChannelEligibilitiesManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/merchant/purchase-channel-eligibilities/" + uuid.NewString() + "/channels/pos/suspend",
			SwaggerPath: "/api/v1/admin/merchant/purchase-channel-eligibilities/{merchant_profile_id}/channels/{purchase_channel}/suspend",
			Permission:  permission.MerchantPurchaseChannelEligibilitiesManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/merchant/purchase-channel-eligibilities/" + uuid.NewString() + "/channels/pos/revoke",
			SwaggerPath: "/api/v1/admin/merchant/purchase-channel-eligibilities/{merchant_profile_id}/channels/{purchase_channel}/revoke",
			Permission:  permission.MerchantPurchaseChannelEligibilitiesManageAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/agreement-templates",
			SwaggerPath: "/api/v1/admin/agreement-templates",
			Permission:  permission.AgreementsReadAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/agreement-templates",
			SwaggerPath: "/api/v1/admin/agreement-templates",
			Permission:  permission.AgreementsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/agreement-templates/preview",
			SwaggerPath: "/api/v1/admin/agreement-templates/preview",
			Permission:  permission.AgreementsManageAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/agreement-templates/" + uuid.NewString(),
			SwaggerPath: "/api/v1/admin/agreement-templates/{template_id}",
			Permission:  permission.AgreementsReadAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/agreement-templates/" + uuid.NewString() + "/versions",
			SwaggerPath: "/api/v1/admin/agreement-templates/{template_id}/versions",
			Permission:  permission.AgreementsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/agreement-templates/" + uuid.NewString() + "/versions/1/publish",
			SwaggerPath: "/api/v1/admin/agreement-templates/{template_id}/versions/{version}/publish",
			Permission:  permission.AgreementsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/agreement-templates/" + uuid.NewString() + "/activate",
			SwaggerPath: "/api/v1/admin/agreement-templates/{template_id}/activate",
			Permission:  permission.AgreementsManageAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/agreements",
			SwaggerPath: "/api/v1/admin/agreements",
			Permission:  permission.AgreementsReadAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/merchant/acceptance-points/" + uuid.NewString() + "/activate",
			SwaggerPath: "/api/v1/merchant/acceptance-points/{acceptance_point_id}/activate",
			Permission:  permission.MerchantParticipationsSubmitMerchant,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/merchant/onboarding/status",
			SwaggerPath: "/api/v1/merchant/onboarding/status",
			Permission:  permission.MerchantParticipationsReadMerchant,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/merchant/onboarding/sales-channels",
			SwaggerPath: "/api/v1/merchant/onboarding/sales-channels",
			Permission:  permission.MerchantParticipationsReadMerchant,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/merchant/onboarding/draft/seal",
			SwaggerPath: "/api/v1/merchant/onboarding/draft/seal",
			Permission:  permission.MerchantParticipationsSubmitMerchant,
		},
		{
			Method:      http.MethodPut,
			GinPath:     "/api/v1/merchant/onboarding/draft/sales-channel",
			SwaggerPath: "/api/v1/merchant/onboarding/draft/sales-channel",
			Permission:  permission.MerchantParticipationsSubmitMerchant,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/merchant/onboarding/draft",
			SwaggerPath: "/api/v1/merchant/onboarding/draft",
			Permission:  permission.MerchantParticipationsSubmitMerchant,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/merchant/onboarding/draft",
			SwaggerPath: "/api/v1/merchant/onboarding/draft",
			Permission:  permission.MerchantParticipationsSubmitMerchant,
		},
		{
			Method:            http.MethodPost,
			GinPath:           "/api/v1/admin/merchant/onboarding/acceptance-points/eligibility",
			SwaggerPath:       "/api/v1/admin/merchant/onboarding/acceptance-points/eligibility",
			Permission:        permission.MerchantFinancingEligibilitiesManageAny,
			PermissionExample: permission.MerchantFinancingEligibilitiesManageAny.Code + "," + permission.MerchantPurchaseChannelEligibilitiesManageAny.Code,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/merchant/onboarding/acceptance-points/bind",
			SwaggerPath: "/api/v1/admin/merchant/onboarding/acceptance-points/bind",
			Permission:  permission.MerchantParticipationsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/master-agreements/" + uuid.NewString() + "/activate",
			SwaggerPath: "/api/v1/admin/master-agreements/{agreement_id}/activate",
			Permission:  permission.AgreementsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/master-agreements/issue",
			SwaggerPath: "/api/v1/admin/master-agreements/issue",
			Permission:  permission.AgreementsManageAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/merchant/master-agreements",
			SwaggerPath: "/api/v1/merchant/master-agreements",
			Permission:  permission.AgreementsReadMerchant,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/merchant/master-agreements/" + uuid.NewString() + "/accept",
			SwaggerPath: "/api/v1/merchant/master-agreements/{agreement_id}/accept",
			Permission:  permission.AgreementsAcceptMerchant,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/agreements/generate",
			SwaggerPath: "/api/v1/admin/agreements/generate",
			Permission:  permission.AgreementsManageAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/agreements/" + uuid.NewString(),
			SwaggerPath: "/api/v1/admin/agreements/{agreement_id}",
			Permission:  permission.AgreementsReadAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/agreements/" + uuid.NewString() + "/document",
			SwaggerPath: "/api/v1/admin/agreements/{agreement_id}/document",
			Permission:  permission.AgreementsReadAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/agreements/" + uuid.NewString() + "/artifact-inspection",
			SwaggerPath: "/api/v1/admin/agreements/{agreement_id}/artifact-inspection",
			Permission:  permission.AgreementsReadAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/agreements/" + uuid.NewString() + "/expire",
			SwaggerPath: "/api/v1/admin/agreements/{agreement_id}/expire",
			Permission:  permission.AgreementsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/agreements/" + uuid.NewString() + "/terminate",
			SwaggerPath: "/api/v1/admin/agreements/{agreement_id}/terminate",
			Permission:  permission.AgreementsManageAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/agreements/" + uuid.NewString() + "/activate",
			SwaggerPath: "/api/v1/admin/agreements/{agreement_id}/activate",
			Permission:  permission.AgreementsManageAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/signing-authorities",
			SwaggerPath: "/api/v1/admin/signing-authorities",
			Permission:  permission.SigningAuthoritiesReadAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/signing-authorities",
			SwaggerPath: "/api/v1/admin/signing-authorities",
			Permission:  permission.SigningAuthoritiesManageAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/signing-authorities/" + uuid.NewString(),
			SwaggerPath: "/api/v1/admin/signing-authorities/{signing_authority_id}",
			Permission:  permission.SigningAuthoritiesReadAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/signing-authorities/" + uuid.NewString() + "/document",
			SwaggerPath: "/api/v1/admin/signing-authorities/{signing_authority_id}/document",
			Permission:  permission.SigningAuthoritiesReadAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/signing-authorities/" + uuid.NewString() + "/validate",
			SwaggerPath: "/api/v1/admin/signing-authorities/{signing_authority_id}/{action}",
			Permission:  permission.SigningAuthoritiesReviewAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/merchant/agreements",
			SwaggerPath: "/api/v1/merchant/agreements",
			Permission:  permission.AgreementsReadMerchant,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/merchant/agreements/" + uuid.NewString(),
			SwaggerPath: "/api/v1/merchant/agreements/{agreement_id}",
			Permission:  permission.AgreementsReadMerchant,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/merchant/agreements/" + uuid.NewString() + "/document",
			SwaggerPath: "/api/v1/merchant/agreements/{agreement_id}/document",
			Permission:  permission.AgreementsReadMerchant,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/merchant/agreements/" + uuid.NewString() + "/accept",
			SwaggerPath: "/api/v1/merchant/agreements/{agreement_id}/accept",
			Permission:  permission.AgreementsAcceptMerchant,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString() + "/agreements",
			SwaggerPath: "/api/v1/admin/business-partners/{business_partner_id}/agreements",
			Permission:  permission.AgreementsReadAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString() + "/agreements/" + uuid.NewString(),
			SwaggerPath: "/api/v1/admin/business-partners/{business_partner_id}/agreements/{agreement_id}",
			Permission:  permission.AgreementsReadAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString() + "/agreements/" + uuid.NewString() + "/document",
			SwaggerPath: "/api/v1/admin/business-partners/{business_partner_id}/agreements/{agreement_id}/document",
			Permission:  permission.AgreementsReadAny,
		},
		{
			Method:      http.MethodPost,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString() + "/agreements/" + uuid.NewString() + "/accept",
			SwaggerPath: "/api/v1/admin/business-partners/{business_partner_id}/agreements/{agreement_id}/accept",
			Permission:  permission.AgreementsAcceptBusinessPartner,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/business-partners/" + uuid.NewString() + "/obligations",
			SwaggerPath: "/api/v1/admin/business-partners/{business_partner_id}/obligations",
			Permission:  permission.BusinessPartnersReadAny,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/business-partners/" + uuid.NewString() + "/obligations",
			SwaggerPath: "/api/v1/business-partners/{business_partner_id}/obligations",
			Permission:  permission.ObligationsReadBusinessPartner,
		},
		{
			Method: http.MethodPost,
			GinPath: "/api/v1/business-partners/" + uuid.NewString() +
				"/contracts/" + uuid.NewString() +
				"/installments/" + uuid.NewString() + "/pay",
			SwaggerPath: "/api/v1/business-partners/{business_partner_id}/contracts/{contract_id}/installments/{installment_id}/pay",
			Permission:  permission.PaymentsStartBusinessPartner,
		},
		{
			Method:      http.MethodGet,
			GinPath:     "/api/v1/admin/decisions/" + uuid.NewString() + "/reasons",
			SwaggerPath: "/api/v1/admin/decisions/{decision_id}/reasons",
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
		permission.DecisionsCreateOnBehalf,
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
		permission.MerchantPaymentLinksReadMerchant,
		permission.MerchantPaymentLinksManageMerchant,
		permission.CheckoutSessionsReadSelf,
		permission.CheckoutSessionsStartSelf,
		permission.MerchantsReadAny,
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
		permission.AgreementsAcceptBusinessPartner,
		permission.ObligationsReadBusinessPartner,
		permission.PaymentsStartBusinessPartner,
		permission.AgreementsAcceptMerchant,
		permission.AgreementsManageAny,
		permission.AgreementsReadAny,
		permission.AgreementsReadMerchant,
		permission.MerchantFinancingEligibilitiesManageAny,
		permission.MerchantFinancingEligibilitiesReadMerchant,
		permission.MerchantFinancingEligibilitiesRequestMerchant,
		permission.MerchantCommercialTermsProposeAny,
		permission.MerchantCommercialTermsReviewAny,
		permission.MerchantParticipationsManageAny,
		permission.MerchantParticipationsReadAny,
		permission.MerchantParticipationsReadMerchant,
		permission.MerchantParticipationsSubmitAny,
		permission.MerchantParticipationsSubmitMerchant,
		permission.MerchantPurchaseChannelEligibilitiesManageAny,
		permission.MerchantPurchaseChannelEligibilitiesReadMerchant,
		permission.MerchantPurchaseChannelEligibilitiesRequestMerchant,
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

// TestOnboardingAdvanceRequiresBothMerchantPermissions independently checks
// the second mandatory permission after verified workspace extraction.
func TestOnboardingAdvanceRequiresBothMerchantPermissions(t *testing.T) {
	cfg := noopTestConfig()
	app := testAppWithInfrastructure(t, cfg)
	usecases, err := app.NewUseCases()
	require.NoError(t, err)
	app.UseCases = usecases
	engine, err := cfg.NewGinEngine(app.Infrastructure.Trace, app.Infrastructure.Logger, app.Infrastructure.ErrorReporter)
	require.NoError(t, err)
	require.NoError(t, app.RegisterRoutes(engine))

	for _, action := range []string{"advance", "financing-plans"} {
		for _, grant := range []permission.Permission{permission.MerchantParticipationsReadMerchant, permission.MerchantParticipationsSubmitMerchant} {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/merchant/onboarding/applications/"+uuid.NewString()+"/"+action, http.NoBody)
			req.Header.Set(header.AuthSubjectID, uuid.NewString())
			req.Header.Set(header.AuthTenantID, uuid.NewString())
			req.Header.Set(header.AuthContextID, uuid.NewString())
			req.Header.Set(header.AuthMerchantID, uuid.NewString())
			req.Header.Set(header.AuthOutletScope, "ALL_OUTLETS")
			req.Header.Set(header.AuthOutletIDs, "[]")
			req.Header.Set(header.AuthPermissions, grant.Code)
			rr := httptest.NewRecorder()
			engine.ServeHTTP(rr, req)
			require.Equal(t, http.StatusForbidden, rr.Code)
		}
	}
}
