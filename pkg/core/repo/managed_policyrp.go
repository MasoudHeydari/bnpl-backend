package repo

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ManagedPolicyReader reads definitions, versions, and assignments without
// resolving business rules. Listing uses bounded keyset pagination.
type ManagedPolicyReader interface {
	ListDecisionReasons(context.Context, model.DecisionID) ([]model.DecisionReason, error)
	// OriginalDecisionEvidence returns the first evidence row per decision in one query.
	OriginalDecisionEvidence(context.Context, []model.DecisionID) ([]model.DecisionReason, error)
	GetPolicy(context.Context, uuid.UUID) (model.ManagedPolicy, error)
	ListPolicies(context.Context, uuid.UUID, int) ([]model.ManagedPolicy, error)
	GetVersion(context.Context, uuid.UUID) (model.ManagedPolicyVersion, error)
	GetPublishedVersion(context.Context, string, uuid.UUID, int) (model.ManagedPolicyVersion, error)
	ListVersions(context.Context, uuid.UUID, int, int) ([]model.ManagedPolicyVersion, error)
	GetAssignment(context.Context, uuid.UUID) (model.ManagedPolicyAssignment, error)
	ListAssignments(context.Context, uuid.UUID, int) ([]model.ManagedPolicyAssignment, error)
	// RuntimeRevision and RuntimeCandidates are read under the shared family
	// fence. Candidates includes future intervals, so scheduled activation
	// and expiry do not require a cache refresh.
	ScopeExists(context.Context, string, string) (bool, error)
	OwnerGroup(context.Context, model.CreditOwnerID) (string, error)
	RuntimeRevision(context.Context, string) (int64, error)
	RuntimeCandidates(context.Context, string, string, string, time.Time) ([]model.ManagedPolicyCandidate, error)
	// Candidates returns effective published candidates for a specific scope.
	Candidates(context.Context, string, string, string, time.Time) ([]model.ManagedPolicyCandidate, error)
}

// ManagedPolicyTx permits lifecycle transitions only in a transaction. The
// family fence serializes administrative changes and final policy selection.
type ManagedPolicyTx interface {
	ManagedPolicyReader
	LockFamily(context.Context, string, bool) error
	LockMembershipConfiguration(context.Context) error
	LockCommand(context.Context, string, uuid.UUID) error
	GetCommandReceipt(context.Context, string, uuid.UUID) (model.PolicyCommandReceipt, error)
	InsertCommandReceipt(context.Context, string, uuid.UUID, uuid.UUID, uuid.UUID, string, json.RawMessage) error
	HasDraftEditor(context.Context, uuid.UUID, uuid.UUID) (bool, error)
	InsertPolicy(context.Context, model.ManagedPolicy) error
	InsertVersion(context.Context, model.ManagedPolicyVersion) error
	UpdateDraft(context.Context, model.ManagedPolicyVersion, int) error
	Publish(context.Context, uuid.UUID, int, uuid.UUID, time.Time) error
	InsertAssignment(context.Context, model.ManagedPolicyAssignment) error
	CloseAssignment(context.Context, uuid.UUID, time.Time, time.Time) error
	HasPriorityConflict(context.Context, model.ManagedPolicyAssignment) (bool, error)
	// CountRuntimeCandidates uses the same published, nonempty, nonexpired
	// candidate set as the snapshot, including all future intervals.
	CountRuntimeCandidates(context.Context, string, string, string, time.Time) (int, error)
	InsertDecisionReason(context.Context, model.DecisionReason) error
}

// ManagedPolicy binds domain policy storage to connection/transaction scopes.
type ManagedPolicy interface {
	Conn(Conn) ManagedPolicyReader
	Tx(Tx) ManagedPolicyTx
}
