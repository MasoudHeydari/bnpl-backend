package merchantsettlementuc

import (
	"context"
	"fmt"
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
	// CurrentMerchantCommission resolves merchant_commission for one purchase.
	CurrentMerchantCommission(
		ctx context.Context,
		tx repo.Tx,
		query policymanagementuc.MerchantCommissionQuery,
	) (merchantcommission.Evaluator, policy.Ref, error)

	// CurrentMerchantSettlement resolves merchant_settlement for one merchant.
	CurrentMerchantSettlement(
		ctx context.Context,
		tx repo.Tx,
		query policymanagementuc.MerchantSettlementQuery,
	) (settlementpolicy.Evaluator, policy.Ref, error)

	// HistoricalMerchantSettlement loads the exact merchant_settlement
	// version a pinned quote references, independent of current assignments.
	HistoricalMerchantSettlement(
		ctx context.Context,
		q repo.Queryer,
		ref policy.Ref,
	) (settlementpolicy.Evaluator, error)
}

// Settings controls commission assessment, the Financial Core fee gate, and
// the settlement worker.
type Settings struct {
	// AssessmentEnabled turns on commission assessment and settlement planning
	// at activation. When false, activation sends a zero merchant transaction
	// fee and creates no plan (legacy behavior).
	AssessmentEnabled bool

	// FinancialCoreFeeEnabled allows a non-zero commission to be sent to
	// Financial Core as merchant_transaction_fee. It must stay false until
	// Financial Core confirms Option A semantics. With assessment enabled and
	// this gate closed, activation of a contract with non-zero commission fails.
	FinancialCoreFeeEnabled bool

	// BatchSize bounds the installments claimed and reconciled per run.
	BatchSize int

	// ClaimLease is the processing lease of a claimed installment. An
	// unresolved Execute keeps the claim until the lease expires, which is the
	// retry backoff; the retry reuses the same idempotency key.
	ClaimLease time.Duration

	// ReconcileDelay is how long a sent installment waits before GetStatus.
	ReconcileDelay time.Duration

	// ClaimOwner identifies this worker process in claim leases.
	ClaimOwner string
}

// UseCase owns merchant commission, settlement plans, and settlement payout.
type UseCase struct {
	agreement                  repo.Agreement
	historicalCommission       historicalAgreementCommission
	pool                       repo.Pool
	commission                 repo.MerchantCommission
	plan                       repo.MerchantSettlementPlan
	installment                repo.MerchantSettlementInstallment
	contract                   repo.Contract
	merchantProfile            repo.MerchantProfile
	checkoutDecisionAllocation repo.CheckoutDecisionAllocation
	policies                   PolicyResolver
	client                     extmerchantsettlement.Client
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
	contract repo.Contract,
	merchantProfile repo.MerchantProfile,
	checkoutDecisionAllocation repo.CheckoutDecisionAllocation,
	policies PolicyResolver,
	client extmerchantsettlement.Client,
	clk clock.Clock,
	logger log.Logger,
	settings Settings,
) (*UseCase, error) {
	const op = "merchantsettlementuc.New"

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if commission == nil || plan == nil || installment == nil {
		return nil, fmt.Errorf("%s: commission, plan, and installment repositories are required", op)
	}

	if contract == nil || merchantProfile == nil || checkoutDecisionAllocation == nil {
		return nil, fmt.Errorf("%s: contract, merchant profile, and allocation repositories are required", op)
	}

	if policies == nil {
		return nil, fmt.Errorf("%s: policy resolver is required", op)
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

	if settings.FinancialCoreFeeEnabled && !settings.AssessmentEnabled {
		return nil, fmt.Errorf("%s: financial core fee requires commission assessment", op)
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

	settings.ClaimOwner = strings.TrimSpace(settings.ClaimOwner)
	if settings.ClaimOwner == "" {
		return nil, fmt.Errorf("%s: claim owner is required", op)
	}

	return &UseCase{
		pool:                       pool,
		commission:                 commission,
		plan:                       plan,
		installment:                installment,
		contract:                   contract,
		merchantProfile:            merchantProfile,
		checkoutDecisionAllocation: checkoutDecisionAllocation,
		policies:                   policies,
		client:                     client,
		clock:                      clk,
		logger:                     logger,
		settings:                   settings,
	}, nil
}
