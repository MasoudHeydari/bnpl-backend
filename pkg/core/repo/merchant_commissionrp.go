package repo

import (
	"context"
	"encoding/json"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// CreateMerchantCommissionParams carries the facts of a new commission snapshot.
type CreateMerchantCommissionParams struct {
	// ContractID is the activated contract; one commission exists per contract.
	ContractID model.ContractID

	// MerchantProfileID is the merchant that owes the commission.
	MerchantProfileID model.MerchantProfileID

	// PurchaseChannel is the channel the purchase was made through.
	PurchaseChannel model.PurchaseChannel

	// FinancingPlanCode is the financing plan the contract was sold under.
	FinancingPlanCode string

	// GrossPurchaseAmountMinor, CommissionRateBPS, and CommissionAmountMinor
	// freeze the Policy-resolved commercial result.
	GrossPurchaseAmountMinor uint64
	CommissionRateBPS        int
	CommissionAmountMinor    uint64

	// Currency is the currency of every amount on the snapshot.
	Currency model.Currency

	// PolicyID and PolicyVersion identify the Policy that produced the rate.
	PolicyID      string
	PolicyVersion string

	// AgreementID is the governing merchant agreement when one was effective.
	AgreementID *model.AgreementID

	// Status is the initial lifecycle status.
	Status model.MerchantCommissionStatus

	// ActivationRecognizedAt is the authoritative activation instant.
	ActivationRecognizedAt time.Time

	// Metadata carries optional structured evidence; nil is stored as {}.
	Metadata json.RawMessage

	// CreatedAt is the creation time.
	CreatedAt time.Time
}

// UpdateMerchantCommissionStatusParams carries a commission lifecycle change.
type UpdateMerchantCommissionStatusParams struct {
	// ID identifies the commission.
	ID model.MerchantCommissionID

	// Status is the new lifecycle status.
	Status model.MerchantCommissionStatus

	// Metadata replaces the history metadata when non-nil.
	Metadata json.RawMessage

	// UpdatedAt is the modification time.
	UpdatedAt time.Time
}

// MerchantCommissionQueryer defines read-only merchant commission operations.
type MerchantCommissionQueryer interface {
	// GetByID returns the commission identified by id.
	GetByID(
		ctx context.Context,
		id model.MerchantCommissionID,
	) (model.MerchantCommission, error)

	// GetByContractID returns the commission of a contract. It reports
	// resource-not-found when the contract has no commission.
	GetByContractID(
		ctx context.Context,
		contractID model.ContractID,
	) (model.MerchantCommission, error)

	// GetQuoteByContractID returns the commission quote pinned before the
	// first Financial Core entitlement call. It reports resource-not-found
	// when no quote was pinned.
	GetQuoteByContractID(
		ctx context.Context,
		contractID model.ContractID,
	) (model.MerchantCommissionQuote, error)
}

// MerchantCommissionConnQueryer exposes merchant commission operations on a connection.
type MerchantCommissionConnQueryer interface {
	// MerchantCommissionQueryer provides shared merchant commission query operations.
	MerchantCommissionQueryer
}

// MerchantCommissionTxQueryer exposes transaction-scoped merchant commission operations.
type MerchantCommissionTxQueryer interface {
	// MerchantCommissionQueryer provides shared merchant commission query operations.
	MerchantCommissionQueryer

	// Create stores a new commission snapshot inside the current transaction.
	// A second commission for the same contract is reported as a conflict.
	Create(
		ctx context.Context,
		params CreateMerchantCommissionParams,
	) (model.MerchantCommission, error)

	// LockByContractID returns the contract's commission and locks it for
	// state changes. It reports resource-not-found when none exists.
	LockByContractID(
		ctx context.Context,
		contractID model.ContractID,
	) (model.MerchantCommission, error)

	// UpdateStatus changes the lifecycle status (and history metadata when
	// supplied) and returns the updated row.
	UpdateStatus(
		ctx context.Context,
		params UpdateMerchantCommissionStatusParams,
	) (model.MerchantCommission, error)

	// PinQuote stores quote unless the contract already has a pinned quote
	// and returns the pinned row. The first pin wins: a concurrent or later
	// call receives the earlier quote unchanged.
	PinQuote(
		ctx context.Context,
		quote model.MerchantCommissionQuote,
	) (model.MerchantCommissionQuote, error)
}

// MerchantCommission persists assessed merchant commission snapshots.
type MerchantCommission interface {
	// Conn binds the repository to a non-transactional connection scope.
	Conn(Conn) MerchantCommissionConnQueryer

	// Tx binds the repository to a transaction scope.
	Tx(Tx) MerchantCommissionTxQueryer
}
