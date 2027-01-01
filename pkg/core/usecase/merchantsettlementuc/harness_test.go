package merchantsettlementuc

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	"github.com/parstis/bnpl-backend/pkg/core/calendar/jalali"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	settlementpolicy "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

const (
	testGrossAmountMinor = uint64(100_000_000)
	testEntitlementID    = "8018a5e5-cb46-5893-beb2-0a328d7aaede"
)

func tehran(t *testing.T) *time.Location {
	t.Helper()

	loc, err := time.LoadLocation("Asia/Tehran")
	require.NoError(t, err)

	return loc
}

// jalaliInstant returns the instant of a Jalali date at hh:mm Tehran time.
func jalaliInstant(t *testing.T, date jalali.Date, hour, minute int) time.Time {
	t.Helper()

	loc := tehran(t)

	return date.ToTime(time.Date(2000, 1, 1, hour, minute, 0, 0, loc), loc)
}

// ---- clock ----

type testClock struct {
	clock.Clock

	mu  sync.Mutex
	now time.Time
}

func newTestClock(now time.Time) *testClock {
	return &testClock{Clock: adapterclock.NewFixed(now, time.UTC), now: now}
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.now
}

func (c *testClock) Set(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.now = now
}

// ---- pool with rollback ----

type fakePool struct {
	repo.Pool

	s *store
}

func (p fakePool) Conn(ctx context.Context, handler repo.ConnHandler) error {
	return handler(ctx, fakeConn{s: p.s})
}

type fakeConn struct {
	repo.Conn

	s *store
}

func (c fakeConn) Tx(ctx context.Context, handler repo.TxHandler) error {
	snapshot := c.s.snapshot()

	err := handler(ctx, fakeTx{})
	if err != nil {
		c.s.restore(snapshot)
	}

	return err
}

type fakeTx struct{ repo.Tx }

func notFound() error { return cerr.ResourceNotFound(errors.New("not found")) }

func conflict() error { return cerr.Conflict(errors.New("conflict")) }

// ---- store ----

type store struct {
	mu           sync.Mutex
	contracts    map[model.ContractID]model.Contract
	merchants    map[model.MerchantProfileID]model.MerchantProfile
	allocations  map[model.DecisionID]model.CheckoutDecisionAllocation
	quotes       map[model.ContractID]model.MerchantCommissionQuote
	commissions  map[model.ContractID]model.MerchantCommission
	plans        map[model.MerchantSettlementPlanID]model.MerchantSettlementPlan
	installments map[model.MerchantSettlementInstallmentID]model.MerchantSettlementInstallment
	adjustments  map[model.MerchantSettlementAdjustmentID]model.MerchantSettlementAdjustment
	refunds      map[string]model.AuthoritativeMerchantRefund
}

type storeSnapshot struct {
	quotes       map[model.ContractID]model.MerchantCommissionQuote
	commissions  map[model.ContractID]model.MerchantCommission
	plans        map[model.MerchantSettlementPlanID]model.MerchantSettlementPlan
	installments map[model.MerchantSettlementInstallmentID]model.MerchantSettlementInstallment
	adjustments  map[model.MerchantSettlementAdjustmentID]model.MerchantSettlementAdjustment
	refunds      map[string]model.AuthoritativeMerchantRefund
}

func newStore() *store {
	return &store{
		contracts:    map[model.ContractID]model.Contract{},
		merchants:    map[model.MerchantProfileID]model.MerchantProfile{},
		allocations:  map[model.DecisionID]model.CheckoutDecisionAllocation{},
		quotes:       map[model.ContractID]model.MerchantCommissionQuote{},
		commissions:  map[model.ContractID]model.MerchantCommission{},
		plans:        map[model.MerchantSettlementPlanID]model.MerchantSettlementPlan{},
		installments: map[model.MerchantSettlementInstallmentID]model.MerchantSettlementInstallment{},
		adjustments:  map[model.MerchantSettlementAdjustmentID]model.MerchantSettlementAdjustment{},
		refunds:      map[string]model.AuthoritativeMerchantRefund{},
	}
}

func copyMap[K comparable, V any](in map[K]V) map[K]V {
	out := make(map[K]V, len(in))
	for k, v := range in {
		out[k] = v
	}

	return out
}

func (s *store) snapshot() storeSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()

	return storeSnapshot{
		quotes:       copyMap(s.quotes),
		commissions:  copyMap(s.commissions),
		plans:        copyMap(s.plans),
		installments: copyMap(s.installments),
		adjustments:  copyMap(s.adjustments),
		refunds:      copyMap(s.refunds),
	}
}

func (s *store) restore(snapshot storeSnapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.quotes = snapshot.quotes
	s.commissions = snapshot.commissions
	s.plans = snapshot.plans
	s.installments = snapshot.installments
	s.adjustments = snapshot.adjustments
	s.refunds = snapshot.refunds
}

func (s *store) planInstallments(planID model.MerchantSettlementPlanID) []model.MerchantSettlementInstallment {
	out := make([]model.MerchantSettlementInstallment, 0)
	for _, row := range s.installments {
		if row.PlanID == planID {
			out = append(out, row)
		}
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Sequence < out[j].Sequence })

	return out
}

// ---- contract / merchant / allocation repositories ----

type contractRepo struct{ s *store }

func (r contractRepo) Conn(repo.Conn) repo.ContractConnQueryer { return contractConnQ{s: r.s} }

func (r contractRepo) Tx(repo.Tx) repo.ContractTxQueryer { return contractTxQ{s: r.s} }

type contractConnQ struct {
	repo.ContractConnQueryer

	s *store
}

type contractTxQ struct {
	repo.ContractTxQueryer

	s *store
}

func (q contractTxQ) GetByID(_ context.Context, id model.ContractID) (model.Contract, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	row, ok := q.s.contracts[id]
	if !ok {
		return model.Contract{}, notFound()
	}

	return row, nil
}

func (q contractTxQ) LockByID(ctx context.Context, id model.ContractID) (model.Contract, error) {
	return q.GetByID(ctx, id)
}

type merchantRepo struct{ s *store }

func (r merchantRepo) Conn(repo.Conn) repo.MerchantProfileConnQueryer {
	return merchantConnQ{s: r.s}
}

func (r merchantRepo) Tx(repo.Tx) repo.MerchantProfileTxQueryer { return merchantTxQ{s: r.s} }

type merchantConnQ struct {
	repo.MerchantProfileConnQueryer

	s *store
}

type merchantTxQ struct {
	repo.MerchantProfileTxQueryer

	s *store
}

func (q merchantTxQ) GetByID(_ context.Context, id model.MerchantProfileID) (model.MerchantProfile, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	row, ok := q.s.merchants[id]
	if !ok {
		return model.MerchantProfile{}, notFound()
	}

	return row, nil
}

type allocationRepo struct{ s *store }

func (r allocationRepo) Conn(repo.Conn) repo.CheckoutDecisionAllocationConnQueryer {
	return allocationConnQ{s: r.s}
}

func (r allocationRepo) Tx(repo.Tx) repo.CheckoutDecisionAllocationTxQueryer {
	return allocationTxQ{s: r.s}
}

type allocationConnQ struct {
	repo.CheckoutDecisionAllocationConnQueryer

	s *store
}

type allocationTxQ struct {
	repo.CheckoutDecisionAllocationTxQueryer

	s *store
}

func (q allocationTxQ) GetByDecisionID(
	_ context.Context,
	decisionID model.DecisionID,
) (model.CheckoutDecisionAllocation, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	row, ok := q.s.allocations[decisionID]
	if !ok {
		return model.CheckoutDecisionAllocation{}, notFound()
	}

	return row, nil
}

// ---- commission repository ----

type commissionRepo struct{ s *store }

func (r commissionRepo) Conn(repo.Conn) repo.MerchantCommissionConnQueryer {
	return commissionQ{s: r.s}
}

func (r commissionRepo) Tx(repo.Tx) repo.MerchantCommissionTxQueryer { return commissionQ{s: r.s} }

type commissionQ struct {
	repo.MerchantCommissionTxQueryer

	s *store
}

func (q commissionQ) GetByContractID(_ context.Context, contractID model.ContractID) (model.MerchantCommission, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	row, ok := q.s.commissions[contractID]
	if !ok {
		return model.MerchantCommission{}, notFound()
	}

	return row, nil
}

func (q commissionQ) LockByContractID(ctx context.Context, contractID model.ContractID) (model.MerchantCommission, error) {
	return q.GetByContractID(ctx, contractID)
}

func (q commissionQ) GetQuoteByContractID(
	_ context.Context,
	contractID model.ContractID,
) (model.MerchantCommissionQuote, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	row, ok := q.s.quotes[contractID]
	if !ok {
		return model.MerchantCommissionQuote{}, notFound()
	}

	return row, nil
}

func (q commissionQ) PinQuote(
	_ context.Context,
	quote model.MerchantCommissionQuote,
) (model.MerchantCommissionQuote, error) {
	if err := quote.Validate(); err != nil {
		return model.MerchantCommissionQuote{}, err
	}

	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	if existing, ok := q.s.quotes[quote.ContractID]; ok {
		return existing, nil
	}

	q.s.quotes[quote.ContractID] = quote

	return quote, nil
}

func (q commissionQ) Create(_ context.Context, params repo.CreateMerchantCommissionParams) (model.MerchantCommission, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	if _, exists := q.s.commissions[params.ContractID]; exists {
		return model.MerchantCommission{}, conflict()
	}

	row := model.MerchantCommission{
		ID:                       model.MerchantCommissionID(uuid.New()),
		ContractID:               params.ContractID,
		MerchantProfileID:        params.MerchantProfileID,
		PurchaseChannel:          params.PurchaseChannel,
		FinancingPlanCode:        params.FinancingPlanCode,
		GrossPurchaseAmountMinor: params.GrossPurchaseAmountMinor,
		CommissionRateBPS:        params.CommissionRateBPS,
		CommissionAmountMinor:    params.CommissionAmountMinor,
		Currency:                 params.Currency,
		PolicyID:                 params.PolicyID,
		PolicyVersion:            params.PolicyVersion,
		AgreementID:              params.AgreementID,
		Status:                   params.Status,
		ActivationRecognizedAt:   params.ActivationRecognizedAt,
		Metadata:                 params.Metadata,
		CreatedAt:                params.CreatedAt,
		UpdatedAt:                params.CreatedAt,
	}
	q.s.commissions[params.ContractID] = row

	return row, nil
}

func (q commissionQ) UpdateStatus(
	_ context.Context,
	params repo.UpdateMerchantCommissionStatusParams,
) (model.MerchantCommission, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	for contractID, row := range q.s.commissions {
		if row.ID != params.ID {
			continue
		}

		row.Status = params.Status
		if params.Metadata != nil {
			row.Metadata = params.Metadata
		}

		row.UpdatedAt = params.UpdatedAt
		q.s.commissions[contractID] = row

		return row, nil
	}

	return model.MerchantCommission{}, notFound()
}

// ---- plan repository ----

type planRepo struct{ s *store }

func (r planRepo) Conn(repo.Conn) repo.MerchantSettlementPlanConnQueryer { return planQ{s: r.s} }

func (r planRepo) Tx(repo.Tx) repo.MerchantSettlementPlanTxQueryer { return planQ{s: r.s} }

type planQ struct {
	repo.MerchantSettlementPlanTxQueryer

	s *store
}

func (q planQ) GetByID(_ context.Context, id model.MerchantSettlementPlanID) (model.MerchantSettlementPlan, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	row, ok := q.s.plans[id]
	if !ok {
		return model.MerchantSettlementPlan{}, notFound()
	}

	return row, nil
}

func (q planQ) GetByContractID(_ context.Context, contractID model.ContractID) (model.MerchantSettlementPlan, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	for _, row := range q.s.plans {
		if row.ContractID == contractID {
			return row, nil
		}
	}

	return model.MerchantSettlementPlan{}, notFound()
}

func (q planQ) LockByID(ctx context.Context, id model.MerchantSettlementPlanID) (model.MerchantSettlementPlan, error) {
	return q.GetByID(ctx, id)
}

func (q planQ) LockByContractID(ctx context.Context, contractID model.ContractID) (model.MerchantSettlementPlan, error) {
	return q.GetByContractID(ctx, contractID)
}

func (q planQ) Create(_ context.Context, params repo.CreateMerchantSettlementPlanParams) (model.MerchantSettlementPlan, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	for _, row := range q.s.plans {
		if row.ContractID == params.ContractID {
			return model.MerchantSettlementPlan{}, conflict()
		}
	}

	metadata := params.Metadata
	if metadata == nil {
		metadata = json.RawMessage(`{}`)
	}

	row := model.MerchantSettlementPlan{
		ID:                       model.MerchantSettlementPlanID(uuid.New()),
		ContractID:               params.ContractID,
		MerchantCommissionID:     params.MerchantCommissionID,
		MerchantProfileID:        params.MerchantProfileID,
		GrossPurchaseAmountMinor: params.GrossPurchaseAmountMinor,
		CommissionAmountMinor:    params.CommissionAmountMinor,
		NetSettlementAmountMinor: params.NetSettlementAmountMinor,
		Currency:                 params.Currency,
		PolicyID:                 params.PolicyID,
		PolicyVersion:            params.PolicyVersion,
		AgreementID:              params.AgreementID,
		Status:                   params.Status,
		ActivationRecognizedAt:   params.ActivationRecognizedAt,
		Metadata:                 metadata,
		CreatedAt:                params.CreatedAt,
		UpdatedAt:                params.CreatedAt,
	}
	q.s.plans[row.ID] = row

	return row, nil
}

func (q planQ) UpdateStatus(
	_ context.Context,
	params repo.UpdateMerchantSettlementPlanStatusParams,
) (model.MerchantSettlementPlan, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	row, ok := q.s.plans[params.ID]
	if !ok {
		return model.MerchantSettlementPlan{}, notFound()
	}

	row.Status = params.Status
	if params.RecoverableAmountMinor != nil {
		row.RecoverableAmountMinor = *params.RecoverableAmountMinor
	}

	if params.Metadata != nil {
		row.Metadata = params.Metadata
	}

	row.UpdatedAt = params.UpdatedAt
	q.s.plans[row.ID] = row

	return row, nil
}

// ---- installment repository ----

type installmentRepo struct{ s *store }

func (r installmentRepo) Conn(repo.Conn) repo.MerchantSettlementInstallmentConnQueryer {
	return installmentQ{s: r.s}
}

func (r installmentRepo) Tx(repo.Tx) repo.MerchantSettlementInstallmentTxQueryer {
	return installmentQ{s: r.s}
}

type installmentQ struct {
	repo.MerchantSettlementInstallmentTxQueryer

	s *store
}

func (q installmentQ) GetByID(
	_ context.Context,
	id model.MerchantSettlementInstallmentID,
) (model.MerchantSettlementInstallment, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	row, ok := q.s.installments[id]
	if !ok {
		return model.MerchantSettlementInstallment{}, notFound()
	}

	return row, nil
}

func (q installmentQ) LockByID(
	ctx context.Context,
	id model.MerchantSettlementInstallmentID,
) (model.MerchantSettlementInstallment, error) {
	return q.GetByID(ctx, id)
}

func (q installmentQ) ListByPlanID(
	_ context.Context,
	planID model.MerchantSettlementPlanID,
) ([]model.MerchantSettlementInstallment, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	return q.s.planInstallments(planID), nil
}

func (q installmentQ) ListSent(
	_ context.Context,
	updatedBefore time.Time,
	limit int,
) ([]model.MerchantSettlementInstallment, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	out := make([]model.MerchantSettlementInstallment, 0)
	for _, row := range q.s.installments {
		if row.Status == model.SentMerchantSettlementInstallmentStatus && !row.UpdatedAt.After(updatedBefore) {
			out = append(out, row)
		}
	}

	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.Before(out[j].UpdatedAt) })

	if len(out) > limit {
		out = out[:limit]
	}

	return out, nil
}

func (q installmentQ) ClaimReconciliation(
	_ context.Context,
	now time.Time,
	delay time.Duration,
	limit int,
) ([]model.MerchantSettlementInstallment, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	out := make([]model.MerchantSettlementInstallment, 0)
	for _, row := range q.s.installments {
		if row.Status == model.SentMerchantSettlementInstallmentStatus &&
			row.NextReconcileAt != nil && !row.NextReconcileAt.After(now) {
			out = append(out, row)
		}
	}

	sort.Slice(out, func(i, j int) bool { return out[i].NextReconcileAt.Before(*out[j].NextReconcileAt) })

	if len(out) > limit {
		out = out[:limit]
	}

	for i, row := range out {
		next := now.Add(max(delay, 15*time.Second))
		row.LastReconciledAt, row.NextReconcileAt = &now, &next
		row.ReconcileAttemptCount++

		q.s.installments[row.ID] = row
		out[i] = row
	}

	return out, nil
}

func (q installmentQ) Create(
	_ context.Context,
	params repo.CreateMerchantSettlementInstallmentParams,
) (model.MerchantSettlementInstallment, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	for _, row := range q.s.installments {
		if (row.PlanID == params.PlanID && row.Sequence == params.Sequence) || row.IdempotencyKey == params.IdempotencyKey {
			return model.MerchantSettlementInstallment{}, conflict()
		}
	}

	row := model.MerchantSettlementInstallment{
		ID:             model.MerchantSettlementInstallmentID(uuid.New()),
		PlanID:         params.PlanID,
		Sequence:       params.Sequence,
		ShareBPS:       params.ShareBPS,
		AmountMinor:    params.AmountMinor,
		DueAt:          params.DueAt,
		Status:         params.Status,
		IdempotencyKey: params.IdempotencyKey,
		Metadata:       params.Metadata,
		CreatedAt:      params.CreatedAt,
		UpdatedAt:      params.CreatedAt,
	}
	q.s.installments[row.ID] = row

	return row, nil
}

// These unit fixtures model already commercially completed sales. The real
// checkout identity/hold predicate is exercised by disposable PostgreSQL tests.
func (q installmentQ) LockCommercialCompletion(_ context.Context, id model.MerchantSettlementInstallmentID) (bool, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	_, found := q.s.installments[id]
	return found, nil
}

func (q installmentQ) ClaimDue(
	_ context.Context,
	params repo.ClaimDueMerchantSettlementInstallmentsParams,
) ([]model.MerchantSettlementInstallment, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	candidates := make([]model.MerchantSettlementInstallment, 0)
	for _, row := range q.s.installments {
		plan := q.s.plans[row.PlanID]
		if plan.Status != model.PendingMerchantSettlementPlanStatus &&
			plan.Status != model.AdjustedMerchantSettlementPlanStatus {
			continue
		}

		if strings.HasPrefix(derefString(row.LastErrorCode), "manual_review_") || row.DueAt.After(params.Now) || (row.NextDispatchAt != nil && row.NextDispatchAt.After(params.Now)) {
			continue
		}
		switch row.Status {
		case model.PendingMerchantSettlementInstallmentStatus, model.AdjustedMerchantSettlementInstallmentStatus:
			if !row.DueAt.After(params.Now) {
				candidates = append(candidates, row)
			}

		case model.ClaimedMerchantSettlementInstallmentStatus:
			if row.ClaimUntil != nil && !row.ClaimUntil.After(params.Now) {
				candidates = append(candidates, row)
			}

		default:
		}
	}

	effective := func(row model.MerchantSettlementInstallment) time.Time {
		at := row.DueAt
		for _, candidate := range []*time.Time{row.NextDispatchAt, row.ClaimUntil} {
			if candidate != nil && candidate.After(at) {
				at = *candidate
			}
		}

		return at
	}
	sort.Slice(candidates, func(i, j int) bool {
		a, b := effective(candidates[i]), effective(candidates[j])
		if a.Equal(b) {
			return candidates[i].ID.String() < candidates[j].ID.String()
		}

		return a.Before(b)
	})

	if len(candidates) > params.Limit {
		candidates = candidates[:params.Limit]
	}

	for i, row := range candidates {
		owner := params.ClaimOwner
		until := params.ClaimUntil
		if row.Status != model.ClaimedMerchantSettlementInstallmentStatus {
			origin := row.Status
			row.ClaimOriginStatus = &origin
		}

		row.Status = model.ClaimedMerchantSettlementInstallmentStatus
		row.ClaimOwner = &owner
		row.ClaimUntil = &until
		row.ClaimGeneration++
		row.UpdatedAt = params.Now
		q.s.installments[row.ID] = row
		candidates[i] = row
	}

	return candidates, nil
}

func (q installmentQ) ReleaseUndispatchedClaim(
	_ context.Context,
	params repo.ReleaseUndispatchedMerchantSettlementClaimParams,
) (model.MerchantSettlementInstallment, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	row, ok := q.s.installments[params.ID]
	if !ok {
		return model.MerchantSettlementInstallment{}, notFound()
	}

	if row.Status != model.ClaimedMerchantSettlementInstallmentStatus || row.ClaimOwner == nil ||
		*row.ClaimOwner != params.ClaimOwner || row.ClaimGeneration != params.ClaimGeneration ||
		row.ClaimOriginStatus == nil || row.DispatchMerchantID != nil || row.DispatchEntitlementID != nil {
		return model.MerchantSettlementInstallment{}, conflict()
	}

	row.Status = *row.ClaimOriginStatus
	if params.ReviewReason != "" {
		row.LastErrorCode = &params.ReviewReason
		row.NextDispatchAt = nil
	} else if params.RetryAt != nil {
		row.NextDispatchAt = params.RetryAt
		row.LastErrorCode = &params.RetryReason
		if params.CountFailure {
			row.PreDispatchAttemptCount = nextPreDispatchAttempt(row.PreDispatchAttemptCount)
		}
	}
	row.ClaimOriginStatus = nil
	row.ClaimOwner, row.ClaimUntil = nil, nil
	row.UpdatedAt = params.UpdatedAt
	q.s.installments[row.ID] = row
	return row, nil
}

func (q installmentQ) RecordReconciliationMismatch(
	_ context.Context,
	id model.MerchantSettlementInstallmentID,
	attempt int,
) error {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	row := q.s.installments[id]
	if row.Status == model.SentMerchantSettlementInstallmentStatus && row.ReconcileAttemptCount == attempt {
		code := repo.MerchantSettlementResultMismatch
		row.LastErrorCode = &code
		q.s.installments[id] = row
	}

	return nil
}

func (q installmentQ) RecordManualReview(_ context.Context, id model.MerchantSettlementInstallmentID, claimGeneration int64, reconcileGeneration int, reason string) (bool, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()
	row := q.s.installments[id]
	if row.ClaimGeneration != claimGeneration || row.ReconcileAttemptCount != reconcileGeneration ||
		(row.Status != model.SentMerchantSettlementInstallmentStatus && row.Status != model.SucceededMerchantSettlementInstallmentStatus) ||
		derefString(row.LastErrorCode) == reason || (derefString(row.LastErrorCode) == repo.MerchantSettlementResultMismatch && reason != repo.MerchantSettlementResultMismatch) {
		return false, nil
	}
	row.LastErrorCode = &reason
	q.s.installments[id] = row
	return true, nil
}

func (q installmentQ) MarkSent(
	_ context.Context,
	params repo.MarkMerchantSettlementInstallmentSentParams,
) (model.MerchantSettlementInstallment, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	row, ok := q.s.installments[params.ID]
	if !ok {
		return model.MerchantSettlementInstallment{}, notFound()
	}

	if row.ClaimGeneration != params.ClaimGeneration || row.ClaimGeneration <= 0 ||
		row.ReconcileAttemptCount != params.ReconcileGeneration {
		return model.MerchantSettlementInstallment{}, conflict()
	}

	switch row.Status {
	case model.ClaimedMerchantSettlementInstallmentStatus:
		if row.ClaimOwner == nil || *row.ClaimOwner != params.ClaimOwner ||
			row.ClaimUntil == nil || !row.ClaimUntil.After(params.UpdatedAt) ||
			params.DispatchMerchantID == "" || params.DispatchEntitlementID == "" || params.ReconcileAt.IsZero() {
			return model.MerchantSettlementInstallment{}, conflict()
		}

		row.DispatchMerchantID = &params.DispatchMerchantID
		row.DispatchEntitlementID = &params.DispatchEntitlementID
		row.NextReconcileAt = &params.ReconcileAt
		row.Status = model.SentMerchantSettlementInstallmentStatus
		row.NextDispatchAt = nil
		if strings.HasPrefix(derefString(row.LastErrorCode), preDispatchRetryPrefix) {
			row.LastErrorCode = nil
		}
		row.ClaimOriginStatus = nil
		row.ClaimOwner = nil
		row.ClaimUntil = nil

	case model.SentMerchantSettlementInstallmentStatus:
		if params.FinancialSettlementInstructionID == nil {
			return model.MerchantSettlementInstallment{}, conflict()
		}

		row.FinancialSettlementInstructionID = params.FinancialSettlementInstructionID
		row.FinancialSettlementAttemptID = params.FinancialSettlementAttemptID
		row.FinancialSettlementAllocationID = params.FinancialSettlementAllocationID
		if params.FinancialSettlementAllocationID != nil && derefString(row.LastErrorCode) == "manual_review_retry_budget_exhausted" {
			row.LastErrorCode = nil
		}
		if row.LastReconciledAt == nil {
			row.NextReconcileAt = &params.ReconcileAt
		}

	default:
		return model.MerchantSettlementInstallment{}, conflict()
	}

	row.UpdatedAt = params.UpdatedAt
	q.s.installments[row.ID] = row

	return row, nil
}

func (q installmentQ) MarkSucceeded(
	_ context.Context,
	params repo.MarkMerchantSettlementInstallmentSucceededParams,
) (model.MerchantSettlementInstallment, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	row, ok := q.s.installments[params.ID]
	if !ok {
		return model.MerchantSettlementInstallment{}, notFound()
	}

	switch row.Status {
	case model.ClaimedMerchantSettlementInstallmentStatus,
		model.SentMerchantSettlementInstallmentStatus,
		model.FailedMerchantSettlementInstallmentStatus:

	default:
		return model.MerchantSettlementInstallment{}, conflict()
	}

	succeededAt := params.SucceededAt
	row.Status = model.SucceededMerchantSettlementInstallmentStatus
	row.ClaimOwner = nil
	row.ClaimUntil = nil
	row.SucceededAt = &succeededAt
	if params.FinancialSettlementInstructionID != nil {
		row.FinancialSettlementInstructionID = params.FinancialSettlementInstructionID
	}

	row.UpdatedAt = params.UpdatedAt
	q.s.installments[row.ID] = row

	return row, nil
}

func (q installmentQ) MarkFailed(
	_ context.Context,
	params repo.MarkMerchantSettlementInstallmentFailedParams,
) (model.MerchantSettlementInstallment, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	row, ok := q.s.installments[params.ID]
	if !ok {
		return model.MerchantSettlementInstallment{}, notFound()
	}

	if row.Status != model.ClaimedMerchantSettlementInstallmentStatus &&
		row.Status != model.SentMerchantSettlementInstallmentStatus {
		return model.MerchantSettlementInstallment{}, conflict()
	}

	code := params.ErrorCode
	row.Status = model.FailedMerchantSettlementInstallmentStatus
	row.ClaimOwner = nil
	row.ClaimUntil = nil
	row.LastErrorCode = &code
	row.UpdatedAt = params.UpdatedAt
	q.s.installments[row.ID] = row

	return row, nil
}

func (q installmentQ) MarkCanceled(
	_ context.Context,
	id model.MerchantSettlementInstallmentID,
	updatedAt time.Time,
) (model.MerchantSettlementInstallment, error) {
	return q.mutateUnpaid(id, updatedAt, func(row *model.MerchantSettlementInstallment) {
		row.Status = model.CanceledMerchantSettlementInstallmentStatus
	})
}

func (q installmentQ) AdjustAmount(
	_ context.Context,
	id model.MerchantSettlementInstallmentID,
	amountMinor uint64,
	updatedAt time.Time,
) (model.MerchantSettlementInstallment, error) {
	return q.mutateUnpaid(id, updatedAt, func(row *model.MerchantSettlementInstallment) {
		row.Status = model.AdjustedMerchantSettlementInstallmentStatus
		row.AmountMinor = amountMinor
	})
}

func (q installmentQ) mutateUnpaid(
	id model.MerchantSettlementInstallmentID,
	updatedAt time.Time,
	mutate func(*model.MerchantSettlementInstallment),
) (model.MerchantSettlementInstallment, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	row, ok := q.s.installments[id]
	if !ok {
		return model.MerchantSettlementInstallment{}, notFound()
	}

	switch row.Status {
	case model.PendingMerchantSettlementInstallmentStatus,
		model.AdjustedMerchantSettlementInstallmentStatus,
		model.FailedMerchantSettlementInstallmentStatus:

	default:
		return model.MerchantSettlementInstallment{}, conflict()
	}

	mutate(&row)
	if row.Status == model.CanceledMerchantSettlementInstallmentStatus {
		row.NextDispatchAt = nil
	}

	row.UpdatedAt = updatedAt
	q.s.installments[row.ID] = row

	return row, nil
}

func (q installmentQ) UpdateStatus(
	_ context.Context,
	id model.MerchantSettlementInstallmentID,
	status model.MerchantSettlementInstallmentStatus,
	updatedAt time.Time,
) (model.MerchantSettlementInstallment, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	row, ok := q.s.installments[id]
	if !ok {
		return model.MerchantSettlementInstallment{}, notFound()
	}

	if row.Status.IsTerminal() {
		return model.MerchantSettlementInstallment{}, conflict()
	}

	row.Status = status
	if status == model.CanceledMerchantSettlementInstallmentStatus {
		row.NextDispatchAt = nil
	}

	row.ClaimOwner = nil
	row.ClaimUntil = nil
	row.UpdatedAt = updatedAt
	q.s.installments[row.ID] = row

	return row, nil
}

// ---- policies ----

// fakePolicies serves one current version per merchant family and keeps every
// published version addressable by exact reference, like the
// managed policy runtime.
type fakePolicies struct {
	t *testing.T

	commission        merchantcommission.Policy
	commissionRef     policy.Ref
	settlement        settlementpolicy.Policy
	settlementRef     policy.Ref
	history           map[policy.Ref]settlementpolicy.Policy
	commissionHistory map[policy.Ref]merchantcommission.Policy
	withdrawn         bool
	currentFailure    error
	settlementFailure error

	calls                      int
	commissionQuery            policymanagementuc.MerchantCommissionQuery
	settlementQuery            policymanagementuc.MerchantSettlementQuery
	historicalLoaded           []policy.Ref
	historicalCommissionLoaded []policy.Ref
}

func newFakePolicies(t *testing.T, commissionJSON, settlementJSON string) *fakePolicies {
	t.Helper()

	p := &fakePolicies{
		t:                 t,
		history:           make(map[policy.Ref]settlementpolicy.Policy),
		commissionHistory: make(map[policy.Ref]merchantcommission.Policy),
	}
	p.publish("v1", commissionJSON, settlementJSON)

	return p
}

// publish makes version the current version of both merchant families while
// keeping earlier settlement versions resolvable historically.
func (p *fakePolicies) publish(version, commissionJSON, settlementJSON string) {
	p.t.Helper()

	p.commissionRef = policy.Ref{ID: "merchant-commission", Version: version}
	commission, err := merchantcommission.NewConfigured(p.commissionRef, json.RawMessage(commissionJSON))
	require.NoError(p.t, err)

	p.settlementRef = policy.Ref{ID: "merchant-settlement", Version: version}
	settlement, err := settlementpolicy.NewConfigured(p.settlementRef, json.RawMessage(settlementJSON))
	require.NoError(p.t, err)

	p.commission = commission
	p.settlement = settlement
	p.history[p.settlementRef] = settlement
	p.commissionHistory[p.commissionRef] = commission
	p.withdrawn = false
}

func (p *fakePolicies) CurrentMerchantCommissionWithEvidence(
	_ context.Context,
	_ repo.Tx,
	query policymanagementuc.MerchantCommissionQuery,
) (merchantcommission.Evaluator, policy.Ref, policymanagementuc.EvidenceInput, error) {
	p.calls++
	p.commissionQuery = query

	if p.currentFailure != nil {
		return nil, policy.Ref{}, policymanagementuc.EvidenceInput{}, p.currentFailure
	}

	if p.withdrawn {
		return nil, policy.Ref{}, policymanagementuc.EvidenceInput{}, cerr.ServiceUnavailable(dynamicpolicy.ErrNotConfigured)
	}

	return p.commission, p.commissionRef, settlementFixtureEvidence(merchantcommission.FamilyCode, p.commissionRef), nil
}

func (p *fakePolicies) CurrentMerchantSettlementWithEvidence(
	_ context.Context,
	_ repo.Tx,
	query policymanagementuc.MerchantSettlementQuery,
) (settlementpolicy.Evaluator, policy.Ref, policymanagementuc.EvidenceInput, error) {
	p.settlementQuery = query

	if p.settlementFailure != nil {
		return nil, policy.Ref{}, policymanagementuc.EvidenceInput{}, p.settlementFailure
	}

	if p.withdrawn {
		return nil, policy.Ref{}, policymanagementuc.EvidenceInput{}, cerr.ServiceUnavailable(dynamicpolicy.ErrNotConfigured)
	}

	return p.settlement, p.settlementRef, settlementFixtureEvidence(settlementpolicy.FamilyCode, p.settlementRef), nil
}

func settlementFixtureEvidence(family string, ref policy.Ref) policymanagementuc.EvidenceInput {
	return policymanagementuc.EvidenceInput{
		Family: family,
		Selection: dynamicpolicy.Selection{
			EvaluatedAt:     time.Date(2025, time.November, 6, 12, 0, 0, 0, time.UTC),
			ScopePrecedence: []string{"global"},
			Selected: []dynamicpolicy.Candidate{{
				AssignmentID:     family + "-fixture-assignment",
				PolicyID:         ref.ID,
				Version:          ref.Version,
				Family:           family,
				Scope:            "global",
				SubjectID:        "*",
				SchemaVersion:    1,
				EvaluatorVersion: "v1",
			}},
		},
	}
}

func (p *fakePolicies) HistoricalMerchantCommission(
	_ context.Context,
	_ repo.Queryer,
	ref policy.Ref,
) (merchantcommission.Evaluator, error) {
	p.historicalCommissionLoaded = append(p.historicalCommissionLoaded, ref)
	commission, ok := p.commissionHistory[ref]
	if !ok {
		return nil, notFound()
	}

	return commission, nil
}

func (p *fakePolicies) HistoricalMerchantSettlement(
	_ context.Context,
	_ repo.Queryer,
	ref policy.Ref,
) (settlementpolicy.Evaluator, error) {
	p.historicalLoaded = append(p.historicalLoaded, ref)

	settlement, ok := p.history[ref]
	if !ok {
		return settlementpolicy.Policy{}, notFound()
	}

	return settlement, nil
}

// ---- Financial Core settlement client ----

type fakeClient struct {
	mu sync.Mutex

	notSupported bool
	executeErrs  []error
	executes     []extmerchantsettlement.ExecuteInput
	statuses     map[string]extmerchantsettlement.GetStatusResult
	statusCalls  int
	adjusts      []extmerchantsettlement.AdjustInput
}

func newFakeClient() *fakeClient {
	return &fakeClient{statuses: map[string]extmerchantsettlement.GetStatusResult{}}
}

func (c *fakeClient) Execute(
	_ context.Context,
	input extmerchantsettlement.ExecuteInput,
) (extmerchantsettlement.ExecuteResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.notSupported {
		return extmerchantsettlement.ExecuteResult{}, extmerchantsettlement.ErrNotSupported
	}

	c.executes = append(c.executes, input)

	if len(c.executeErrs) > 0 {
		err := c.executeErrs[0]
		c.executeErrs = c.executeErrs[1:]

		if err != nil {
			return extmerchantsettlement.ExecuteResult{}, err
		}
	}

	return extmerchantsettlement.ExecuteResult{
		InstructionID: "fc-instruction:" + input.IdempotencyKey,
		Accepted:      true,
	}, nil
}

func (c *fakeClient) GetStatus(
	_ context.Context,
	input extmerchantsettlement.GetStatusInput,
) (extmerchantsettlement.GetStatusResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.statusCalls++

	if c.notSupported {
		return extmerchantsettlement.GetStatusResult{}, extmerchantsettlement.ErrNotSupported
	}

	if status, ok := c.statuses[input.IdempotencyKey]; ok {
		return status, nil
	}

	return extmerchantsettlement.GetStatusResult{
		InstructionID: input.InstructionID,
		Status:        extmerchantsettlement.StatusAccepted,
	}, nil
}

func (c *fakeClient) Adjust(
	_ context.Context,
	input extmerchantsettlement.AdjustInput,
) (extmerchantsettlement.AdjustResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.notSupported {
		return extmerchantsettlement.AdjustResult{}, extmerchantsettlement.ErrNotSupported
	}

	c.adjusts = append(c.adjusts, input)

	return extmerchantsettlement.AdjustResult{AdjustmentID: "fc-adjustment:" + input.IdempotencyKey, Accepted: true}, nil
}

func (c *fakeClient) succeed(t *testing.T, row model.MerchantSettlementInstallment, at time.Time) {
	t.Helper()

	net, err := model.AmountMinorInt64(row.AmountMinor)
	require.NoError(t, err)

	c.mu.Lock()
	defer c.mu.Unlock()

	c.statuses[row.IdempotencyKey] = exactStatus(row, extmerchantsettlement.StatusSucceeded, at, net)
}

func exactStatus(
	row model.MerchantSettlementInstallment,
	status extmerchantsettlement.Status,
	at time.Time,
	net int64,
) extmerchantsettlement.GetStatusResult {
	return extmerchantsettlement.GetStatusResult{
		InstructionID:          "fc-instruction:" + row.IdempotencyKey,
		IdempotencyKey:         row.IdempotencyKey,
		SourceType:             InstallmentSourceType,
		SourceID:               row.ID.String(),
		ExternalMerchantID:     derefString(row.DispatchMerchantID),
		MerchantEntitlementID:  derefString(row.DispatchEntitlementID),
		Status:                 status,
		OccurredAt:             &at,
		NetAmountMinor:         net,
		Currency:               string(model.IRRCurrency),
		DefinitivelyNotSettled: status == extmerchantsettlement.StatusFailed,
	}
}

func (c *fakeClient) executeKeys() []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	keys := make([]string, 0, len(c.executes))
	for _, input := range c.executes {
		keys = append(keys, input.IdempotencyKey)
	}

	return keys
}

// ---- harness ----

const (
	commissionThreePercent = `{"default_rate_bps":300,"channel_rates":{"online":0},"currency":"IRR"}`
	settlementAzarFifth    = `{
		"installments":[{"month_offset":1,"day_of_month":5,"share_bps":10000}],
		"business_day_adjustment":"none"
	}`
	settlementTwoMonths = `{
		"installments":[
			{"month_offset":1,"day_of_month":5,"share_bps":5000},
			{"month_offset":2,"day_of_month":5,"share_bps":5000}
		],
		"business_day_adjustment":"none"
	}`
)

type harness struct {
	t         *testing.T
	store     *store
	clock     *testClock
	client    *fakeClient
	policies  *fakePolicies
	agreement *signedFixtureRepo
	contract  model.Contract
}

func defaultSettings(owner string) Settings {
	return Settings{

		FinancialCoreFeeEnabled: true,
		BatchSize:               10,
		ClaimLease:              5 * time.Minute,
		ReconcileDelay:          0,
		ClaimOwner:              owner,
	}
}

// newHarness seeds one active, FC-recognized contract activated on
// 15 Aban 1404 (Tehran) through a pos purchase.
func newHarness(t *testing.T, settlementJSON string) *harness {
	t.Helper()

	activatedAt := jalaliInstant(t, jalali.Date{Year: 1404, Month: 8, Day: 15}, 15, 30)
	s := newStore()

	merchant := model.MerchantProfile{
		ID:                 model.MerchantProfileID(uuid.New()),
		ExternalMerchantID: model.ExternalMerchantID(uuid.New()),
	}
	s.merchants[merchant.ID] = merchant

	entitlement := model.ExternalMerchantEntitlementID(uuid.MustParse(testEntitlementID))
	planCode := "pay_in_4_upfront"
	contract := model.Contract{
		ID:                             model.ContractID(uuid.New()),
		DecisionID:                     model.DecisionID(uuid.New()),
		MerchantProfileID:              merchant.ID,
		Currency:                       model.IRRCurrency,
		RequestedAmountMinor:           testGrossAmountMinor,
		Status:                         model.ActiveContractStatus,
		FinancialMerchantEntitlementID: &entitlement,
		ActivatedAt:                    &activatedAt,
		FinancingPlanCode:              planCode,
		FinancingPlanVersionID:         settlementFixturePlanVersionID,
		PurchaseChannel:                model.POSPurchaseChannel,
		AgreementID:                    model.AgreementID(uuid.New()),
		AgreementTemplateID:            settlementFixtureTemplateID,
		AgreementTemplateVersion:       1,
	}
	s.contracts[contract.ID] = contract
	s.allocations[contract.DecisionID] = model.CheckoutDecisionAllocation{
		DecisionID:             contract.DecisionID,
		MerchantProfileID:      merchant.ID,
		PurchaseChannel:        model.POSPurchaseChannel,
		InstallmentCount:       4,
		FinancingPlanCode:      planCode,
		FinancingPlanID:        settlementFixturePlanID,
		FinancingPlanVersionID: settlementFixturePlanVersionID,
	}

	policies := newFakePolicies(t, commissionThreePercent, settlementJSON)
	agreement := &signedFixtureRepo{value: model.Agreement{
		ID:                contract.AgreementID,
		TemplateID:        contract.AgreementTemplateID,
		TemplateVersion:   contract.AgreementTemplateVersion,
		MerchantProfileID: &merchant.ID,
		AgreementType:     model.MerchantCooperationAgreementType,
		Status:            model.ActiveAgreementStatus,
		GoverningSince:    &activatedAt,
		TermsSnapshot:     fixtureSignedTerms(t, policies, activatedAt),
	}}

	return &harness{
		t:         t,
		store:     s,
		clock:     newTestClock(activatedAt),
		client:    newFakeClient(),
		policies:  policies,
		agreement: agreement,
		contract:  contract,
	}
}

func (h *harness) useCase(settings Settings) *UseCase {
	h.t.Helper()

	uc, err := New(
		fakePool{s: h.store},
		commissionRepo{s: h.store},
		planRepo{s: h.store},
		installmentRepo{s: h.store},
		adjustmentRepo{s: h.store},
		contractRepo{s: h.store},
		merchantRepo{s: h.store},
		allocationRepo{s: h.store},
		h.agreement,
		h.policies,
		h.policies,
		h.policies,
		h.client,
		extmerchantsettlement.UnavailableRecoveryStatus{},
		h.clock,
		lognoop.New(),
		settings,
	)
	require.NoError(h.t, err)

	return uc
}

// activate runs the origination freeze followed by authoritative binding.
func (h *harness) activate(uc *UseCase) ActivationQuote {
	h.t.Helper()

	ctx := context.Background()

	require.NoError(h.t, uc.FreezeOriginationTx(ctx, fakeTx{}, h.contract))
	quote, err := uc.QuoteActivation(ctx, h.contract)
	require.NoError(h.t, err)
	require.NoError(h.t, uc.RecordActivationTx(ctx, fakeTx{}, quote, *h.contract.ActivatedAt))

	return quote
}

func (h *harness) plan() model.MerchantSettlementPlan {
	h.t.Helper()

	plan, err := planQ{s: h.store}.GetByContractID(context.Background(), h.contract.ID)
	require.NoError(h.t, err)

	return plan
}

func (h *harness) installments() []model.MerchantSettlementInstallment {
	h.t.Helper()

	planID := h.plan().ID

	h.store.mu.Lock()
	defer h.store.mu.Unlock()

	return h.store.planInstallments(planID)
}

func (h *harness) commission() model.MerchantCommission {
	h.t.Helper()

	h.store.mu.Lock()
	defer h.store.mu.Unlock()

	return h.store.commissions[h.contract.ID]
}

func (h *harness) setContractStatus(status model.ContractStatus) {
	h.store.mu.Lock()
	defer h.store.mu.Unlock()

	contract := h.store.contracts[h.contract.ID]
	contract.Status = status
	h.store.contracts[h.contract.ID] = contract
}
