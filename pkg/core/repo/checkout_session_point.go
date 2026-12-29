package repo

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// CheckoutSessionPointTxQueryer is the internal source fence for point offers.
// It does not expose an operational Checkout Session or authorize a purchase.
type CheckoutSessionPointTxQueryer interface {
	// LockPointOfferSource locks the already identified checkout revision,
	// the merchant lifecycle fence and the exact still-usable link version.
	// Callers must supply the verified merchant, customer and point separately
	// from request data and must establish commercial authority independently.
	LockPointOfferSource(context.Context, model.PointCheckoutSource) (model.PointCheckoutSource, error)
	ReadLockedPointCheckoutTerms(context.Context, model.PointCheckoutSource) (PointCheckoutTerms, error)
	PreparePointCheckout(context.Context, PointCheckoutPreparation) (model.PointCheckoutSource, error)
	BindPointCheckoutDecision(context.Context, model.PointCheckoutDecisionSource) error
	GetPointCheckoutDecisionSource(context.Context, model.DecisionID) (model.PointCheckoutDecisionSource, error)
	AttachPointCheckoutDecision(context.Context, model.PointCheckoutDecisionSource) error
	LockBoundPointCheckoutDecision(context.Context, model.PointCheckoutSource) (model.DecisionID, error)
	ReadPointCheckoutCommitment(context.Context, model.PointCheckoutSource) (PointCheckoutCommitmentLink, error)
	AttachPointCheckoutContract(context.Context, model.PointCheckoutSource, model.DecisionID, model.ContractID, model.SettlementDestinationReference) error
	// LockPublishedPointCheckoutByContractID locks the published Point session
	// bound to an already identified contract. Outlet sessions are excluded.
	LockPublishedPointCheckoutByContractID(context.Context, model.ContractID) (PointCheckoutSourceLock, error)
	// ReadPointFinancialConfirmationByContract returns the durable claim for a
	// contract. Historical reads remain valid after revocation or suspension.
	ReadPointFinancialConfirmationByContract(context.Context, model.ContractID) (model.PointCheckoutFinancialConfirmation, error)
}

// PointCheckoutSourceLock is the locked published Point session identity for a
// contract. Published sessions persist their actual lifecycle state.
type PointCheckoutSourceLock struct {
	Source     model.PointCheckoutSource
	ContractID model.ContractID
	DecisionID model.DecisionID
}

// PointCheckoutCommitmentLink exposes exact internal bindings, never tokens.
type PointCheckoutCommitmentLink struct {
	DecisionID            *model.DecisionID                      `db:"decision_id"`
	ContractID            *model.ContractID                      `db:"contract_id"`
	DestinationID         *model.ExternalSettlementDestinationID `db:"settlement_destination_id"`
	DestinationVersion    *int64                                 `db:"settlement_destination_version"`
	DestinationObservedAt *time.Time                             `db:"settlement_destination_observed_at"`
}

// SettlementDestination returns the exact persisted observation, if complete.
func (l PointCheckoutCommitmentLink) SettlementDestination() model.SettlementDestinationReference {
	if l.DestinationID == nil || l.DestinationVersion == nil || l.DestinationObservedAt == nil {
		return model.SettlementDestinationReference{}
	}

	return model.SettlementDestinationReference{
		ID: *l.DestinationID, Version: *l.DestinationVersion, ObservedAt: l.DestinationObservedAt.UTC(),
	}
}

// PointCheckoutTerms are immutable inputs read under the existing point checkout fence.
type PointCheckoutTerms struct {
	PublishedActivationRevision int64                      `db:"published_activation_revision"`
	AmountMinor                 uint64                     `db:"requested_amount_minor"`
	Currency                    model.Currency             `db:"currency"`
	ContractID                  *model.ContractID          `db:"contract_id"`
	PublicToken                 model.CheckoutSessionToken `db:"public_token"`
	ReturnURL                   string                     `db:"return_url"`
}

// PointCheckoutPreparation holds trusted inputs to an internal, unavailable checkout.
type PointCheckoutPreparation struct {
	// SourceLinkToken resolves the exact point version inside the transaction
	// when Scope and LinkID have not already been resolved by a trusted caller.
	SourceLinkToken string
	// PublishedActivationRevision is positive only for an explicitly published
	// link resolved by a trusted caller. Zero remains the internal shadow lane.
	PublishedActivationRevision int64
	Scope                       model.MerchantPointPaymentLinkScope
	LinkID                      model.MerchantPaymentLinkID
	CustomerID                  model.CustomerID
	CommandID                   uuid.UUID
	AmountMinor                 uint64
	Description                 string
	Currency                    model.Currency
	Token                       model.CheckoutSessionToken
	ReturnURL                   string
	Now                         time.Time
	ExpiresAt                   time.Time
}

// PointCheckoutPlanTxQueryer reads the immutable plan binding for an exact
// published source. For internal shadow sources the zero value denotes no
// published plan.
type PointCheckoutPlanTxQueryer interface {
	ReadPointCheckoutPlan(context.Context, model.PointCheckoutSource) (model.PointActivationPlanSelection, error)
}

// PointCheckoutPlanSelectionTxQueryer supersedes an editable point offer only
// before a contract, confirmation or financial claim exists. The caller holds
// the exact source generation lock, and the replacement Decision is atomic.
type PointCheckoutPlanSelectionTxQueryer interface {
	SupersedePointCheckoutSelection(context.Context, model.PointCheckoutSource, model.FinancingPlanVersionID) (model.PointCheckoutSource, error)
}
