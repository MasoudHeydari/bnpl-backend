package model

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// ManagedPolicy is the stable identity of a business-owned policy. Definitions
// are separate from immutable published versions and effective assignments.
type ManagedPolicy struct {
	ID        uuid.UUID `db:"id" json:"id"`
	Family    string    `db:"family" json:"family"`
	Code      string    `db:"code" json:"code"`
	Name      string    `db:"name" json:"name"`
	CreatedBy uuid.UUID `db:"created_by" json:"created_by"`
	CreatedAt time.Time `db:"created_at" json:"created_at"`
}

// ManagedPolicyVersion contains one typed configuration and predicate document.
// Revision is an optimistic-lock token for drafts; publication freezes content.
type ManagedPolicyVersion struct {
	ID               uuid.UUID       `db:"id" json:"id"`
	PolicyID         uuid.UUID       `db:"policy_id" json:"policy_id"`
	Version          int             `db:"version" json:"version"`
	Revision         int             `db:"revision" json:"revision"`
	SchemaVersion    int             `db:"schema_version" json:"schema_version"`
	EvaluatorVersion string          `db:"evaluator_version" json:"evaluator_version"`
	Configuration    json.RawMessage `db:"configuration" json:"configuration"`
	Conditions       json.RawMessage `db:"conditions" json:"conditions"`
	CreatedBy        uuid.UUID       `db:"created_by" json:"created_by"`
	CreatedAt        time.Time       `db:"created_at" json:"created_at"`
	UpdatedAt        time.Time       `db:"updated_at" json:"updated_at"`
	UpdatedBy        uuid.UUID       `db:"updated_by" json:"updated_by"`
	PublishedAt      *time.Time      `db:"published_at" json:"published_at"`
	PublishedBy      *uuid.UUID      `db:"published_by" json:"published_by"`
}

// ManagedPolicyAssignment is a historical effective interval. Reordering or
// reactivation creates a new interval rather than rewriting the old priority.
type ManagedPolicyAssignment struct {
	ID            uuid.UUID  `db:"id" json:"id"`
	VersionID     uuid.UUID  `db:"managed_version_id" json:"version_id"`
	Family        string     `db:"policy_family" json:"family"`
	PolicyID      string     `db:"policy_id" json:"policy_id"`
	PolicyVersion string     `db:"policy_version" json:"policy_version"`
	Scope         string     `db:"subject_type" json:"scope"`
	SubjectID     string     `db:"subject_id" json:"subject_id"`
	Priority      int        `db:"priority" json:"priority"`
	Reason        string     `db:"reason" json:"reason"`
	ValidFrom     time.Time  `db:"valid_from" json:"valid_from"`
	ValidUntil    *time.Time `db:"valid_until" json:"valid_until"`
	CreatedBy     string     `db:"created_by" json:"created_by"`
	CreatedAt     time.Time  `db:"created_at" json:"created_at"`
	UpdatedAt     time.Time  `db:"updated_at" json:"updated_at"`
}

// ManagedPolicyCandidate is a published version joined to its assignment. It
// carries no customer data and is safe to use as an evaluator input.
type ManagedPolicyCandidate struct {
	ManagedPolicyAssignment
	SchemaVersion    int             `db:"schema_version"`
	EvaluatorVersion string          `db:"evaluator_version"`
	Configuration    json.RawMessage `db:"configuration"`
	Conditions       json.RawMessage `db:"conditions"`
}

// DecisionReason stores structured evidence for a significant decision, not a
// record of each routine operation or policy evaluation.
type DecisionReason struct {
	DecisionID  DecisionID      `db:"decision_id" json:"decision_id"`
	Sequence    int             `db:"sequence_no" json:"sequence_no"`
	Code        string          `db:"reason_code" json:"reason_code"`
	RuleCode    string          `db:"rule_code" json:"rule_code"`
	RuleVersion string          `db:"rule_version" json:"rule_version"`
	Outcome     string          `db:"evaluation_outcome" json:"evaluation_outcome"`
	Evidence    json.RawMessage `db:"evidence" json:"evidence"`
	CreatedAt   time.Time       `db:"created_at" json:"created_at"`
}

// PolicyCommandReceipt preserves the original successful result even after the
// affected draft or assignment has changed. Its fingerprint binds actor and input.
type PolicyCommandReceipt struct {
	Fingerprint string          `db:"fingerprint"`
	Response    json.RawMessage `db:"response"`
}
