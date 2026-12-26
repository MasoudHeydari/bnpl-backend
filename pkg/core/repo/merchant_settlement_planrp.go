package repo

import (
	"context"
	"encoding/json"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// CreateMerchantSettlementPlanParams carries the facts of a new settlement plan.
type CreateMerchantSettlementPlanParams struct {
	// ContractID is the activated contract; one plan exists per contract.
	ContractID model.ContractID

	// MerchantCommissionID is the commission of the same contract.
	MerchantCommissionID model.MerchantCommissionID

	// MerchantProfileID is the merchant that receives the net settlement.
	MerchantProfileID model.MerchantProfileID

	// GrossPurchaseAmountMinor, CommissionAmountMinor, and
	// NetSettlementAmountMinor freeze the settlement economics; net must equal
	// gross minus commission.
	GrossPurchaseAmountMinor uint64
	CommissionAmountMinor    uint64
	NetSettlementAmountMinor uint64

	// Currency is the currency of every amount on the plan.
	Currency model.Currency

	// PolicyID and PolicyVersion identify the Policy that produced the schedule.
	PolicyID      string
	PolicyVersion string

	// AgreementID is the governing merchant agreement when one was effective.
	AgreementID *model.AgreementID

	// Status is the initial lifecycle status.
	Status model.MerchantSettlementPlanStatus

	// ActivationRecognizedAt is the authoritative activation instant.
	ActivationRecognizedAt time.Time

	// Metadata carries optional structured evidence; nil is stored as {}.
	Metadata json.RawMessage

	// CreatedAt is the creation time.
	CreatedAt time.Time
}

// UpdateMerchantSettlementPlanStatusParams carries a plan lifecycle change.
type UpdateMerchantSettlementPlanStatusParams struct {
	// ID identifies the plan.
	ID model.MerchantSettlementPlanID

	// Status is the new lifecycle status.
	Status model.MerchantSettlementPlanStatus

	// RecoverableAmountMinor replaces the recoverable amount when non-nil.
	RecoverableAmountMinor *uint64

	// Metadata replaces the history metadata when non-nil.
	Metadata json.RawMessage

	// UpdatedAt is the modification time.
	UpdatedAt time.Time
}

// MerchantSettlementPlanQueryer defines read-only merchant settlement plan operations.
type MerchantSettlementPlanQueryer interface {
	// GetByID returns the plan identified by id.
	GetByID(
		ctx context.Context,
		id model.MerchantSettlementPlanID,
	) (model.MerchantSettlementPlan, error)

	// GetByContractID returns the plan of a contract. It reports
	// resource-not-found when the contract has no plan.
	GetByContractID(
		ctx context.Context,
		contractID model.ContractID,
	) (model.MerchantSettlementPlan, error)
}

// MerchantSettlementPlanConnQueryer exposes merchant settlement plan operations on a connection.
type MerchantSettlementPlanConnQueryer interface {
	// MerchantSettlementPlanQueryer provides shared plan query operations.
	MerchantSettlementPlanQueryer
}

// MerchantSettlementPlanTxQueryer exposes transaction-scoped merchant settlement plan operations.
type MerchantSettlementPlanTxQueryer interface {
	// MerchantSettlementPlanQueryer provides shared plan query operations.
	MerchantSettlementPlanQueryer

	// Create stores a new plan inside the current transaction. A second plan
	// for the same contract is reported as a conflict.
	Create(
		ctx context.Context,
		params CreateMerchantSettlementPlanParams,
	) (model.MerchantSettlementPlan, error)

	// LockByID returns the plan and locks it for state changes.
	LockByID(
		ctx context.Context,
		id model.MerchantSettlementPlanID,
	) (model.MerchantSettlementPlan, error)

	// LockByContractID returns the contract's plan and locks it for state
	// changes. It reports resource-not-found when none exists.
	LockByContractID(
		ctx context.Context,
		contractID model.ContractID,
	) (model.MerchantSettlementPlan, error)

	// UpdateStatus changes the lifecycle status (and recoverable amount and
	// history metadata when supplied) and returns the updated row.
	UpdateStatus(
		ctx context.Context,
		params UpdateMerchantSettlementPlanStatusParams,
	) (model.MerchantSettlementPlan, error)
}

// MerchantSettlementPlan persists merchant settlement plans.
type MerchantSettlementPlan interface {
	// Conn binds the repository to a non-transactional connection scope.
	Conn(Conn) MerchantSettlementPlanConnQueryer

	// Tx binds the repository to a transaction scope.
	Tx(Tx) MerchantSettlementPlanTxQueryer
}
