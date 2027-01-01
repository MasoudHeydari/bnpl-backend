package merchantsettlementinstallmentrp

import (
	"context"
	"strings"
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

func TestClaimDue_RejectsInvalidParams(t *testing.T) {
	now := time.Date(2026, 3, 15, 12, 0, 0, 0, time.UTC)
	valid := repo.ClaimDueMerchantSettlementInstallmentsParams{
		Now:        now,
		ClaimOwner: "worker-1",
		ClaimUntil: now.Add(time.Minute),
		Limit:      10,
	}

	tests := []struct {
		name   string
		mutate func(*repo.ClaimDueMerchantSettlementInstallmentsParams)
	}{
		{"empty owner", func(p *repo.ClaimDueMerchantSettlementInstallmentsParams) { p.ClaimOwner = "  " }},
		{"owner too long", func(p *repo.ClaimDueMerchantSettlementInstallmentsParams) {
			p.ClaimOwner = strings.Repeat("o", maxClaimOwnerLength+1)
		}},
		{"zero limit", func(p *repo.ClaimDueMerchantSettlementInstallmentsParams) { p.Limit = 0 }},
		{"negative limit", func(p *repo.ClaimDueMerchantSettlementInstallmentsParams) { p.Limit = -1 }},
		{"zero now", func(p *repo.ClaimDueMerchantSettlementInstallmentsParams) { p.Now = time.Time{} }},
		{"zero claim until", func(p *repo.ClaimDueMerchantSettlementInstallmentsParams) { p.ClaimUntil = time.Time{} }},
		{"claim until not after now", func(p *repo.ClaimDueMerchantSettlementInstallmentsParams) { p.ClaimUntil = p.Now }},
	}

	require.NoError(t, validateClaimParams(valid))

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			params := valid
			tc.mutate(&params)

			err := validateClaimParams(params)
			require.Error(t, err)
			require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument), "got %v", err)

			_, err = ClaimDue(context.Background(), noConn, params)
			require.Error(t, err)
			require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument), "got %v", err)
		})
	}
}

func TestListDue_RejectsNonPositiveLimit(t *testing.T) {
	_, err := ListDue(context.Background(), noConn, time.Now(), 0)
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument), "got %v", err)
}

func TestCreate_RejectsInvalidInstallment(t *testing.T) {
	_, err := Create(context.Background(), noConn, repo.CreateMerchantSettlementInstallmentParams{
		PlanID:         model.MerchantSettlementPlanID(uuid.New()),
		Sequence:       0,
		ShareBPS:       10_000,
		AmountMinor:    100,
		DueAt:          time.Now(),
		Status:         model.PendingMerchantSettlementInstallmentStatus,
		IdempotencyKey: "plan-1:1",
		CreatedAt:      time.Now(),
	})
	require.ErrorIs(t, err, model.ErrInvalidMerchantSettlementInstallment)
}

func TestUpdateStatus_RejectsTargetsThatNeedEvidence(t *testing.T) {
	for _, status := range []model.MerchantSettlementInstallmentStatus{
		model.ClaimedMerchantSettlementInstallmentStatus,
		model.SentMerchantSettlementInstallmentStatus,
		model.SucceededMerchantSettlementInstallmentStatus,
		model.MerchantSettlementInstallmentStatus("bogus"),
	} {
		t.Run(string(status), func(t *testing.T) {
			_, err := UpdateStatus(
				context.Background(),
				noConn,
				model.MerchantSettlementInstallmentID(uuid.New()),
				status,
				time.Now(),
			)
			require.Error(t, err)
		})
	}
}

func TestMarkFailed_RequiresErrorCode(t *testing.T) {
	_, err := MarkFailed(context.Background(), noConn, repo.MarkMerchantSettlementInstallmentFailedParams{
		ID:        model.MerchantSettlementInstallmentID(uuid.New()),
		ErrorCode: " ",
		UpdatedAt: time.Now(),
	})
	require.Error(t, err)
}

func TestTimestampsAreRequired(t *testing.T) {
	id := model.MerchantSettlementInstallmentID(uuid.New())
	ctx := context.Background()

	_, err := MarkCanceled(ctx, noConn, id, time.Time{})
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument), "got %v", err)

	_, err = AdjustAmount(ctx, noConn, id, 10, time.Time{})
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument), "got %v", err)

	_, err = MarkSent(ctx, noConn, repo.MarkMerchantSettlementInstallmentSentParams{
		ID:         id,
		ClaimOwner: "worker-1",
	})
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument), "got %v", err)

	_, err = MarkSucceeded(ctx, noConn, repo.MarkMerchantSettlementInstallmentSucceededParams{
		ID:        id,
		UpdatedAt: time.Now(),
	})
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument), "got %v", err)
}
