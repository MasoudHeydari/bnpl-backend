package merchantsettlementuc

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestAuthoritativeRefundInboxOrdersAndDedupe(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t, settlementTwoMonths)
	uc := h.useCase(defaultSettings("worker-a"))
	h.activate(uc)

	merchant := h.store.merchants[h.contract.MerchantProfileID]
	first := model.AuthoritativeMerchantRefund{
		EventID: "event-1", RefundID: "refund-1", ContractID: h.contract.ID, Revision: 1,
		FinancialRefundRef: "financial-refund-1", ExternalMerchantID: merchant.ExternalMerchantID, Currency: h.contract.Currency,
		RemainingGrossAmountMinor: 80_000_000, ReasonCode: "return", OccurredAt: h.clock.Now(), CorrelationID: "correlation-1",
	}
	second := first
	second.EventID, second.RefundID, second.FinancialRefundRef = "event-2", "refund-2", "financial-refund-2"
	second.Revision = 2
	second.RemainingGrossAmountMinor = 60_000_000
	require.NoError(t, uc.AcceptAuthoritativeRefund(ctx, second))
	require.NoError(t, uc.ProcessAuthoritativeRefunds(ctx))
	require.Empty(t, h.store.adjustments, "missing predecessor cannot be bypassed")
	require.NoError(t, uc.AcceptAuthoritativeRefund(ctx, first))
	require.NoError(t, uc.AcceptAuthoritativeRefund(ctx, first))

	conflict := first
	conflict.ReasonCode = "different_reason"
	require.True(t, cerr.IsCode(uc.AcceptAuthoritativeRefund(ctx, conflict), cerr.CodeIdempotencyConflict))
	require.NoError(t, uc.ProcessAuthoritativeRefunds(ctx))
	require.Len(t, h.store.adjustments, 1)
	require.NotNil(t, h.store.refunds[first.EventID].AppliedAt)
	require.Nil(t, h.store.refunds[second.EventID].AppliedAt)

	restarted := h.useCase(defaultSettings("worker-b"))
	require.NoError(t, restarted.ProcessAuthoritativeRefunds(ctx))
	require.Len(t, h.store.adjustments, 2)
	require.NotNil(t, h.store.refunds[second.EventID].AppliedAt)
	require.Empty(t, h.client.adjusts, "unpaid revisions need no financial recovery")
}

func TestRecoveryTerminalEvidenceRequiresFullIdentity(t *testing.T) {
	t.Parallel()
	h := newHarness(t, settlementTwoMonths)
	entitlement := "entitlement-1"
	id := "adjustment-1"
	merchant := h.store.merchants[h.contract.MerchantProfileID]
	row := model.MerchantSettlementAdjustment{
		ContractID: h.contract.ID, PlanID: model.MerchantSettlementPlanID(uuid.New()), FinancialAdjustmentID: &id,
		ExternalMerchantID: merchant.ExternalMerchantID, MerchantEntitlementID: entitlement, Currency: h.contract.Currency,
		RecoveryDeltaAmountMinor: 100, FinancialIdempotencyKey: "recovery-1",
	}
	valid := extmerchantsettlement.GetRecoveryStatusResult{
		Status: extmerchantsettlement.StatusSucceeded, AdjustmentID: id, IdempotencyKey: row.FinancialIdempotencyKey,
		SourceType: AdjustmentSourceType, SourceID: row.PlanID.String(), ExternalMerchantID: merchant.ExternalMerchantID.String(),
		MerchantEntitlementID: entitlement, Currency: string(row.Currency), RecoverableAmountMinor: 100,
		ResultRef: "result-1", OccurredAt: h.clock.Now(),
	}

	for name, change := range map[string]func(*extmerchantsettlement.GetRecoveryStatusResult){
		"other ID":           func(x *extmerchantsettlement.GetRecoveryStatusResult) { x.AdjustmentID = "another" },
		"other merchant":     func(x *extmerchantsettlement.GetRecoveryStatusResult) { x.ExternalMerchantID = "another" },
		"other key":          func(x *extmerchantsettlement.GetRecoveryStatusResult) { x.IdempotencyKey = "another" },
		"no timestamp":       func(x *extmerchantsettlement.GetRecoveryStatusResult) { x.OccurredAt = time.Time{} },
		"future timestamp":   func(x *extmerchantsettlement.GetRecoveryStatusResult) { x.OccurredAt = x.OccurredAt.Add(time.Hour) },
		"no reference":       func(x *extmerchantsettlement.GetRecoveryStatusResult) { x.ResultRef = "" },
		"incorrect currency": func(x *extmerchantsettlement.GetRecoveryStatusResult) { x.Currency = "EUR" },
		"incorrect amount":   func(x *extmerchantsettlement.GetRecoveryStatusResult) { x.RecoverableAmountMinor = 101 },
	} {
		t.Run(name, func(t *testing.T) {
			observed := valid
			change(&observed)
			var resolution repo.ResolveMerchantRecovery
			applyObservedRecovery(row, observed, h.clock.Now(), &resolution)
			require.Equal(t, model.MerchantRecoveryManualReview, resolution.State)
			require.Nil(t, resolution.AuthoritativeResultRef)
		})
	}

	var resolution repo.ResolveMerchantRecovery
	applyObservedRecovery(row, valid, h.clock.Now(), &resolution)
	require.Equal(t, model.MerchantRecoverySucceeded, resolution.State)
	require.Equal(t, valid.ResultRef, *resolution.AuthoritativeResultRef)

	for _, status := range []extmerchantsettlement.Status{extmerchantsettlement.StatusFailed, extmerchantsettlement.StatusCanceled} {
		observed := valid
		observed.Status = status
		resolution = repo.ResolveMerchantRecovery{}
		applyObservedRecovery(row, observed, h.clock.Now(), &resolution)
		require.Equal(t, model.MerchantRecoveryUnresolved, resolution.State)
		require.Nil(t, resolution.AuthoritativeResultRef)

		observed.DefinitivelyNotRecovered = true
		applyObservedRecovery(row, observed, h.clock.Now(), &resolution)
		require.Equal(t, model.MerchantRecoveryFailed, resolution.State)
		require.Equal(t, valid.ResultRef, *resolution.AuthoritativeResultRef)
	}
}

func TestRecoveryDispatchRetainsAmbiguousAndRejectedOutcomes(t *testing.T) {
	t.Parallel()
	for name, first := range map[string]func(extmerchantsettlement.AdjustInput) (extmerchantsettlement.AdjustResult, error){
		"provider rejects without transport failure": func(extmerchantsettlement.AdjustInput) (extmerchantsettlement.AdjustResult, error) {
			return extmerchantsettlement.AdjustResult{AdjustmentID: "not-accepted"}, nil
		},
		"acceptance lacks ID": func(extmerchantsettlement.AdjustInput) (extmerchantsettlement.AdjustResult, error) {
			return extmerchantsettlement.AdjustResult{Accepted: true}, nil
		},
		"timeout": func(extmerchantsettlement.AdjustInput) (extmerchantsettlement.AdjustResult, error) {
			return extmerchantsettlement.AdjustResult{}, context.DeadlineExceeded
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, settlementTwoMonths)
			uc := h.useCase(defaultSettings("worker-a"))
			h.activate(uc)
			h.clock.Set(h.installments()[0].DueAt.Add(time.Hour))
			_, err := uc.processLegacyFixtureDue(context.Background())
			require.NoError(t, err)
			h.client.succeed(t, h.installments()[0], h.clock.Now())
			h.clock.Set(h.clock.Now().Add(10 * time.Minute))
			_, err = uc.processLegacyFixtureDue(context.Background())
			require.NoError(t, err)
			_, err = uc.AdjustForRefund(context.Background(), AdjustForRefundInput{ContractID: h.contract.ID, RemainingGrossAmountMinor: 30_000_000, AdjustmentKey: "recovery-test"})
			require.NoError(t, err)
			var row model.MerchantSettlementAdjustment
			for _, item := range h.store.adjustments {
				row = item
			}
			require.False(t, row.ID.IsZero())
			c := recordingAdjustClient{Client: h.client, adjust: first}
			uc.client = &c
			ctx := context.Background()
			require.NoError(t, uc.ProcessRecoveries(ctx))
			require.Equal(t, model.MerchantRecoveryUnresolved, h.store.adjustments[row.ID].State)
			require.Nil(t, h.store.adjustments[row.ID].FinancialAdjustmentID)

			h.clock.Set(h.clock.Now().Add(2 * time.Minute))
			restarted := h.useCase(defaultSettings("worker-after-restart"))
			c.adjust = func(extmerchantsettlement.AdjustInput) (extmerchantsettlement.AdjustResult, error) {
				return extmerchantsettlement.AdjustResult{Accepted: true, AdjustmentID: "durable-adjustment"}, nil
			}
			restarted.client = &c
			require.NoError(t, restarted.ProcessRecoveries(ctx))
			require.Equal(t, []string{row.FinancialIdempotencyKey}, c.keys)
			require.Equal(t, model.MerchantRecoveryUnresolved, h.store.adjustments[row.ID].State)
			require.Nil(t, h.store.adjustments[row.ID].AuthoritativeResultRef, "unknown status is not a financial result")

			h.clock.Set(h.clock.Now().Add(5 * time.Minute))
			require.NoError(t, restarted.ProcessRecoveries(ctx))
			require.Len(t, c.keys, 1, "lookup remains status-only even after another lease")
			require.Equal(t, model.MerchantRecoveryUnresolved, h.store.adjustments[row.ID].State)
		})
	}
}

type recordingAdjustClient struct {
	extmerchantsettlement.Client
	adjust func(extmerchantsettlement.AdjustInput) (extmerchantsettlement.AdjustResult, error)
	keys   []string
}

func (c *recordingAdjustClient) Adjust(_ context.Context, input extmerchantsettlement.AdjustInput) (extmerchantsettlement.AdjustResult, error) {
	c.keys = append(c.keys, input.IdempotencyKey)
	return c.adjust(input)
}
