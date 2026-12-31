package policymanagementrs

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
	"github.com/stretchr/testify/require"
)

// comparePolicyInput records the pre-refactor JSON contract as the Core type
// and verifies the new transport DTO maps to precisely the same value.
func comparePolicyInput[T any, R any](t *testing.T, mapper func(R) T, samples ...string) {
	t.Helper()
	for _, sample := range samples {
		var before T
		oldDecoder := json.NewDecoder(strings.NewReader(sample))
		oldDecoder.DisallowUnknownFields()
		oldErr := oldDecoder.Decode(&before)
		var request R
		newSample := sample
		switch any(request).(type) {
		case definitionRequest:
			newSample = strings.NewReplacer(`"id":`, `"policy_id":`, `"family":`, `"family_code":`).Replace(sample)
		case versionRequest:
			newSample = strings.ReplaceAll(sample, `"id":`, `"policy_version_id":`)
		case assignmentRequest:
			newSample = strings.NewReplacer(`"id":`, `"assignment_id":`, `"version_id":`, `"policy_version_id":`).Replace(sample)
		case reorderRequest:
			newSample = strings.NewReplacer(`"family":`, `"family_code":`, `"replacement_id":`, `"replacement_assignment_id":`).Replace(sample)
		case runtimeSimulationRequest:
			newSample = strings.NewReplacer(`"Type":`, `"type":`, `"ID":`, `"id":`).Replace(sample)
		}
		newDecoder := json.NewDecoder(strings.NewReader(newSample))
		newDecoder.DisallowUnknownFields()
		newErr := newDecoder.Decode(&request)
		require.Equal(t, oldErr == nil, newErr == nil, "sample: %s", sample)
		if oldErr == nil {
			require.Equal(t, before, mapper(request), "sample: %s", sample)
		}
	}
}
func TestPolicyTransportPreservesInputContract(t *testing.T) {
	common := []string{"{}", "null", "", "{", "{\"unexpected\":true}"}
	comparePolicyInput(t, toDefinitionInput, append(common, "{\"id\":\"00000000-0000-0000-0000-000000000001\",\"family\":\"checkout\",\"code\":\"abc\",\"name\":\"test\"}", "{\"id\":\"broken\"}")...)
	comparePolicyInput(t, toVersionInput, append(common, "{\"configuration\":{\"amount\":18446744073709551615},\"conditions\":null,\"expected_revision\":1}", "{\"version\":9223372036854775808}")...)
	comparePolicyInput(t, toPublishInput, append(common, "{\"expected_revision\":0,\"reason\":\"x\"}")...)
	comparePolicyInput(t, toAssignmentInput, append(common, "{\"valid_from\":\"2026-01-01T00:00:00Z\",\"valid_until\":null}", "{\"valid_from\":\"invalid\"}")...)
	comparePolicyInput(t, toExpireInput, append(common, "{\"valid_until\":\"2026-01-01T00:00:00Z\",\"reason\":\"x\"}")...)
	comparePolicyInput(t, toReorderInput, append(common, "{\"items\":null}", "{\"items\":[]}", "{\"items\":[{\"priority\":2}]}", "{\"items\":[{\"unknown\":1}]}")...)
	comparePolicyInput(t, toValidateInput, append(common, "{\"configuration\":null,\"conditions\":{}}")...)
	comparePolicyInput(t, toSimulationInput, append(common, "{\"declaration\":{\"max_amount_minor\":18446744073709551615,\"max_tenure_months\":2,\"currency\":\"IRR\"}}", "{\"declaration\":{\"max_amount_minor\":18446744073709551616}}")...)
	comparePolicyInput(t, toRuntimeSimulationInput, append(common, "{\"scopes\":null,\"draft\":null}", "{\"scopes\":[],\"draft\":{}}", "{\"scopes\":[{\"Type\":\"global\",\"ID\":\"*\"}],\"draft\":{\"priority\":1,\"configuration\":{}}}", "{\"draft\":{\"unknown\":true}}")...)
	// Ensure the exact legacy input is the expected mapped type, not a surrogate.
	var _ policymanagementuc.DefinitionInput = toDefinitionInput(definitionRequest{})
}

func TestPolicyResponseProjectionPreservesWire(t *testing.T) {
	var legacy policymanagementuc.RuntimeSimulationResult
	legacy.Family = "checkout"
	legacy.Matched = []policymanagementuc.SimulationExamined{}
	legacy.Selected = []policymanagementuc.SimulationExamined{{Scope: "global", Status: "active", Draft: true}}
	legacy.Outputs = []policymanagementuc.SimulationOutput{{AssignmentID: "test", Output: json.RawMessage("{\"amount\":18446744073709551615}")}}
	for _, out := range []policymanagementuc.RuntimeSimulationResult{{}, legacy} {
		before, err := json.Marshal(out)
		require.NoError(t, err)
		after, err := json.Marshal(toRuntimeSimulationResultResponse(out))
		require.NoError(t, err)
		require.JSONEq(t, strings.ReplaceAll(string(before), `"family":`, `"family_code":`), string(after))
	}
	var result policymanagementuc.SimulationResult
	result.Configuration = json.RawMessage("{\"decimal\":1.25}")
	result.Examined = []policymanagementuc.SimulationCandidate{{Reference: "p", Matched: true, Reason: "same"}}
	before, err := json.Marshal(result)
	require.NoError(t, err)
	after, err := json.Marshal(toSimulationResultResponse(result))
	require.NoError(t, err)
	require.JSONEq(t, strings.ReplaceAll(string(before), `"family":`, `"family_code":`), string(after))
}

// Assert bytes, not JSONEq's floating-point number comparison: large IRR
// amounts and RawMessage nested values must retain their exact digits.
func TestRuntimeSimulationTransportPreservesRawBytes(t *testing.T) {
	const body = `{"facts":{"amount":18446744073709551615},"draft":{"scope":"global","subject_id":"*","priority":1,"configuration":{"amount":18446744073709551615},"conditions":null}}`
	var old policymanagementuc.RuntimeSimulationInput
	var dto runtimeSimulationRequest
	require.NoError(t, json.Unmarshal([]byte(body), &old))
	require.NoError(t, json.Unmarshal([]byte(body), &dto))
	before, err := json.Marshal(old)
	require.NoError(t, err)
	after, err := json.Marshal(toRuntimeSimulationInput(dto))
	require.NoError(t, err)
	require.Equal(t, before, after)
	require.Equal(t, "18446744073709551615", string(old.Facts["amount"]))
	require.Equal(t, `{"amount":18446744073709551615}`, string(old.Draft.Configuration))
	require.Equal(t, "null", string(old.Draft.Conditions))
	const raw = `{"amount":18446744073709551615,"decimal":1.25}`
	result := policymanagementuc.RuntimeSimulationResult{Output: json.RawMessage(raw), Outputs: []policymanagementuc.SimulationOutput{{AssignmentID: "candidate", Output: json.RawMessage(raw)}}}
	before, err = json.Marshal(result)
	require.NoError(t, err)
	after, err = json.Marshal(toRuntimeSimulationResultResponse(result))
	require.NoError(t, err)
	require.Equal(t, strings.ReplaceAll(string(before), `"family":`, `"family_code":`), string(after))
	require.Contains(t, string(after), raw)
}

func TestFixedPolicyJSONMemberNames(t *testing.T) {
	raw, err := json.Marshal(termsResponse{
		Limits: merchantSelfDeclarationResponse{MaxAmountMinor: 18446744073709551615},
	})
	require.NoError(t, err)

	var object map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &object))
	for _, field := range []string{"limits", "funding_models", "settlement_models", "currencies", "risk_tier", "jurisdiction", "credit_kinds"} {
		require.Contains(t, object, field)
	}

	require.NotContains(t, object, "Limits")
	var limits map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(object["limits"], &limits))
	require.Equal(t, "18446744073709551615", string(limits["max_amount_minor"]))
	require.NotContains(t, limits, "MaxAmountMinor")

	var scope runtimeScopeRequest
	require.NoError(t, json.Unmarshal([]byte(`{"type":"global","id":"*"}`), &scope))
	raw, err = json.Marshal(scope)
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"global","id":"*"}`, string(raw))
}
