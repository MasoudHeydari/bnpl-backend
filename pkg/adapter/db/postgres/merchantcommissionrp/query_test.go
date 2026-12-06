package merchantcommissionrp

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

func validCreateParams(now time.Time) repo.CreateMerchantCommissionParams {
	return repo.CreateMerchantCommissionParams{
		ContractID:               model.ContractID(uuid.New()),
		MerchantProfileID:        model.MerchantProfileID(uuid.New()),
		PurchaseChannel:          model.OnlinePurchaseChannel,
		GrossPurchaseAmountMinor: 1_000_000,
		CommissionRateBPS:        250,
		CommissionAmountMinor:    25_000,
		Currency:                 model.Currency("IRR"),
		PolicyID:                 "merchant_commission",
		PolicyVersion:            "v1",
		Status:                   model.AssessedMerchantCommissionStatus,
		ActivationRecognizedAt:   now,
		CreatedAt:                now,
	}
}

func TestCreate_RejectsInvalidSnapshot(t *testing.T) {
	now := time.Date(2026, 3, 15, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name   string
		mutate func(*repo.CreateMerchantCommissionParams)
	}{
		{"missing contract", func(p *repo.CreateMerchantCommissionParams) { p.ContractID = model.ContractID{} }},
		{"commission exceeds gross", func(p *repo.CreateMerchantCommissionParams) { p.CommissionAmountMinor = p.GrossPurchaseAmountMinor + 1 }},
		{"rate out of range", func(p *repo.CreateMerchantCommissionParams) { p.CommissionRateBPS = 10_001 }},
		{"unknown status", func(p *repo.CreateMerchantCommissionParams) { p.Status = "bogus" }},
		{"missing policy identity", func(p *repo.CreateMerchantCommissionParams) { p.PolicyID = "" }},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			params := validCreateParams(now)
			tc.mutate(&params)

			_, err := Create(context.Background(), noConn, params)
			require.ErrorIs(t, err, model.ErrInvalidMerchantCommission)
		})
	}
}

func TestUpdateStatus_RejectsInvalidInput(t *testing.T) {
	id := model.MerchantCommissionID(uuid.New())

	_, err := UpdateStatus(context.Background(), noConn, repo.UpdateMerchantCommissionStatusParams{
		ID:        id,
		Status:    "bogus",
		UpdatedAt: time.Now(),
	})
	require.ErrorIs(t, err, model.ErrInvalidMerchantCommission)

	_, err = UpdateStatus(context.Background(), noConn, repo.UpdateMerchantCommissionStatusParams{
		ID:     id,
		Status: model.CanceledMerchantCommissionStatus,
	})
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument), "got %v", err)
}
