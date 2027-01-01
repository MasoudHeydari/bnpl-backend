package bootstrap

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestHTTPNamingContract independently checks the committed public schema,
// including actual path parameter names and fixed JSON property names.
func TestHTTPNamingContract(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile(filepath.Join(moduleRoot(t), "gen", "swagger", "swagger.json"))
	require.NoError(t, err)

	var spec struct {
		Paths       map[string]map[string]swaggerOperationDoc `json:"paths"`
		Definitions map[string]struct {
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"definitions"`
	}
	require.NoError(t, json.Unmarshal(data, &spec))
	placeholder := regexp.MustCompile(`\{([^}]+)\}`)
	snake := regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	for path, operations := range spec.Paths {
		var expected []string
		for _, match := range placeholder.FindAllStringSubmatch(path, -1) {
			require.Regexp(t, snake, match[1], path)
			expected = append(expected, match[1])
		}
		for method, operation := range operations {
			var names []string
			for _, parameter := range operation.Parameters {
				if parameter.In == "path" {
					require.True(t, parameter.Required, "%s %s", method, path)
					names = append(names, parameter.Name)
				}

				if parameter.In == "query" {
					require.Regexp(t, snake, parameter.Name, "%s %s", method, path)
				}
			}
			require.ElementsMatch(t, expected, names, "%s %s", method, path)
		}
	}
	// Opaque tokens and UUIDs are distinct public concepts even though both
	// serialize as JSON strings.
	for path := range spec.Paths {
		if strings.HasPrefix(path, "/api/v1/partner/checkout-sessions/{") ||
			strings.HasPrefix(path, "/api/v1/checkout-sessions/{") {
			require.Contains(t, path, "{checkout_session_token}")
		}

		if strings.HasPrefix(path, "/api/v1/payment-links/{") {
			require.Contains(t, path, "{payment_link_token}")
		}

		if strings.HasPrefix(path, "/api/v1/payment-links/") && strings.Contains(path, "/checkout-sessions/{") {
			require.Contains(t, path, "{checkout_session_token}")
		}
	}

	for _, schema := range []string{
		"checkoutsessionrs.CancelResponseSchema",
		"checkoutsessionrs.HostedConfirmationStatusResponseSchema",
		"checkoutsessionrs.HostedExternalConfirmResponseSchema",
		"checkoutsessionrs.HostedExternalGetResponseSchema",
		"checkoutsessionrs.HostedExternalOTPResponseSchema",
		"checkoutsessionrs.PartnerCreateResponseSchema",
		"checkoutsessionrs.SelectCreditKindResponseSchema",
		"checkoutsessionrs.StatusResponseSchema",
		"checkoutsessionrs.VerifyByMerchantResponseSchema",
		"checkoutsessionrs.selectSelectionResponse",
		"paymentlinkrs.confirmResponse",
		"paymentlinkrs.createCheckoutSessionResponse",
		"paymentlinkrs.getCheckoutSessionResponse",
		"paymentlinkrs.selectSelectionResponse",
	} {
		definition, ok := spec.Definitions[schema]
		require.True(t, ok, schema)
		require.Contains(t, definition.Properties, "checkout_session_token", schema)
		require.NotContains(t, definition.Properties, "checkout_session_id", schema)
	}

	for _, schema := range []string{"merchantpaymentlinkrs.CreateResponseSchema", "merchantpaymentlinkrs.RotateResponseSchema"} {
		definition, ok := spec.Definitions[schema]
		require.True(t, ok, schema)
		require.Contains(t, definition.Properties, "payment_link_token", schema)
		require.NotContains(t, definition.Properties, "public_token", schema)
	}

	for _, path := range []string{
		"/api/v1/admin/financing-plans/{financing_plan_id}/versions/{financing_plan_version_id}",
		"/api/v1/admin/policies/{policy_id}/versions/{policy_version_id}",
		"/api/v1/admin/signing-authorities/{signing_authority_id}",
	} {
		require.Contains(t, spec.Paths, path)
	}

	for _, path := range []string{
		"/api/v1/merchant/onboarding/status",
		"/api/v1/merchant/onboarding/draft",
	} {
		operation, ok := spec.Paths[path]["get"]
		require.True(t, ok, path)
		var queryNames []string
		for _, parameter := range operation.Parameters {
			if parameter.In == "query" {
				queryNames = append(queryNames, parameter.Name)
			}
		}
		require.Contains(t, queryNames, "application_id", path)
		require.NotContains(t, queryNames, "draft_id", path)
	}

	for _, action := range []string{"approve", "reject", "suspend", "revoke"} {
		for _, path := range []string{
			"/api/v1/admin/merchants/{merchant_profile_id}/financing-plans/{financing_plan_id}/eligibility/" + action,
			"/api/v1/admin/merchants/{merchant_profile_id}/purchase-channels/{purchase_channel}/eligibility/" + action,
		} {
			require.Contains(t, spec.Paths[path], "post", path)
		}
	}

	for schema, definition := range spec.Definitions {
		for field := range definition.Properties {
			require.Regexp(t, snake, field, schema)
		}
	}

	for schema, fields := range map[string][]string{
		"checkoutprojection.PaymentSchema":                           {"id", "status", "amount_minor", "currency", "next_action"},
		"repaymentbatchrs.CreateRepaymentRequestSchema":              {"installment_ids"},
		"checkoutsessionrs.CreatePartnerRequestSchema":               {"external_outlet_id", "customer_phone_number", "return_destination_name"},
		"checkoutsessionrs.HostedExternalConfirmRequestSchema":       {"expected_evaluation_generation", "otp_code"},
		"checkoutprojection.SepRetryRequest":                         {"retry_confirmed"},
		"policymanagementrs.DefinitionRequestSchema":                 {"policy_id", "family_code"},
		"policymanagementrs.AssignmentRequestSchema":                 {"assignment_id", "policy_version_id"},
		"policymanagementrs.termsResponse":                           {"limits", "funding_models", "settlement_models", "risk_tier", "credit_kinds"},
		"businesspartnerrs.PayObligationRequestSchema":               {"payment_channel"},
		"businesspartnerrs.obligationPaymentAttemptResponse":         {"payment_channel"},
		"merchantsettlementrs.adminSettlementInstallmentResponse":    {"claim_owner_id", "claim_expires_at", "payout_review_required"},
		"merchantsettlementrs.merchantSettlementInstallmentResponse": {"payout_review_required"},
		"merchantterminalrs.GetResponseSchema":                       {"retiring_credential"},
		"merchantterminalrs.RotateResponseSchema":                    {"retiring_credential"},
		"merchantpaymentlinkrs.RotateResponseSchema":                 {"retiring_payment_link"},
		"serdser.KeysetPaginationMeta":                               {"returned_count"},
		"serdser.PaginationMeta":                                     {"returned_count"},
		"checkoutsessionrs.ReturnDestinationResponseSchema":          {"return_destination_name"},
		"serdser.SuccessMeta":                                        {"http_status_code"},
	} {
		definition, ok := spec.Definitions[schema]
		require.True(t, ok, schema)
		for _, field := range fields {
			require.Contains(t, definition.Properties, field, schema)
		}
	}
}
