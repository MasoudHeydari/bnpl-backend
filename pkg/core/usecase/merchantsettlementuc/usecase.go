package merchantsettlementuc

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	settlementpolicy "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// PolicyResolver resolves the merchant managed policies inside the caller's
// transaction. *policymanagementuc.Runtime implements it.
type PolicyResolver interface {
	// CurrentMerchantCommissionWithEvidence selects merchant commission and records why.
	CurrentMerchantCommissionWithEvidence(
		ctx context.Context,
		tx repo.Tx,
		query policymanagementuc.MerchantCommissionQuery,
	) (merchantcommission.Evaluator, policy.Ref, policymanagementuc.EvidenceInput, error)

	// CurrentMerchantSettlementWithEvidence selects merchant settlement and records why.
	CurrentMerchantSettlementWithEvidence(
		ctx context.Context,
		tx repo.Tx,
		query policymanagementuc.MerchantSettlementQuery,
	) (settlementpolicy.Evaluator, policy.Ref, policymanagementuc.EvidenceInput, error)
}

// AgreementRepository binds reads of the original accepted instrument to the
// caller's transaction. It does not resolve the current merchant agreement.
type AgreementRepository interface {
	Tx(repo.Tx) repo.AgreementTxQueryer
}

// HistoricalCommissionEvaluator loads the exact accepted version independently
// of current assignments.
type HistoricalCommissionEvaluator interface {
	HistoricalMerchantCommission(
		ctx context.Context,
		q repo.Queryer,
		ref policy.Ref,
	) (merchantcommission.Evaluator, error)
}

// HistoricalSettlementEvaluator loads the exact settlement schedule referenced
// by the accepted agreement or by an existing quote.
type HistoricalSettlementEvaluator interface {
	HistoricalMerchantSettlement(
		ctx context.Context,
		q repo.Queryer,
		ref policy.Ref,
	) (settlementpolicy.Evaluator, error)
}

// Settings controls the Financial Core fee gate and the settlement worker.
type Settings struct {
	// FinancialCoreFeeEnabled allows a non-zero commission to be sent to
	// Financial Core as merchant_transaction_fee. It must stay false until
	// Financial Core confirms Option A semantics. While this gate is closed,
	// contracts with non-zero commission cannot call Financial Core.
	FinancialCoreFeeEnabled bool

	// BatchSize bounds the installments claimed and reconciled per run.
	BatchSize int

	// ClaimLease is the processing lease of a claimed installment. An
	// unresolved Execute keeps the claim until the lease expires, which is the
	// retry backoff; the retry reuses the same idempotency key.
	ClaimLease time.Duration

	// ReconcileDelay is how long a sent installment waits before GetStatus.
	ReconcileDelay time.Duration

	// SuccessfulPayoutReconcileDelay schedules later reversal checks without a business cutoff.
	SuccessfulPayoutReconcileDelay time.Duration

	// ClaimOwner identifies this worker process in claim leases.
	ClaimOwner string
}

// UseCase owns merchant commission, settlement plans, and settlement payout.
type UseCase struct {
	agreement                  AgreementRepository
	historicalCommission       HistoricalCommissionEvaluator
	historicalSettlement       HistoricalSettlementEvaluator
	pool                       repo.Pool
	commission                 repo.MerchantCommission
	plan                       repo.MerchantSettlementPlan
	installment                repo.MerchantSettlementInstallment
	adjustment                 repo.MerchantSettlementAdjustment
	contract                   repo.Contract
	merchantProfile            repo.MerchantProfile
	checkoutDecisionAllocation repo.CheckoutDecisionAllocation
	policies                   PolicyResolver
	client                     extmerchantsettlement.Client
	recoveryStatus             extmerchantsettlement.RecoveryStatusClient
	clock                      clock.Clock
	logger                     log.Logger
	settings                   Settings
}

// New constructs the merchant settlement use case. Every dependency is
// required; a disabled Financial Core capability is represented by a client
// that returns ErrNotSupported rather than by a nil client.
func New(
	pool repo.Pool,
	commission repo.MerchantCommission,
	plan repo.MerchantSettlementPlan,
	installment repo.MerchantSettlementInstallment,
	adjustment repo.MerchantSettlementAdjustment,
	contract repo.Contract,
	merchantProfile repo.MerchantProfile,
	checkoutDecisionAllocation repo.CheckoutDecisionAllocation,
	agreement AgreementRepository,
	policies PolicyResolver,
	historicalCommission HistoricalCommissionEvaluator,
	historicalSettlement HistoricalSettlementEvaluator,
	client extmerchantsettlement.Client,
	recoveryStatus extmerchantsettlement.RecoveryStatusClient,
	clk clock.Clock,
	logger log.Logger,
	settings Settings,
) (*UseCase, error) {
	const op = "merchantsettlementuc.New"

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if commission == nil {
		return nil, fmt.Errorf("%s: commission repository is required", op)
	}

	if plan == nil {
		return nil, fmt.Errorf("%s: settlement plan repository is required", op)
	}

	if installment == nil {
		return nil, fmt.Errorf("%s: settlement installment repository is required", op)
	}

	if nilDependency(adjustment) {
		return nil, fmt.Errorf("%s: settlement adjustment repository is required", op)
	}

	if nilDependency(recoveryStatus) {
		return nil, fmt.Errorf("%s: settlement recovery status client is required", op)
	}

	if contract == nil {
		return nil, fmt.Errorf("%s: contract repository is required", op)
	}

	if merchantProfile == nil {
		return nil, fmt.Errorf("%s: merchant profile repository is required", op)
	}

	if checkoutDecisionAllocation == nil {
		return nil, fmt.Errorf("%s: checkout allocation repository is required", op)
	}

	if nilDependency(agreement) {
		return nil, fmt.Errorf("%s: agreement repository is required", op)
	}

	if nilDependency(policies) {
		return nil, fmt.Errorf("%s: current policy resolver is required", op)
	}

	if nilDependency(historicalCommission) {
		return nil, fmt.Errorf("%s: historical commission evaluator is required", op)
	}

	if nilDependency(historicalSettlement) {
		return nil, fmt.Errorf("%s: historical settlement evaluator is required", op)
	}

	if client == nil {
		return nil, fmt.Errorf("%s: merchant settlement client is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	if logger == nil {
		return nil, fmt.Errorf("%s: logger is required", op)
	}

	if settings.BatchSize <= 0 {
		return nil, fmt.Errorf("%s: batch size must be positive", op)
	}

	if settings.ClaimLease <= 0 {
		return nil, fmt.Errorf("%s: claim lease must be positive", op)
	}

	if settings.ReconcileDelay < 0 {
		return nil, fmt.Errorf("%s: reconcile delay must not be negative", op)
	}

	if settings.SuccessfulPayoutReconcileDelay == 0 {
		settings.SuccessfulPayoutReconcileDelay = 24 * time.Hour
	}
	if settings.SuccessfulPayoutReconcileDelay < 0 {
		return nil, fmt.Errorf("%s: successful payout reconcile delay must be positive", op)
	}

	settings.ClaimOwner = strings.TrimSpace(settings.ClaimOwner)
	if settings.ClaimOwner == "" {
		return nil, fmt.Errorf("%s: claim owner is required", op)
	}

	return &UseCase{
		pool:                       pool,
		commission:                 commission,
		plan:                       plan,
		installment:                installment,
		adjustment:                 adjustment,
		recoveryStatus:             recoveryStatus,
		contract:                   contract,
		merchantProfile:            merchantProfile,
		checkoutDecisionAllocation: checkoutDecisionAllocation,
		agreement:                  agreement,
		policies:                   policies,
		historicalCommission:       historicalCommission,
		historicalSettlement:       historicalSettlement,
		client:                     client,
		clock:                      clk,
		logger:                     logger,
		settings:                   settings,
	}, nil
}

// nilDependency detects a typed nil held in a non-nil dependency interface.
func nilDependency(dependency any) bool {
	value := reflect.ValueOf(dependency)

	switch value.Kind() {
	case reflect.Invalid:
		return true

	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()

	default:
		return false
	}
}
