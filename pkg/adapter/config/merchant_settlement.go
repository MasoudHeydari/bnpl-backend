package config

import (
	"fmt"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/identifier"
	"github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantsettlementuc"
)

const (
	defaultMerchantSettlementBatchSize      = 50
	defaultMerchantSettlementClaimLease     = 5 * time.Minute
	defaultMerchantSettlementReconcileDelay = time.Minute
	defaultMerchantSettlementWorkerID       = "bnpl-merchant-settlement"
)

// MerchantSettlement configures merchant commission assessment and payout.
//
// Commission assessment is mandatory. FinancialCoreFeeEnabled only permits
// transport of a non-zero merchant_transaction_fee to Financial Core. Keep it
// false until Financial Core confirms Option A semantics.
type MerchantSettlement struct {
	// FinancialCoreFeeEnabled allows sending non-zero merchant transaction fees.
	FinancialCoreFeeEnabled bool `yaml:"financial_core_fee_enabled"`

	// BatchSize bounds installments claimed and reconciled per run.
	BatchSize int `yaml:"batch_size"`

	// ClaimLease is the processing lease and the retry backoff of an
	// unresolved Execute.
	ClaimLease time.Duration `yaml:"claim_lease"`

	// ReconcileDelay is how long a sent installment waits before GetStatus.
	ReconcileDelay time.Duration `yaml:"reconcile_delay"`

	SuccessfulPayoutReconcileDelay time.Duration `yaml:"successful_payout_reconcile_delay"`

	// WorkerID prefixes the per-process claim owner.
	WorkerID string `yaml:"worker_id"`
}

// ApplyDefaults fills unset worker settings.
func (m *MerchantSettlement) ApplyDefaults() {
	if m.BatchSize == 0 {
		m.BatchSize = defaultMerchantSettlementBatchSize
	}

	if m.ClaimLease == 0 {
		m.ClaimLease = defaultMerchantSettlementClaimLease
	}

	if m.ReconcileDelay == 0 {
		m.ReconcileDelay = defaultMerchantSettlementReconcileDelay
	}

	if m.SuccessfulPayoutReconcileDelay == 0 {
		m.SuccessfulPayoutReconcileDelay = 24 * time.Hour
	}

	if strings.TrimSpace(m.WorkerID) == "" {
		m.WorkerID = defaultMerchantSettlementWorkerID
	}
}

// Validate checks merchant settlement settings after defaults.
func (m MerchantSettlement) Validate() error {
	const op = "config.MerchantSettlement.Validate"

	m.ApplyDefaults()

	if m.BatchSize < 0 {
		return fmt.Errorf("%s: batch_size must be positive", op)
	}

	if m.ClaimLease < 0 {
		return fmt.Errorf("%s: claim_lease must be positive", op)
	}

	if m.SuccessfulPayoutReconcileDelay < 0 {
		return fmt.Errorf("%s: successful_payout_reconcile_delay must be positive", op)
	}

	if m.ReconcileDelay < 0 {
		return fmt.Errorf("%s: reconcile_delay must not be negative", op)
	}

	return nil
}

func (c *Config) validateMerchantSettlement() error {
	const op = "config.Config.validateMerchantSettlement"

	if err := c.Usecases.MerchantSettlement.Validate(); err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	financialCore := c.External.FinancialCore
	if code := financialCore.SettlementProviderCode; code != "" {
		if strings.TrimSpace(code) != code || (strings.TrimSpace(financialCore.Provider) != "grpc" && strings.TrimSpace(financialCore.Provider) != "fake") {
			return fmt.Errorf("%s: settlement_provider_code requires an exact approved code and the grpc or fake provider", op)
		}
	}

	if err := financialCore.MerchantSettlement.Validate(financialCore.Provider); err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	return nil
}

// NewMerchantSettlementUseCase constructs commission assessment, settlement
// planning, and the settlement worker use case.
func (c *Config) NewMerchantSettlementUseCase(
	pool repo.Pool,
	commission repo.MerchantCommission,
	plan repo.MerchantSettlementPlan,
	installment repo.MerchantSettlementInstallment,
	adjustment repo.MerchantSettlementAdjustment,
	contract repo.Contract,
	merchantProfile repo.MerchantProfile,
	checkoutDecisionAllocation repo.CheckoutDecisionAllocation,
	agreement merchantsettlementuc.AgreementRepository,
	policies merchantsettlementuc.PolicyResolver,
	historicalCommission merchantsettlementuc.HistoricalCommissionEvaluator,
	historicalSettlement merchantsettlementuc.HistoricalSettlementEvaluator,
	client extmerchantsettlement.Client,
	clk clock.Clock,
	logger log.Logger,
	idGenerator identifier.Generator,
) (*merchantsettlementuc.UseCase, error) {
	return c.Usecases.MerchantSettlement.newUseCase(
		pool,
		commission,
		plan,
		installment,
		adjustment,
		contract,
		merchantProfile,
		checkoutDecisionAllocation,
		agreement,
		policies,
		historicalCommission,
		historicalSettlement,
		client,
		clk,
		logger,
		idGenerator,
	)
}

func (m MerchantSettlement) newUseCase(
	pool repo.Pool,
	commission repo.MerchantCommission,
	plan repo.MerchantSettlementPlan,
	installment repo.MerchantSettlementInstallment,
	adjustment repo.MerchantSettlementAdjustment,
	contract repo.Contract,
	merchantProfile repo.MerchantProfile,
	checkoutDecisionAllocation repo.CheckoutDecisionAllocation,
	agreement merchantsettlementuc.AgreementRepository,
	policies merchantsettlementuc.PolicyResolver,
	historicalCommission merchantsettlementuc.HistoricalCommissionEvaluator,
	historicalSettlement merchantsettlementuc.HistoricalSettlementEvaluator,
	client extmerchantsettlement.Client,
	clk clock.Clock,
	logger log.Logger,
	idGenerator identifier.Generator,
) (*merchantsettlementuc.UseCase, error) {
	m.ApplyDefaults()

	return merchantsettlementuc.New(
		pool,
		commission,
		plan,
		installment,
		adjustment,
		contract,
		merchantProfile,
		checkoutDecisionAllocation,
		agreement,
		policies,
		historicalCommission,
		historicalSettlement,
		client,
		extmerchantsettlement.UnavailableRecoveryStatus{},
		clk,
		logger,
		merchantsettlementuc.Settings{
			FinancialCoreFeeEnabled:        m.FinancialCoreFeeEnabled,
			BatchSize:                      m.BatchSize,
			ClaimLease:                     m.ClaimLease,
			ReconcileDelay:                 m.ReconcileDelay,
			SuccessfulPayoutReconcileDelay: m.SuccessfulPayoutReconcileDelay,
			ClaimOwner:                     strings.TrimSpace(m.WorkerID) + ":" + idGenerator.Generate(),
		},
	)
}
