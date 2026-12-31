package merchantcommercialtermsrs

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantcommercialtermsuc"
)

type stubCommands struct {
	proposal *merchantcommercialtermsuc.ProposeInput
	review   *merchantcommercialtermsuc.ReviewInput
	result   merchantcommercialtermsuc.Output
	err      error
}

func (s *stubCommands) Propose(
	_ context.Context,
	in merchantcommercialtermsuc.ProposeInput,
) (merchantcommercialtermsuc.Output, error) {
	s.proposal = &in

	return s.result, s.err
}

func (s *stubCommands) Review(
	_ context.Context,
	in merchantcommercialtermsuc.ReviewInput,
) (merchantcommercialtermsuc.Output, error) {
	s.review = &in

	return s.result, s.err
}

func TestCommercialTermsRequiresSeparateTrustedGrants(t *testing.T) {
	t.Parallel()

	const genericPolicyGrant = "bnpl:policies:manage:any"
	newProposal := permission.MerchantCommercialTermsProposeAny.Code
	reviewProposal := permission.MerchantCommercialTermsReviewAny.Code
	for _, tc := range []struct {
		name      string
		grant     string
		reviewing bool
		want      int
	}{
		{"missing auth", "", false, http.StatusUnauthorized},
		{"proposer cannot review", newProposal, true, http.StatusForbidden},
		{"reviewer cannot propose", reviewProposal, false, http.StatusForbidden},
		{"generic policy grant cannot propose", genericPolicyGrant, false, http.StatusForbidden},
		{"generic policy grant cannot review", genericPolicyGrant, true, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stub, engine, ids := setupRoutes()
			path := ids.proposalPath()
			body := ids.proposalBody()
			if tc.reviewing {
				path = ids.reviewPath()
				body = ids.reviewBody("true")
			}

			response := postCommand(
				t,
				engine,
				ids,
				path,
				body,
				tc.grant,
			)
			require.Equal(t, tc.want, response.Code)
			require.Nil(t, stub.proposal)
			require.Nil(t, stub.review)
		})
	}
}

func TestProposalAuthorityComesFromContextAndReplayPreservesReceipt(t *testing.T) {
	t.Parallel()

	stub, engine, ids := setupRoutes()
	code := permission.MerchantCommercialTermsProposeAny.Code
	response := postCommand(
		t,
		engine,
		ids,
		ids.proposalPath(),
		ids.proposalBody(),
		code,
	)
	require.Equal(t, http.StatusCreated, response.Code)
	require.NotNil(t, stub.proposal)
	require.Equal(t, ids.subject.String(), stub.proposal.Auth.SubjectID.String())
	require.Equal(t, ids.tenant.String(), stub.proposal.Auth.TenantID.String())
	require.Equal(t, ids.authContext.String(), stub.proposal.Auth.ContextID.String())
	require.Equal(t, ids.profile, stub.proposal.MerchantProfileID.UUID())
	require.Equal(t, ids.command, stub.proposal.CommandID)
	require.Equal(t, ids.agreement, stub.proposal.AgreementID.UUID())
	require.Equal(t, ids.planVersion, stub.proposal.FinancingPlanVersionID.UUID())
	require.Equal(t, model.OnlinePurchaseChannel, stub.proposal.Channel)
	require.EqualValues(t, 9000000, stub.proposal.Terms.MaxAmountMinor)
	require.Contains(t, response.Body.String(), "MERCHANT_COMMERCIAL_TERMS_PROPOSED")

	stub.result.Replayed = true
	response = postCommand(
		t,
		engine,
		ids,
		ids.proposalPath(),
		ids.proposalBody(),
		code,
	)
	require.Equal(t, http.StatusOK, response.Code)
	require.Contains(t, response.Body.String(), ids.proposal.String())
	require.Contains(t, response.Body.String(), `"replayed":true`)
}

func TestReviewFalseIsExplicitAndAuthDenialCannotBeOverridden(t *testing.T) {
	t.Parallel()

	stub, engine, ids := setupRoutes()
	code := permission.MerchantCommercialTermsReviewAny.Code
	response := postCommand(
		t,
		engine,
		ids,
		ids.reviewPath(),
		ids.reviewBody(""),
		code,
	)
	require.Equal(t, http.StatusUnprocessableEntity, response.Code)
	require.Nil(t, stub.review)

	response = postCommand(
		t,
		engine,
		ids,
		ids.reviewPath(),
		ids.reviewBody("false"),
		code,
	)
	require.Equal(t, http.StatusOK, response.Code)
	require.NotNil(t, stub.review)
	require.False(t, stub.review.Approve)
	require.Equal(t, ids.profile, stub.review.MerchantProfileID.UUID())
	require.Equal(t, ids.proposal, stub.review.ProposalID.UUID())
	require.Equal(t, ids.subject.String(), stub.review.Auth.SubjectID.String())
	require.Contains(t, response.Body.String(), "MERCHANT_COMMERCIAL_TERMS_REVIEWED")

	stub.err = cerr.Forbidden(nil)
	response = postCommand(
		t,
		engine,
		ids,
		ids.reviewPath(),
		ids.reviewBody("true"),
		code,
	)
	require.Equal(t, http.StatusForbidden, response.Code)
}

func TestCommercialTermsRejectsIdentityOverridesAndAmbiguousPayload(t *testing.T) {
	t.Parallel()

	stub, engine, ids := setupRoutes()
	code := permission.MerchantCommercialTermsReviewAny.Code
	body := ids.reviewBody("true")
	for _, input := range []string{
		strings.TrimSuffix(body, "}") + fmt.Sprintf(`,"subject_id":%q}`, uuid.NewString()),
		body + " " + body,
	} {
		response := postCommand(
			t,
			engine,
			ids,
			ids.reviewPath(),
			input,
			code,
		)
		require.Equal(t, http.StatusBadRequest, response.Code)
		require.Nil(t, stub.review)
	}

	invalid := strings.Replace(ids.reviewPath(), ids.proposal.String(), "not-a-proposal-uuid", 1)
	response := postCommand(
		t,
		engine,
		ids,
		invalid,
		body,
		code,
	)
	require.Equal(t, http.StatusBadRequest, response.Code)
	require.Nil(t, stub.review)
}

type testIDs struct {
	profile, proposal, command, agreement, planVersion uuid.UUID
	subject, tenant, authContext                       uuid.UUID
}

func setupRoutes() (*stubCommands, *gin.Engine, testIDs) {
	ids := testIDs{
		profile:     uuid.New(),
		proposal:    uuid.New(),
		command:     uuid.New(),
		agreement:   uuid.New(),
		planVersion: uuid.New(),
		subject:     uuid.New(),
		tenant:      uuid.New(),
		authContext: uuid.New(),
	}
	stub := &stubCommands{
		result: merchantcommercialtermsuc.Output{
			MerchantProfileID: model.MerchantProfileID(ids.profile),
			ProposalID:        model.DecisionID(ids.proposal),
			DecisionID:        model.DecisionID(ids.proposal),
			Status:            "pending",
		},
	}
	engine := gin.New()
	register(engine.Group("/api/v1", middleware.AuthContext().Attach()), &resource{uc: stub})

	return stub, engine, ids
}

func (ids testIDs) proposalPath() string {
	return "/api/v1" + strings.Replace(proposalRoute, ":merchant_profile_id", ids.profile.String(), 1)
}

func (ids testIDs) reviewPath() string {
	return ids.proposalPath() + "/" + ids.proposal.String() + "/review"
}

func (ids testIDs) proposalBody() string {
	return fmt.Sprintf(
		`{"command_id":%q,"agreement_id":%q,"financing_plan_version_id":%q,"purchase_channel":"online",`+
			`"terms":{"funding_models":["platform_funded"],"settlement_models":["direct"],"currencies":["IRR"],`+
			`"risk_tier":"low","max_purchase_amount_minor":9000000,"currency":"IRR","max_tenure_months":4},`+
			`"reason":"approved operator procedure"}`,
		ids.command.String(),
		ids.agreement.String(),
		ids.planVersion.String(),
	)
}

func (ids testIDs) reviewBody(approve string) string {
	suffix := ""
	if approve != "" {
		suffix = `,"approve":` + approve
	}

	return fmt.Sprintf(`{"command_id":%q,"reason":"document checks completed"%s}`, ids.command.String(), suffix)
}

func postCommand(
	t *testing.T,
	engine *gin.Engine,
	ids testIDs,
	path string,
	body string,
	grant string,
) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if grant != "" {
		req.Header.Set(header.AuthSubjectID, ids.subject.String())
		req.Header.Set(header.AuthTenantID, ids.tenant.String())
		req.Header.Set(header.AuthContextID, ids.authContext.String())
		req.Header.Set(header.AuthPermissions, grant)
	}

	response := httptest.NewRecorder()
	engine.ServeHTTP(response, req)

	return response
}
