package merchantsettlementplanrp

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// The validation paths below must reject bad input before touching the
// database, so a nil connection proves no query is attempted.
var noConn *postgres.Conn

func validCreateParams(now time.Time) repo.CreateMerchantSettlementPlanParams {
	return repo.CreateMerchantSettlementPlanParams{
		ContractID:               model.ContractID(uuid.New()),
		MerchantCommissionID:     model.MerchantCommissionID(uuid.New()),
		MerchantProfileID:        model.MerchantProfileID(uuid.New()),
		GrossPurchaseAmountMinor: 1_000_000,
		CommissionAmountMinor:    25_000,
		NetSettlementAmountMinor: 975_000,
		Currency:                 model.Currency("IRR"),
		PolicyID:                 "merchant_settlement",
		PolicyVersion:            "v1",
		Status:                   model.PendingMerchantSettlementPlanStatus,
		ActivationRecognizedAt:   now,
		CreatedAt:                now,
	}
}

func TestCreate_RejectsInvalidPlan(t *testing.T) {
	now := time.Date(2026, 3, 15, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name   string
		mutate func(*repo.CreateMerchantSettlementPlanParams)
	}{
		{"net mismatch", func(p *repo.CreateMerchantSettlementPlanParams) { p.NetSettlementAmountMinor++ }},
		{"missing commission", func(p *repo.CreateMerchantSettlementPlanParams) {
			p.MerchantCommissionID = model.MerchantCommissionID{}
		}},
		{"unknown status", func(p *repo.CreateMerchantSettlementPlanParams) { p.Status = "bogus" }},
		{"missing policy identity", func(p *repo.CreateMerchantSettlementPlanParams) { p.PolicyVersion = "" }},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			params := validCreateParams(now)
			tc.mutate(&params)

			_, err := Create(context.Background(), noConn, params)
			require.ErrorIs(t, err, model.ErrInvalidMerchantSettlementPlan)
		})
	}
}

func TestUpdateStatus_RejectsInvalidInput(t *testing.T) {
	id := model.MerchantSettlementPlanID(uuid.New())

	_, err := UpdateStatus(context.Background(), noConn, repo.UpdateMerchantSettlementPlanStatusParams{
		ID:        id,
		Status:    "bogus",
		UpdatedAt: time.Now(),
	})
	require.ErrorIs(t, err, model.ErrInvalidMerchantSettlementPlan)

	_, err = UpdateStatus(context.Background(), noConn, repo.UpdateMerchantSettlementPlanStatusParams{
		ID:     id,
		Status: model.CanceledMerchantSettlementPlanStatus,
	})
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument), "got %v", err)
}
