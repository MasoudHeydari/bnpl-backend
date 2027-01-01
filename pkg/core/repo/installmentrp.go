package repo

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
)

// InstallmentQueryer defines read-only installment operations.
type InstallmentQueryer interface {
	// GetByID returns an installment by id.
	GetByID(ctx context.Context, id model.InstallmentID) (model.Installment, error)

	// ListByContractID returns installments for a contract ordered by installment_order.
	ListByContractID(ctx context.Context, contractID model.ContractID) ([]model.Installment, error)

	// ListByDecisionID returns installments for a decision ordered by installment_order.
	ListByDecisionID(ctx context.Context, decisionID model.DecisionID) ([]model.Installment, error)

	// ListUnpaidByContractIDs returns the unpaid (scheduled, due, overdue)
	// installments of the given contracts ordered by contract_id, then
	// installment_order. It does not filter by contract status.
	//
	// An empty contractIDs slice or an empty result is not an error.
	ListUnpaidByContractIDs(
		ctx context.Context,
		contractIDs []model.ContractID,
	) ([]model.Installment, error)

	// ListUnpaidByCustomerID returns unpaid contract installments for a
	// customer profile using keyset pagination ordered by due_at ASC, id ASC.
	//
	// Unpaid means status in scheduled, due, or overdue, with contract_id set.
	ListUnpaidByCustomerID(
		ctx context.Context,
		customerID model.CustomerID,
		page pagination.KeysetRequest,
	) ([]model.Installment, error)

	// ListReminderCandidatePage returns all eligible reminder installments for
	// the next customerLimit customers after afterCustomerID (exclusive keyset;
	// a zero afterCustomerID starts from the beginning).
	//
	// Eligibility: unpaid statuses on active contracts (or canceling contracts
	// while a Default Episode is active). The due_at window covers Pre-Due
	// lead, DueToday, and grace lookback. Customers with an active Default
	// Episode remain discoverable even when due_at falls before dueAtFrom.
	// Customers are not excluded merely because they already have a reminder
	// for businessDate — multiple independent installment notifications may
	// share one calendar day. Durable semantic idempotency at persist time
	// prevents duplicates.
	//
	// Results never truncate mid-customer: every matching installment for each
	// selected customer is returned, ordered by customer_id, due_at, id.
	// Results are enriched with ExternalCustomerID and whether a non-terminal
	// installment repayment / checkout-first payment attempt currently exists.
	// businessTimezone must be an IANA name matching clock.BusinessLocation
	// (for example Asia/Tehran). Grace calendar boundaries must not use the
	// PostgreSQL session TimeZone.
	ListReminderCandidatePage(
		ctx context.Context,
		dueAtFrom time.Time,
		dueAtTo time.Time,
		businessDate time.Time,
		afterCustomerID model.CustomerID,
		customerLimit int,
		businessTimezone string,
	) ([]ReminderCandidate, error)

	// ListNextPayablePerContractByCustomerID returns the earliest unpaid
	// installment (by installment_order) for each active contract owned by the
	// customer. Results are ordered by due_at ASC, id ASC.
	//
	// This is the authoritative candidate set for cross-contract repayment
	// priority selection and is not page-scoped.
	ListNextPayablePerContractByCustomerID(
		ctx context.Context,
		customerID model.CustomerID,
	) ([]model.Installment, error)

	// ListDueUnpaidByCustomerID returns every unpaid installment for the
	// customer whose contractual due_at is at or before asOf, or whose status
	// is already due/overdue. Results are ordered by due_at ASC, id ASC and
	// are not artificially truncated.
	ListDueUnpaidByCustomerID(
		ctx context.Context,
		customerID model.CustomerID,
		asOf time.Time,
	) ([]model.Installment, error)

	// CountUnpaidByCustomerID returns the number of unpaid active-contract
	// installments owned by the customer.
	CountUnpaidByCustomerID(
		ctx context.Context,
		customerID model.CustomerID,
	) (int, error)

	// ListCollectionsObligationsByCustomerID returns every unpaid installment on
	// active contracts for the customer, enriched with whether a non-terminal
	// payment attempt currently exists. Results are not artificially truncated.
	ListCollectionsObligationsByCustomerID(
		ctx context.Context,
		customerID model.CustomerID,
	) ([]CollectionsObligation, error)

	// ListCollectionsObligationsForCreditOwner loads unpaid obligations across
	// every account of the requesting customer's legal person. Eligibility
	// guard only — never expose through customer installment history APIs.
	ListCollectionsObligationsForCreditOwner(
		ctx context.Context,
		requestingCustomer model.CustomerID,
	) ([]CollectionsObligation, error)

	// HasDueUnpaidForCreditOwner reports whether any account of the legal
	// person has a due/overdue unpaid installment as of asOf.
	HasDueUnpaidForCreditOwner(
		ctx context.Context,
		requestingCustomer model.CustomerID,
		asOf time.Time,
	) (bool, error)

	// ListCollectionsAssessmentCustomerPage returns the next customerLimit
	// distinct customer IDs that need collections assessment after
	// afterCustomerID (exclusive keyset). Candidates include customers with
	// unpaid active-contract installments that are due or grace-elapsed as of
	// asOf, and customers with an active default episode.
	ListCollectionsAssessmentCustomerPage(
		ctx context.Context,
		asOf time.Time,
		afterCustomerID model.CustomerID,
		customerLimit int,
	) ([]model.CustomerID, error)
}

// CollectionsObligation is an unpaid installment considered for collections
// default entry / recovery evaluation.
type CollectionsObligation struct {
	HasUnresolvedAdjustment   bool
	HasUnresolvedCancellation bool
	// Installment is the unpaid schedule installment.
	Installment model.Installment

	// HasUnresolvedPayment is true when a non-terminal payment attempt exists
	// for the installment.
	HasUnresolvedPayment bool
}

// ReminderCandidate is an unpaid installment considered for repayment reminder
// evaluation, enriched with recipient and payment-in-flight facts.
type ReminderCandidate struct {
	// Installment is the unpaid schedule installment.
	Installment model.Installment

	// ExternalCustomerID is the Identity / Customer Reference identifier for SMS.
	ExternalCustomerID model.ExternalCustomerID

	// HasUnresolvedPayment is true when a non-terminal payment attempt exists
	// for the installment.
	HasUnresolvedPayment bool
}

// InstallmentConnQueryer exposes installment operations on a connection.
type InstallmentConnQueryer interface {
	// InstallmentQueryer provides shared installment query operations.
	InstallmentQueryer
}

// InstallmentTxQueryer exposes transaction-scoped installment operations.
type InstallmentTxQueryer interface {
	ListByContractIDs(ctx context.Context, ids []model.ContractID) ([]model.Installment, error)

	// MarkCollectionPaid applies the exact posted installment set atomically.
	MarkCollectionPaid(ctx context.Context, postings []CollectionInstallmentPosting, paidAt, updatedAt time.Time) error

	// LockByIDs locks the exact requested rows in ascending identifier order.
	LockByIDs(ctx context.Context, ids []model.InstallmentID) ([]model.Installment, error)

	// CancelUnpaidByContractID cancels the locked unpaid schedule after a verified financing receipt.
	CancelUnpaidByContractID(context.Context, model.ContractID, time.Time) (int64, error)
	HasUnreleasedRepaymentClaims(context.Context, model.ContractID) (bool, error)
	// InstallmentQueryer provides shared installment query operations.
	InstallmentQueryer

	// LockByDecisionID returns and locks installments for a decision ordered by installment_order.
	LockByDecisionID(
		ctx context.Context,
		decisionID model.DecisionID,
	) ([]model.Installment, error)

	// LockByID returns and locks an installment row for update.
	LockByID(ctx context.Context, installmentID model.InstallmentID) (model.Installment, error)

	// LockByContractID returns and locks all installments attached to a contract.
	// Contract-scoped workflows use this after locking the Contract row to
	// serialize against installment lifecycle jobs without reversing lock order.
	LockByContractID(ctx context.Context, contractID model.ContractID) ([]model.Installment, error)

	// AttachContractToOfferedByDecisionID sets contract_id on offered installments for a decision.
	AttachContractToOfferedByDecisionID(
		ctx context.Context,
		decisionID model.DecisionID,
		contractID model.ContractID,
		updatedAt time.Time,
	) (int64, error)

	// MarkPaid marks an installment paid.
	MarkPaid(
		ctx context.Context,
		installmentID model.InstallmentID,
		contractID model.ContractID,
		paidAmountMinor uint64,
		paidAt time.Time,
		updatedAt time.Time,
	) (model.Installment, error)

	// UpdateOfferedDueAt finalizes an offered installment due date before activation.
	// It refuses to mutate installments that have already left the offered state.
	UpdateOfferedDueAt(
		ctx context.Context,
		installmentID model.InstallmentID,
		dueAt time.Time,
		updatedAt time.Time,
	) (model.Installment, error)

	// MarkScheduledOrDue transitions an offered installment to scheduled or due.
	MarkScheduledOrDue(
		ctx context.Context,
		installmentID model.InstallmentID,
		contractID model.ContractID,
		nextStatus model.InstallmentStatus,
		updatedAt time.Time,
	) (model.Installment, error)

	// Create stores an installment row inside the current transaction.
	Create(
		ctx context.Context,
		decisionID model.DecisionID,
		contractID *model.ContractID,
		customerID model.CustomerID,
		merchantProfileID model.MerchantProfileID,
		merchantOutletID *model.MerchantOutletID,
		installmentOrder int,
		currency model.Currency,
		principalAmountMinor uint64,
		upfrontAmountMinor uint64,
		baseFeeAmountMinor uint64,
		totalAmountMinor uint64,
		dueAt time.Time,
		gracePeriodDays uint,
		collectionsPolicyID string,
		collectionsPolicyVersion string,
		collectionsDefaultAfterDays uint,
		status model.InstallmentStatus,
		paidAmountMinor uint64,
		paidAt *time.Time,
		createdAt time.Time,
		updatedAt time.Time,
	) (model.Installment, error)

	// ClaimScheduledDue locks scheduled installments whose due_at has passed.
	ClaimScheduledDue(
		ctx context.Context,
		now time.Time,
		limit int,
	) ([]model.Installment, error)

	// MarkDue transitions a scheduled installment to due.
	MarkDue(
		ctx context.Context,
		installmentID model.InstallmentID,
		updatedAt time.Time,
	) (model.Installment, error)

	// ClaimDueOverdueEligible locks due installments whose grace period has elapsed.
	ClaimDueOverdueEligible(
		ctx context.Context,
		now time.Time,
		limit int,
	) ([]model.Installment, error)

	// ClaimOverdueForLateFee locks overdue unsettled installments that are not
	// frozen by an active non-terminal payment attempt or repayment-batch claim.
	ClaimOverdueForLateFee(
		ctx context.Context,
		now time.Time,
		limit int,
	) ([]model.Installment, error)

	// MarkOverdue transitions a due installment to overdue.
	MarkOverdue(
		ctx context.Context,
		installmentID model.InstallmentID,
		updatedAt time.Time,
	) (model.Installment, error)

	// ExpireOfferedByContractID marks offered installments expired for a contract.
	ExpireOfferedByContractID(
		ctx context.Context,
		contractID model.ContractID,
		updatedAt time.Time,
	) (int64, error)

	// ExpireDueOfferedByAllocationExpiry marks offered installments expired when
	// their parent checkout decision allocation has expired.
	//
	// Installments already attached to a contract are excluded.
	ExpireDueOfferedByAllocationExpiry(
		ctx context.Context,
		now time.Time,
		updatedAt time.Time,
		limit int,
	) ([]model.Installment, error)

	// ExpireOfferedByDecisionIDs expires unattached offered installments for an
	// exact decision-allocation batch claimed by the caller.
	ExpireOfferedByDecisionIDs(
		ctx context.Context,
		decisionIDs []model.DecisionID,
		updatedAt time.Time,
	) (int64, error)
}

// Installment persists checkout installment offer rows.
type Installment interface {
	// Conn binds the repository to a non-transactional connection scope.
	Conn(Conn) InstallmentConnQueryer

	// Tx binds the repository to a transaction scope.
	Tx(Tx) InstallmentTxQueryer
}
