package repo

import (
	"context"
	"encoding/json"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// FinancingPlanListFilter narrows a financing plan listing.
type FinancingPlanListFilter struct {
	// Status keeps only plans in this status when set.
	Status model.FinancingPlanStatus

	// CreditKind keeps only plans financing this credit kind when set.
	CreditKind model.CreditKind

	// CatalogVisibleOnly excludes plans that are not configured for discovery.
	CatalogVisibleOnly bool

	// AfterCode is an exclusive keyset cursor: only plans whose code sorts
	// after it are returned.
	AfterCode string

	// Limit is the maximum number of plans returned; it must be positive.
	Limit int
}

// FinancingPlanQueryer defines read-only financing plan operations.
type FinancingPlanQueryer interface {
	// GetByID returns the plan identified by id.
	GetByID(
		ctx context.Context,
		id model.FinancingPlanID,
	) (model.FinancingPlan, error)

	// GetByCode returns the plan with the given unique code.
	GetByCode(
		ctx context.Context,
		code string,
	) (model.FinancingPlan, error)

	// List returns plans ordered by code. An empty result is not an error.
	List(
		ctx context.Context,
		filter FinancingPlanListFilter,
	) ([]model.FinancingPlan, error)

	// GetVersion returns one version of a plan.
	GetVersion(
		ctx context.Context,
		planID model.FinancingPlanID,
		versionID model.FinancingPlanVersionID,
	) (model.FinancingPlanVersion, error)

	// GetVersionByNumber returns the plan version with the given version number.
	GetVersionByNumber(
		ctx context.Context,
		planID model.FinancingPlanID,
		version int,
	) (model.FinancingPlanVersion, error)

	// ListVersions returns every version of a plan ordered by version number.
	// An empty result is not an error.
	ListVersions(
		ctx context.Context,
		planID model.FinancingPlanID,
	) ([]model.FinancingPlanVersion, error)
}

// FinancingPlanConnQueryer exposes financing plan operations on a connection.
type FinancingPlanConnQueryer interface {
	// FinancingPlanQueryer provides shared financing plan query operations.
	FinancingPlanQueryer
}

// FinancingPlanTxQueryer exposes transaction-scoped financing plan operations.
type FinancingPlanTxQueryer interface {
	// FinancingPlanQueryer provides shared financing plan query operations.
	FinancingPlanQueryer

	// Create stores a new plan inside the current transaction. A duplicate code
	// is reported as a conflict.
	Create(
		ctx context.Context,
		code string,
		name string,
		creditKind model.CreditKind,
		status model.FinancingPlanStatus,
		catalog model.FinancingPlanCatalogRule,
		createdAt time.Time,
	) (model.FinancingPlan, error)

	// LockByID returns the plan and locks it for state changes. Version
	// creation, publication, activation, and retirement all lock the plan first.
	LockByID(
		ctx context.Context,
		id model.FinancingPlanID,
	) (model.FinancingPlan, error)

	// LockByIDs locks the exact plans in canonical ID order. Missing rows
	// are omitted; callers compare the requested identities.
	LockByIDs(ctx context.Context, ids []model.FinancingPlanID) ([]model.FinancingPlan, error)
	// GetVersionsByIDs returns immutable exact versions in one set-based read.
	GetVersionsByIDs(ctx context.Context, ids []model.FinancingPlanVersionID) ([]model.FinancingPlanVersion, error)
	// GetCurrentVersionsByPlanIDs reads the current versions of already locked plans.
	GetCurrentVersionsByPlanIDs(ctx context.Context, ids []model.FinancingPlanID) ([]model.FinancingPlanVersion, error)
	// UpdateLifecycle changes status and current version and returns the updated row.
	UpdateLifecycle(
		ctx context.Context,
		id model.FinancingPlanID,
		status model.FinancingPlanStatus,
		currentVersion int,
		updatedAt time.Time,
	) (model.FinancingPlan, error)

	// CreateVersion stores the next draft version of a plan. The version number
	// is allocated as max+1 and the caller must hold the plan lock.
	CreateVersion(
		ctx context.Context,
		planID model.FinancingPlanID,
		installmentCount int,
		initialPaymentRequired bool,
		scheduleJSON json.RawMessage,
		createdBy model.SubjectID,
		createdAt time.Time,
	) (model.FinancingPlanVersion, error)

	// LockVersion returns one version of a plan and locks it.
	LockVersion(
		ctx context.Context,
		planID model.FinancingPlanID,
		versionID model.FinancingPlanVersionID,
	) (model.FinancingPlanVersion, error)

	// MarkVersionPublished records the one-time publication of a draft version
	// and returns the updated row. Publishing an already published version is
	// reported as a conflict.
	MarkVersionPublished(
		ctx context.Context,
		versionID model.FinancingPlanVersionID,
		publishedAt time.Time,
		publishedBy model.SubjectID,
	) (model.FinancingPlanVersion, error)
}

// FinancingPlan persists Financing Plans and their immutable versions.
type FinancingPlan interface {
	// Conn binds the repository to a non-transactional connection scope.
	Conn(Conn) FinancingPlanConnQueryer

	// Tx binds the repository to a transaction scope.
	Tx(Tx) FinancingPlanTxQueryer
}
