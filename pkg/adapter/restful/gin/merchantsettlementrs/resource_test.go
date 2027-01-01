package merchantsettlementrs

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantsettlementuc"
)

type adjustmentSummaryFixture struct {
	repo.MerchantSettlementAdjustmentTxQueryer
}

func (f adjustmentSummaryFixture) Tx(repo.Tx) repo.MerchantSettlementAdjustmentTxQueryer {
	return f
}

func (f adjustmentSummaryFixture) SummaryByPlanID(context.Context, model.MerchantSettlementPlanID) (model.MerchantSettlementAdjustmentSummary, error) {
	return model.MerchantSettlementAdjustmentSummary{}, nil
}

type routeHarness struct {
	engine *gin.Engine

	commissionQ  *mock.MerchantCommissionTxQueryer
	planQ        *mock.MerchantSettlementPlanTxQueryer
	installmentQ *mock.MerchantSettlementInstallmentTxQueryer
	contractQ    *mock.ContractTxQueryer
	profileQ     *mock.MerchantProfileTxQueryer
}

func newRouteHarness(t *testing.T, perms ...permission.Permission) *routeHarness {
	t.Helper()

	gin.SetMode(gin.TestMode)

	pool := mock.NewPool(t)
	conn := mock.NewConn(t)
	tx := mock.NewTx(t)
	conn.EXPECT().
		ReadSnapshot(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, fn repo.TxHandler) error {
			return fn(ctx, tx)
		}).
		Maybe()

	pool.EXPECT().
		Conn(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, fn repo.ConnHandler) error {
			return fn(ctx, conn)
		}).
		Maybe()

	commission := mock.NewMerchantCommission(t)
	plan := mock.NewMerchantSettlementPlan(t)
	installment := mock.NewMerchantSettlementInstallment(t)
	contract := mock.NewContract(t)
	profile := mock.NewMerchantProfile(t)

	h := &routeHarness{
		commissionQ:  mock.NewMerchantCommissionTxQueryer(t),
		planQ:        mock.NewMerchantSettlementPlanTxQueryer(t),
		installmentQ: mock.NewMerchantSettlementInstallmentTxQueryer(t),
		contractQ:    mock.NewContractTxQueryer(t),
		profileQ:     mock.NewMerchantProfileTxQueryer(t),
	}

	commission.EXPECT().Tx(tx).Return(h.commissionQ).Maybe()
	plan.EXPECT().Tx(tx).Return(h.planQ).Maybe()
	installment.EXPECT().Tx(tx).Return(h.installmentQ).Maybe()
	contract.EXPECT().Tx(tx).Return(h.contractQ).Maybe()
	profile.EXPECT().Tx(tx).Return(h.profileQ).Maybe()

	reader, err := merchantsettlementuc.NewReader(
		pool,
		commission,
		plan,
		installment,
		adjustmentSummaryFixture{},
		contract,
		profile,
	)
	require.NoError(t, err)

	h.engine = newEngine(reader, perms...)

	return h
}

func newEngine(reader *merchantsettlementuc.Reader, perms ...permission.Permission) *gin.Engine {
	codes := make([]string, 0, len(perms))
	for _, perm := range perms {
		codes = append(codes, perm.Code)
	}

	engine := gin.New()
	api := engine.Group("/api/v1", func(c *gin.Context) {
		ctx := permission.WithAuthContext(c.Request.Context(), permission.AuthContext{Permissions: codes})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})
	Register(api, reader)

	return engine
}

type testResponse struct {
	status int
	body   map[string]any
}

func (h *routeHarness) get(t *testing.T, path string, merchant *workspaceHeaders) testResponse {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, path, nil)
	if merchant != nil {
		req.Header.Set(header.AuthMerchantID, merchant.merchantID)
		req.Header.Set(header.AuthOutletScope, merchant.scope)
		req.Header.Set(header.AuthOutletIDs, merchant.outletIDs)
	}

	rec := httptest.NewRecorder()
	h.engine.ServeHTTP(rec, req)

	var body map[string]any
	if rec.Body.Len() > 0 {
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	}

	return testResponse{status: rec.Code, body: body}
}

type workspaceHeaders struct {
	merchantID string
	scope      string
	outletIDs  string
}

func allOutlets(merchantID model.ExternalMerchantID) *workspaceHeaders {
	return &workspaceHeaders{merchantID: merchantID.String(), scope: "ALL_OUTLETS", outletIDs: "[]"}
}

func selectedOutlets(merchantID model.ExternalMerchantID) *workspaceHeaders {
	return &workspaceHeaders{
		merchantID: merchantID.String(),
		scope:      "SELECTED_OUTLETS",
		outletIDs:  `["` + uuid.NewString() + `"]`,
	}
}

func data(t *testing.T, resp testResponse) map[string]any {
	t.Helper()

	payload, ok := resp.body["data"].(map[string]any)
	require.True(t, ok, "response has no data object: %v", resp.body)

	return payload
}

func TestRegister_NilReaderRegistersNothing(t *testing.T) {
	t.Parallel()

	engine := newEngine(nil, permission.MerchantCommissionsReadAny)
	req := httptest.NewRequest(
		http.MethodGet,
		"/api/v1/admin/contracts/"+uuid.NewString()+"/merchant-commission",
		nil,
	)
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)

	require.Equal(t, http.StatusNotFound, rec.Code)
}

func TestAdminRoutes_RequireAnyPermission(t *testing.T) {
	t.Parallel()

	contractID := uuid.NewString()

	for _, tc := range []struct {
		name  string
		path  string
		perms []permission.Permission
	}{
		{
			name:  "commission without permission",
			path:  "/api/v1/admin/contracts/" + contractID + "/merchant-commission",
			perms: []permission.Permission{permission.MerchantSettlementsReadAny},
		},
		{
			name:  "plan without permission",
			path:  "/api/v1/admin/contracts/" + contractID + "/merchant-settlement-plan",
			perms: []permission.Permission{permission.MerchantCommissionsReadAny},
		},
		{
			name:  "commission with merchant permission only",
			path:  "/api/v1/admin/contracts/" + contractID + "/merchant-commission",
			perms: []permission.Permission{permission.MerchantCommissionsReadMerchant},
		},
		{
			name:  "plan with merchant permission only",
			path:  "/api/v1/admin/contracts/" + contractID + "/merchant-settlement-plan",
			perms: []permission.Permission{permission.MerchantSettlementsReadMerchant},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			h := newRouteHarness(t, tc.perms...)
			require.Equal(t, http.StatusForbidden, h.get(t, tc.path, nil).status)
		})
	}
}

func TestMerchantRoutes_RequireMerchantPermissionAndWideScope(t *testing.T) {
	t.Parallel()

	merchantID := model.ExternalMerchantID(uuid.New())
	contractID := uuid.NewString()
	commissionPath := "/api/v1/merchant/contracts/" + contractID + "/commission"
	planPath := "/api/v1/merchant/contracts/" + contractID + "/settlement-plan"

	t.Run("admin permission is not enough", func(t *testing.T) {
		t.Parallel()

		h := newRouteHarness(t, permission.MerchantCommissionsReadAny, permission.MerchantSettlementsReadAny)
		require.Equal(t, http.StatusForbidden, h.get(t, commissionPath, allOutlets(merchantID)).status)
		require.Equal(t, http.StatusForbidden, h.get(t, planPath, allOutlets(merchantID)).status)
	})

	t.Run("outlet scoped grant is denied", func(t *testing.T) {
		t.Parallel()

		h := newRouteHarness(t, permission.MerchantCommissionsReadMerchant, permission.MerchantSettlementsReadMerchant)
		require.Equal(t, http.StatusForbidden, h.get(t, commissionPath, selectedOutlets(merchantID)).status)
		require.Equal(t, http.StatusForbidden, h.get(t, planPath, selectedOutlets(merchantID)).status)
	})

	t.Run("missing workspace headers are rejected", func(t *testing.T) {
		t.Parallel()

		h := newRouteHarness(t, permission.MerchantCommissionsReadMerchant)
		resp := h.get(t, commissionPath, nil)
		require.GreaterOrEqual(t, resp.status, http.StatusBadRequest)
		require.Less(t, resp.status, http.StatusInternalServerError)
	})
}

func TestAdminGetCommission_ReturnsFullView(t *testing.T) {
	t.Parallel()

	h := newRouteHarness(t, permission.MerchantCommissionsReadAny)
	contractID := model.ContractID(uuid.New())

	h.contractQ.EXPECT().
		GetByID(testifymock.Anything, contractID).
		Return(model.Contract{ID: contractID}, nil)
	h.commissionQ.EXPECT().
		GetByContractID(testifymock.Anything, contractID).
		Return(model.MerchantCommission{
			ID:                    model.MerchantCommissionID(uuid.New()),
			ContractID:            contractID,
			MerchantProfileID:     model.MerchantProfileID(uuid.New()),
			PolicyID:              "policy-1",
			PolicyVersion:         "3",
			CommissionAmountMinor: 2_500_000,
			Status:                model.AssessedMerchantCommissionStatus,
		}, nil)

	resp := h.get(t, "/api/v1/admin/contracts/"+contractID.String()+"/merchant-commission", nil)
	require.Equal(t, http.StatusOK, resp.status)

	payload := data(t, resp)
	require.Equal(t, "policy-1", payload["policy_id"])
	require.Equal(t, "3", payload["policy_version"])
	require.Contains(t, payload, "merchant_profile_id")
	require.Equal(t, map[string]any{}, payload["metadata"])
}

func TestAdminGetCommission_InvalidContractID(t *testing.T) {
	t.Parallel()

	h := newRouteHarness(t, permission.MerchantCommissionsReadAny)
	resp := h.get(t, "/api/v1/admin/contracts/not-a-uuid/merchant-commission", nil)
	require.Equal(t, http.StatusUnprocessableEntity, resp.status)
}

func TestAdminGetCommission_MissingCommissionIs404(t *testing.T) {
	t.Parallel()

	h := newRouteHarness(t, permission.MerchantCommissionsReadAny)
	contractID := model.ContractID(uuid.New())

	h.contractQ.EXPECT().
		GetByID(testifymock.Anything, contractID).
		Return(model.Contract{ID: contractID}, nil)
	h.commissionQ.EXPECT().
		GetByContractID(testifymock.Anything, contractID).
		Return(model.MerchantCommission{}, cerr.ResourceNotFound(errors.New("missing")))

	resp := h.get(t, "/api/v1/admin/contracts/"+contractID.String()+"/merchant-commission", nil)
	require.Equal(t, http.StatusNotFound, resp.status)
	require.Equal(t, string(cerr.CodeResourceNotFound), resp.body["code"])
}

func TestMerchantGetCommission_HidesInternalFields(t *testing.T) {
	t.Parallel()

	h := newRouteHarness(t, permission.MerchantCommissionsReadMerchant)
	contractID := model.ContractID(uuid.New())
	merchantID := model.ExternalMerchantID(uuid.New())
	profileID := model.MerchantProfileID(uuid.New())

	h.contractQ.EXPECT().
		GetByID(testifymock.Anything, contractID).
		Return(model.Contract{ID: contractID, MerchantProfileID: profileID}, nil)
	h.profileQ.EXPECT().
		GetByMerchantID(testifymock.Anything, merchantID).
		Return(model.MerchantProfile{ID: profileID}, nil)
	h.commissionQ.EXPECT().
		GetByContractID(testifymock.Anything, contractID).
		Return(model.MerchantCommission{
			ID:                    model.MerchantCommissionID(uuid.New()),
			ContractID:            contractID,
			MerchantProfileID:     profileID,
			PolicyID:              "policy-1",
			PolicyVersion:         "3",
			CommissionAmountMinor: 2_500_000,
			Status:                model.AssessedMerchantCommissionStatus,
		}, nil)

	resp := h.get(t, "/api/v1/merchant/contracts/"+contractID.String()+"/commission", allOutlets(merchantID))
	require.Equal(t, http.StatusOK, resp.status)

	payload := data(t, resp)
	require.EqualValues(t, 2_500_000, payload["commission_amount_minor"])

	for _, hidden := range []string{"policy_id", "policy_version", "merchant_profile_id", "metadata"} {
		require.NotContains(t, payload, hidden)
	}
}

func TestMerchantGetCommission_OtherMerchantContractIs404(t *testing.T) {
	t.Parallel()

	h := newRouteHarness(t, permission.MerchantCommissionsReadMerchant)
	contractID := model.ContractID(uuid.New())
	merchantID := model.ExternalMerchantID(uuid.New())

	h.contractQ.EXPECT().
		GetByID(testifymock.Anything, contractID).
		Return(model.Contract{ID: contractID, MerchantProfileID: model.MerchantProfileID(uuid.New())}, nil)
	h.profileQ.EXPECT().
		GetByMerchantID(testifymock.Anything, merchantID).
		Return(model.MerchantProfile{ID: model.MerchantProfileID(uuid.New())}, nil)

	resp := h.get(t, "/api/v1/merchant/contracts/"+contractID.String()+"/commission", allOutlets(merchantID))
	require.Equal(t, http.StatusNotFound, resp.status)
	require.Equal(t, string(cerr.CodeContractNotFound), resp.body["code"])
}

func TestSettlementPlanResponseSeparatesOriginalRevisionAndAuthoritativeRecovery(t *testing.T) {
	view := merchantsettlementuc.SettlementPlanView{
		Plan: model.MerchantSettlementPlan{
			GrossPurchaseAmountMinor: 100,
			CommissionAmountMinor:    10,
			NetSettlementAmountMinor: 90,
			RecoverableAmountMinor:   30,
			Status:                   model.CompletedMerchantSettlementPlanStatus,
		},
		ContractStatus: model.CanceledContractStatus,
		Payout:         merchantsettlementuc.SettlementPayoutView{AuthoritativelyPaidAmountMinor: 90},
		Adjustments: model.MerchantSettlementAdjustmentSummary{
			Latest: &model.MerchantSettlementAdjustment{
				RevisedGrossAmountMinor:      60,
				RevisedCommissionAmountMinor: 6,
				RevisedNetAmountMinor:        54,
			},
			RequestedAmountMinor:   30,
			AcceptedAmountMinor:    20,
			SucceededAmountMinor:   0,
			OutstandingAmountMinor: 30,
		},
	}

	got := toMerchantSettlementPlanResponse(view)
	require.Equal(t, uint64(90), got.NetSettlementAmountMinor)
	require.NotNil(t, got.RevisedFinancialTerms)
	require.Equal(t, uint64(54), got.RevisedFinancialTerms.NetAmountMinor)
	require.Equal(t, uint64(20), got.Recovery.AcceptedAmountMinor)
	require.Zero(t, got.Recovery.SucceededAmountMinor)
	require.Equal(t, uint64(30), got.Recovery.OutstandingAmountMinor)
	require.Equal(t, model.CompletedMerchantSettlementPlanStatus, got.Status)
	require.Equal(t, model.CanceledContractStatus, got.ContractStatus)
	require.Equal(t, uint64(90), got.Payout.AuthoritativelyPaidAmountMinor)
	require.Zero(t, got.Payout.ResidualPayableAmountMinor)
	admin := toAdminSettlementPlanResponse(view)
	require.Equal(t, got.Recovery, admin.Recovery)
	require.Equal(t, got.ContractStatus, admin.ContractStatus)
	require.Equal(t, got.Payout, admin.Payout)
}

func TestSettlementPlanResponseShowsReversalAndRecoveredMoney(t *testing.T) {
	view := merchantsettlementuc.SettlementPlanView{
		Plan: model.MerchantSettlementPlan{Status: model.CompletedMerchantSettlementPlanStatus, NetSettlementAmountMinor: 100},
		Payout: merchantsettlementuc.SettlementPayoutView{HistoricalPaidAmountMinor: 100, ReversedAmountMinor: 100,
			AllocatedAmountMinor: 100, OutstandingMerchantObligationAmountMinor: 100, ResidualPayableAmountMinor: 100, AlreadyRecoveredAmountMinor: 20, NeedsReview: true},
	}
	merchant := toMerchantSettlementPlanResponse(view)
	admin := toAdminSettlementPlanResponse(view)
	require.Equal(t, merchant.Payout, admin.Payout)
	require.EqualValues(t, 100, merchant.Payout.HistoricalPaidAmountMinor)
	require.Zero(t, merchant.Payout.AuthoritativelyPaidAmountMinor)
	require.EqualValues(t, 100, merchant.Payout.ReversedAmountMinor)
	require.EqualValues(t, 100, merchant.Payout.AllocatedAmountMinor)
	require.Zero(t, merchant.Payout.UnallocatedAmountMinor)
	require.EqualValues(t, 100, merchant.Payout.OutstandingMerchantObligationAmountMinor)
	require.EqualValues(t, 20, merchant.Payout.AlreadyRecoveredAmountMinor)
	require.Zero(t, merchant.Payout.EffectiveRecoverableAmountMinor)
	require.True(t, merchant.Payout.NeedsReview)
}

func TestGetSettlementPlan_EmptyInstallmentsSerializeAsArray(t *testing.T) {
	t.Parallel()

	h := newRouteHarness(t, permission.MerchantSettlementsReadAny)
	contractID := model.ContractID(uuid.New())
	planID := model.MerchantSettlementPlanID(uuid.New())

	h.contractQ.EXPECT().
		GetByID(testifymock.Anything, contractID).
		Return(model.Contract{ID: contractID}, nil)
	h.planQ.EXPECT().
		GetByContractID(testifymock.Anything, contractID).
		Return(model.MerchantSettlementPlan{ID: planID, ContractID: contractID}, nil)
	h.installmentQ.EXPECT().
		ListByPlanID(testifymock.Anything, planID).
		Return(nil, nil)

	resp := h.get(t, "/api/v1/admin/contracts/"+contractID.String()+"/merchant-settlement-plan", nil)
	require.Equal(t, http.StatusOK, resp.status)

	installments, ok := data(t, resp)["installments"].([]any)
	require.True(t, ok, "installments must be a JSON array, not null")
	require.Empty(t, installments)
}

func TestMerchantGetSettlementPlan_HidesWorkerAndFinancialCoreFields(t *testing.T) {
	t.Parallel()

	h := newRouteHarness(t, permission.MerchantSettlementsReadMerchant)
	contractID := model.ContractID(uuid.New())
	merchantID := model.ExternalMerchantID(uuid.New())
	profileID := model.MerchantProfileID(uuid.New())
	planID := model.MerchantSettlementPlanID(uuid.New())
	owner := "worker-1"
	instruction := "fc-instruction"

	h.contractQ.EXPECT().
		GetByID(testifymock.Anything, contractID).
		Return(model.Contract{ID: contractID, MerchantProfileID: profileID}, nil)
	h.profileQ.EXPECT().
		GetByMerchantID(testifymock.Anything, merchantID).
		Return(model.MerchantProfile{ID: profileID}, nil)
	h.planQ.EXPECT().
		GetByContractID(testifymock.Anything, contractID).
		Return(model.MerchantSettlementPlan{
			ID:                       planID,
			ContractID:               contractID,
			MerchantProfileID:        profileID,
			PolicyID:                 "policy-1",
			NetSettlementAmountMinor: 97_500_000,
		}, nil)
	h.installmentQ.EXPECT().
		ListByPlanID(testifymock.Anything, planID).
		Return([]model.MerchantSettlementInstallment{{
			ID:                               model.MerchantSettlementInstallmentID(uuid.New()),
			PlanID:                           planID,
			Sequence:                         1,
			AmountMinor:                      97_500_000,
			IdempotencyKey:                   "secret-key",
			ClaimOwner:                       &owner,
			FinancialSettlementInstructionID: &instruction,
		}}, nil)

	resp := h.get(t, "/api/v1/merchant/contracts/"+contractID.String()+"/settlement-plan", allOutlets(merchantID))
	require.Equal(t, http.StatusOK, resp.status)

	payload := data(t, resp)
	for _, hidden := range []string{"policy_id", "policy_version", "merchant_profile_id", "metadata"} {
		require.NotContains(t, payload, hidden)
	}

	installments, ok := payload["installments"].([]any)
	require.True(t, ok)
	require.Len(t, installments, 1)

	item, ok := installments[0].(map[string]any)
	require.True(t, ok)
	require.EqualValues(t, 97_500_000, item["amount_minor"])

	for _, hidden := range []string{
		"idempotency_key",
		"claim_owner_id",
		"claim_expires_at",
		"financial_settlement_instruction_id",
		"financial_settlement_attempt_id",
		"last_error_code",
		"metadata",
	} {
		require.NotContains(t, item, hidden)
	}

	raw, err := json.Marshal(resp.body)
	require.NoError(t, err)
	require.False(t, strings.Contains(string(raw), "secret-key"))
}

func TestAdminGetSettlementPlan_IncludesOperationalFields(t *testing.T) {
	t.Parallel()

	h := newRouteHarness(t, permission.MerchantSettlementsReadAny)
	contractID := model.ContractID(uuid.New())
	planID := model.MerchantSettlementPlanID(uuid.New())
	instruction := "fc-instruction"

	h.contractQ.EXPECT().
		GetByID(testifymock.Anything, contractID).
		Return(model.Contract{ID: contractID}, nil)
	h.planQ.EXPECT().
		GetByContractID(testifymock.Anything, contractID).
		Return(model.MerchantSettlementPlan{ID: planID, ContractID: contractID, PolicyID: "policy-1"}, nil)
	h.installmentQ.EXPECT().
		ListByPlanID(testifymock.Anything, planID).
		Return([]model.MerchantSettlementInstallment{{
			ID:                               model.MerchantSettlementInstallmentID(uuid.New()),
			PlanID:                           planID,
			Sequence:                         1,
			IdempotencyKey:                   "idem-1",
			FinancialSettlementInstructionID: &instruction,
		}}, nil)

	resp := h.get(t, "/api/v1/admin/contracts/"+contractID.String()+"/merchant-settlement-plan", nil)
	require.Equal(t, http.StatusOK, resp.status)

	payload := data(t, resp)
	require.Equal(t, "policy-1", payload["policy_id"])

	installments, ok := payload["installments"].([]any)
	require.True(t, ok)
	require.Len(t, installments, 1)

	item, ok := installments[0].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "idem-1", item["idempotency_key"])
	require.Equal(t, "fc-instruction", item["financial_settlement_instruction_id"])
}
