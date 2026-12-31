//go:build integration

package policymanagementuc_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/policymanagementrs"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	reminderv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/repaymentreminder/v1"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

func TestPostgreSQLPolicyMaker_RuntimeSimulationHTTP(t *testing.T) {
	f := newPolicyFixture(t)
	_, version := f.newPublished(t, reminderv1.FamilyCode, reminderConfig)
	saved := f.mustActivate(
		t,
		version,
		"global",
		"*",
		1,
	)
	before := f.scalar(t, "SELECT count(*) FROM decisions")
	router := gin.New()
	policymanagementrs.Register(router.Group("/api/v1"), f.uc)
	route := "/api/v1/admin/policies/families/" + reminderv1.FamilyCode + "/simulate-runtime"
	newRequest := func(body string) *http.Request {
		req := httptest.NewRequest(http.MethodPost, route, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		return req.WithContext(permission.WithAuthContext(req.Context(), permission.AuthContext{Permissions: []string{permission.PoliciesManageAny.String()}}))
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, newRequest(`{}`))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var envelope struct {
		Data struct {
			FamilyCode string                                  `json:"family_code"`
			Selected   []policymanagementuc.SimulationExamined `json:"selected"`
			Output     json.RawMessage                         `json:"output"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &envelope))
	require.Equal(t, reminderv1.FamilyCode, envelope.Data.FamilyCode)
	require.Len(t, envelope.Data.Selected, 1)
	require.Equal(t, saved.ID.String(), envelope.Data.Selected[0].AssignmentID)
	require.Equal(t, "selected", envelope.Data.Selected[0].Status)
	require.Equal(t, "v1", envelope.Data.Selected[0].EvaluatorVersion)
	require.JSONEq(t, reminderConfig, string(envelope.Data.Output))
	response = httptest.NewRecorder()
	router.ServeHTTP(response, newRequest(`{"draft":{"scope":"global","subject_id":"elsewhere","priority":0,"configuration":{"pre_due_hour":9,"due_today_hour":10,"grace_hour":11}}}`))
	require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
	require.Equal(t, before, f.scalar(t, "SELECT count(*) FROM decisions"))
}
