package invariants

// Operation is a reviewed table privilege; DELETE/TRUNCATE are never supported.
type Operation string

const (
	SelectOperation Operation = "SELECT"
	InsertOperation Operation = "INSERT"
	UpdateOperation Operation = "UPDATE"
)

// TablePrivilegePolicy describes expected effective Runtime permissions, not an
// installer. Initial grants live in 000_schema.sql; post-release policy changes
// require a new migration. See database-privileges.md.
type TablePrivilegePolicy struct {
	Schema, Table, Migration, Description string
	Operations                            []Operation
	UpdateColumns                         []string
}

// PrivilegeRegistry returns a deep copy of the reviewed allowlist.
func PrivilegeRegistry() []TablePrivilegePolicy {
	out := make([]TablePrivilegePolicy, len(privileges))
	for i, p := range privileges {
		out[i] = p
		out[i].Operations = append([]Operation(nil), p.Operations...)
		out[i].UpdateColumns = append([]string(nil), p.UpdateColumns...)
	}

	return out
}

const PrivilegeMigration = "000_schema.sql"

var privileges = []TablePrivilegePolicy{
	{Schema: "bnpl", Table: "merchant_point_plan_controls", Migration: PrivilegeMigration,
		Description: "Immutable independent merchant pause and administrator suspension.", Operations: []Operation{SelectOperation, InsertOperation}},
	{
		Schema: "bnpl", Table: "point_checkout_financial_confirmations", Migration: PrivilegeMigration,
		Description: "Append-only scoped financial confirmation, with no mutable operation or provider state.",
		Operations:  []Operation{SelectOperation, InsertOperation},
	},
	{Schema: "bnpl", Table: "checkout_point_decision_sources", Migration: PrivilegeMigration,
		Description: "Immutable checkout point, link version, plan and exact accepted agreements.",
		Operations:  []Operation{SelectOperation, InsertOperation}},
	{
		Schema: "bnpl", Table: "merchant_point_eligibility_history", Migration: PrivilegeMigration,
		Description: "Append-only exact point, published plan version and channel eligibility.",
		Operations:  []Operation{SelectOperation, InsertOperation},
	},
	{
		Schema: "bnpl", Table: "merchant_onboarding_drafts", Migration: PrivilegeMigration,
		Description:   "Merchant-scoped onboarding progress; identity cannot be rewritten or deleted.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{"revision", "sealed_at", "selected_channel_id", "selected_channel_observation", "submission_snapshot", "updated_at", "updated_by"},
	},
	{
		Schema: "bnpl", Table: "merchant_onboarding_reviews", Migration: PrivilegeMigration,
		Description: "Immutable application-scoped exception and operator decision history.",
		Operations:  []Operation{SelectOperation, InsertOperation},
	},
	{
		Schema: "bnpl", Table: "merchant_acceptance_point_lifecycle", Migration: PrivilegeMigration,
		Description: "Append-only evidence for BNPL-owned point participation transitions.",
		Operations:  []Operation{SelectOperation, InsertOperation},
	},
	{Schema: "bnpl", Table: "merchant_point_channel_suspensions", Migration: PrivilegeMigration, Description: "Exact administrative channel suspension; only a reviewed release may update its result.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"released_decision_id", "released_at"}},
	{Schema: "bnpl", Table: "merchant_point_suspension_reviews", Migration: PrivilegeMigration, Description: "Immutable suspension review request with a single terminal decision.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"resolution_decision_id", "resolution", "reviewer_subject_id", "reviewer_tenant_id", "reviewer_context_id", "public_reason", "internal_note", "resolved_at"}},
	{Schema: "bnpl", Table: "merchant_acceptance_points", Migration: PrivilegeMigration, Description: "Immutable Merchant channel binding and initial evidence; Runtime cannot alter status or attribution.", Operations: []Operation{SelectOperation, InsertOperation}},
	{Schema: "bnpl", Table: "credit_allocation_control", Migration: PrivilegeMigration, Description: "Credit allocation configuration and durable request processing; immutable identity and history are not writable.", Operations: []Operation{SelectOperation}, UpdateColumns: []string{"revision"}},
	{Schema: "bnpl", Table: "credit_groups", Migration: PrivilegeMigration, Description: "Credit allocation configuration and durable request processing; immutable identity and history are not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"enabled", "name", "updated_at", "updated_by"}},
	{Schema: "bnpl", Table: "credit_eligibility_entries", Migration: PrivilegeMigration, Description: "Credit allocation configuration and durable request processing; immutable identity and history are not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"credit_owner_id"}},
	{Schema: "bnpl", Table: "credit_group_memberships", Migration: PrivilegeMigration, Description: "Credit allocation configuration and durable request processing; immutable identity and history are not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{}},
	{Schema: "bnpl", Table: "credit_allocation_rules", Migration: PrivilegeMigration, Description: "Credit allocation configuration and durable request processing; immutable identity and history are not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{}},
	{Schema: "bnpl",
		Table:       "credit_requests",
		Migration:   PrivilegeMigration,
		Description: "Credit allocation configuration and durable request processing; immutable identity and history are not writable.",
		Operations:  []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{"allocation_rule_id", "attempt_count", "completed_at", "decision_id",
			"lease_token", "lease_until", "next_attempt_at", "queue_source", "reason_code", "status", "updated_at"},
	},
	{Schema: "bnpl", Table: "migrations", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation}, UpdateColumns: []string{}},
	{Schema: "bnpl", Table: "integration_outbox", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"attempt_count", "last_error", "lock_version", "locked_at", "locked_by", "next_attempt_at", "published_at", "status"}},
	{Schema: "bnpl", Table: "integration_inbox", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"failed_at", "failure_code", "failure_message", "processed_at", "status", "updated_at"}},
	{Schema: "bnpl", Table: "integration_inbox_conflicts", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{}},
	{Schema: "bnpl", Table: "saga_instances", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"current_step", "finished_at", "last_error", "lease_until", "locked_by", "next_attempt_at", "phase", "status", "step_attempt_count", "updated_at", "version"}},
	{Schema: "bnpl", Table: "saga_forward_step_completions", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"compensation_resolved_at", "compensation_state"}},
	{Schema: "bnpl", Table: "decisions", Migration: PrivilegeMigration, Description: "Temporary table UPDATE exception for LockLiveCheckoutDecisionByID; Decisions remain immutable by business convention, not by this ACL.", Operations: []Operation{SelectOperation, InsertOperation, UpdateOperation}, UpdateColumns: []string{}},
	{Schema: "bnpl", Table: "credit_owners", Migration: PrivilegeMigration, Description: "Legal-person national-code registry; identity is immutable (UPDATE(id) is necessary for SELECT FOR UPDATE but the trigger rejects any key change). Only the internal credit scope and open-membership fence are mutable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"id", "credit_scope", "open_membership_id"}},
	{Schema: "bnpl", Table: "customer_profiles", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"status", "updated_at"}},
	{Schema: "bnpl", Table: "policies", Migration: PrivilegeMigration, Description: "Stable business policy definitions.", Operations: []Operation{SelectOperation, InsertOperation}},
	{Schema: "bnpl",
		Table:       "policy_family_revisions",
		Migration:   PrivilegeMigration,
		Description: "Per-family runtime cache revision, written only by the assignment trigger.",
		Operations:  []Operation{SelectOperation},
	},
	{
		Schema: "bnpl", Table: "admin_command_receipts", Migration: PrivilegeMigration,
		Description: "Immutable committed administrative command results.",
		Operations:  []Operation{SelectOperation, InsertOperation},
	},
	{Schema: "bnpl", Table: "financial_command_executions", Migration: PrivilegeMigration,
		Description: "Durable exclusive execution leases, immutable command identity and append-only financial conflict history.",
		Operations:  []Operation{SelectOperation, InsertOperation, UpdateOperation},
	},
	{Schema: "bnpl", Table: "policy_command_receipts", Migration: PrivilegeMigration, Description: "Immutable successful policy command receipts.", Operations: []Operation{SelectOperation, InsertOperation}},

	{Schema: "bnpl", Table: "policy_versions", Migration: PrivilegeMigration, Description: "Draft editing and publication; published content is guarded by a trigger.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"configuration", "conditions", "revision", "updated_at", "updated_by", "published_at", "published_by"}},
	{Schema: "bnpl", Table: "decision_reasons", Migration: PrivilegeMigration, Description: "Append-only structured business decision evidence.", Operations: []Operation{SelectOperation, InsertOperation}},
	{Schema: "bnpl", Table: "policy_assignments", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"updated_at", "valid_until"}},
	{Schema: "bnpl", Table: "policy_assignment_imports", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"completed_at", "failure_count", "status", "success_count"}},
	{Schema: "bnpl", Table: "policy_assignment_import_items", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"error_code", "error_message", "status", "updated_at"}},
	{
		Schema:        "bnpl",
		Table:         "merchant_participation_requests",
		Migration:     PrivilegeMigration,
		Description:   "BNPL-owned merchant participation lifecycle; identity and idempotency keys are immutable.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{"status", "merchant_profile_id", "review_notes", "last_decision_id", "reviewed_at", "reviewed_by", "updated_at"},
	},
	{
		Schema:        "bnpl",
		Table:         "merchant_financing_eligibilities",
		Migration:     PrivilegeMigration,
		Description:   "Per-merchant FinancingPlan eligibility; one row per exact published plan version.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{"status", "last_decision_id", "requested_at", "decided_at", "updated_at"},
	},
	{
		Schema:        "bnpl",
		Table:         "merchant_purchase_channel_eligibilities",
		Migration:     PrivilegeMigration,
		Description:   "Per-merchant purchase channel eligibility; one row per channel.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{"status", "last_decision_id", "requested_at", "decided_at", "updated_at"},
	},
	{
		Schema:        "bnpl",
		Table:         "signing_authorities",
		Migration:     PrivilegeMigration,
		Description:   "Legal signing-authority evidence; Authentication and Authorization alone are insufficient.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{"validated_by", "validated_at", "status", "reviewed_by", "reviewed_at", "last_decision_id", "updated_at"},
	},
	{
		Schema:        "bnpl",
		Table:         "agreement_templates",
		Migration:     PrivilegeMigration,
		Description:   "Versioned commercial agreement templates distinct from customer purchase contracts.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{"name", "status", "current_version", "updated_at"},
	},
	{
		Schema:        "bnpl",
		Table:         "agreement_template_versions",
		Migration:     PrivilegeMigration,
		Description:   "Published HTML template versions are immutable except publication columns.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{"published_at", "published_by"},
	},
	{
		Schema:      "bnpl",
		Table:       "agreements",
		Migration:   PrivilegeMigration,
		Description: "Party-specific agreements with frozen snapshots and immutable document identity.",
		Operations:  []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{
			"status", "party_snapshot", "terms_snapshot", "guaranteed_limit_minor", "guaranteed_limit_currency",
			"document_storage_key", "document_sha256", "document_content_type", "valid_from", "valid_to",
			"required_acceptance_count", "last_decision_id", "updated_at", "governing_since", "superseded_at",
		},
	},
	{
		Schema:        "bnpl",
		Table:         "merchant_onboarding_consents",
		Migration:     PrivilegeMigration,
		Description:   "Append-only acknowledgment of the exact issued Merchant Master.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{},
	},
	{
		Schema: "bnpl", Table: "merchant_onboarding_continuations", Migration: PrivilegeMigration,
		Description:   "Consent-owned durable onboarding continuation schedule and claim generation.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{"next_attempt_at", "generation", "completed_at", "disposition"},
	},
	{
		Schema:        "bnpl",
		Table:         "agreement_acceptances",
		Migration:     PrivilegeMigration,
		Description:   "Append-only multi-signer acceptance evidence keyed by agreement and signer.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{},
	},
	{
		Schema: "bnpl", Table: "merchant_reference_versions", Migration: PrivilegeMigration,
		Description:   "Independent durable reference floors; aggregate ownership is immutable.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{"version", "participation_request_id", "event_version", "event_fingerprint", "reference_version", "reference_fingerprint"},
	},
	{
		Schema: "bnpl", Table: "merchant_profiles", Migration: PrivilegeMigration,
		Description: "Versioned Merchant projection; separately governed initial BNPL terms are writable only with immutable maker/checker evidence. Identity keys remain read-only.",
		Operations:  []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{
			"display_name", "external_subject_id", "status", "commercial_status",
			"aggregate_version", "reference_sync_after", "updated_at", "funding_models",
			"settlement_models", "currencies", "risk_tier", "max_amount_minor",
			"currency", "max_tenure_months", "commercial_terms_approval_id",
		},
	},
	{Schema: "bnpl", Table: "merchant_outlets", Migration: PrivilegeMigration, Description: "BNPL status is independent from commercial_status projected from Merchant Reference.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"display_name", "status", "commercial_status", "presences", "order_preparation_only", "aggregate_version", "updated_at"}},
	{Schema: "bnpl", Table: "merchant_pos_terminals", Migration: PrivilegeMigration, Description: "Minimal UPDATE(id) compatibility exception for existing SELECT FOR UPDATE; no repository key mutation.", Operations: []Operation{SelectOperation}, UpdateColumns: []string{"id"}},
	{Schema: "bnpl", Table: "customer_credit_enrollments", Migration: PrivilegeMigration, Description: "Immutable customer permission to use shared legal-person credit.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{}},
	{Schema: "bnpl", Table: "credit_owner_checkout_claims", Migration: PrivilegeMigration, Description: "Append-only financial Checkout claim history; SQL triggers validate admission and safe release.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"released_at"}},
	{Schema: "bnpl", Table: "credit_accounts", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"effective_from", "expires_at", "exposure_amount_minor", "last_limit_decision_id", "limit_amount_minor", "revoked_at", "status", "updated_at", "version"}},
	{Schema: "bnpl", Table: "credit_transactions", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{}},
	{Schema: "bnpl", Table: "contracts", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"activated_at", "canceled_at", "cancellation_context_id", "cancellation_financial_core_accepted_at", "cancellation_financial_core_idempotency_key", "cancellation_idempotency_key", "cancellation_reason", "cancellation_request_fingerprint", "cancellation_requested_at", "cancellation_tenant_id", "completed_at", "financial_invoice_id", "financial_merchant_entitlement_id", "financial_payment_attempt_id", "financial_payment_expires_at", "financial_payment_intent_id", "financial_payment_link", "financial_payment_reused_idempotent_result", "financial_payment_session_id", "financial_receivable_id", "payment_id", "payment_reference", "remaining_principal_amount_minor", "status", "successful_financial_payment_attempt_id", "updated_at"}},
	{Schema: "bnpl", Table: "installments", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"contract_id", "due_at", "financial_revision", "paid_amount_minor", "paid_at", "status", "updated_at"}},
	{Schema: "bnpl", Table: "installment_charges", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"charge_status", "paid_at", "updated_at"}},
	{Schema: "bnpl", Table: "payment_attempts", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"applied_at", "cancel_return_url", "canceled_at", "closed_by_sep_admission_command_id", "context_id", "expired_at", "failed_at", "failure_code", "failure_return_url", "financial_accounted_at", "financial_accounting_receipt_id", "financial_collection_obligation_id", "financial_outcome_resolved", "financial_paid_at", "financial_payment_attempt_id", "financial_payment_expires_at", "financial_payment_intent_id", "financial_payment_session_id", "financial_positive_observed_at", "financial_session_create_attempt_count", "financial_session_create_lease_token", "financial_session_create_lease_until", "financial_session_create_request", "last_reconciliation_error", "manual_review_required_at", "next_reconciliation_at", "payment_url", "provider_code", "reconciliation_attempt_count", "reconciliation_reason", "reconciliation_requested_at", "reconciliation_resolved_at", "state", "submitted_at", "success_return_url", "tenant_id", "updated_at"}},
	{Schema: "bnpl", Table: "payment_attempt_items", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{}},
	{Schema: "bnpl", Table: "checkout_decision_allocations", Migration: PrivilegeMigration, Description: "Minimal UPDATE(id) compatibility exception for existing SELECT FOR UPDATE; no repository key mutation.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"decision_id"}},
	{Schema: "bnpl", Table: "merchant_return_destinations", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"enabled", "return_url", "updated_at"}},
	{Schema: "bnpl", Table: "checkout_sessions", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"canceled_at", "cancellation_pending_at", "cancellation_reason", "cancellation_retry_at", "cancellation_retry_generation", "cancellation_retry_reason", "completed_at", "completion_method", "confirmation_attempt_id", "contract_id", "customer_id", "decision_id", "evaluation_generation", "expires_at", "merchant_verified_at", "merchant_verified_terminal_id", "preferred_credit_kind", "selected_credit_kind", "selected_point_plan_id", "selected_point_plan_version_id", "settlement_destination_id", "settlement_destination_observed_at", "settlement_destination_version", "status", "updated_at", "verification_deadline_at", "verification_pending_at", "verification_policy_version"}},
	{Schema: "bnpl", Table: "otp_challenges", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"attempt_count", "context_version", "expires_at", "issue_id", "next_issue_at", "notification_accepted_at", "notification_request_id", "send_count", "updated_at", "verified_at", "verifier"}},
	{Schema: "bnpl", Table: "otp_rate_limits", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"send_count", "updated_at", "window_started_at"}},
	{Schema: "bnpl", Table: "merchant_terminals", Migration: PrivilegeMigration, Description: "UPDATE(id) permits locking and a key-preserving id=id write to serialize permission replacements, including repeatable-read snapshots.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"id"}},
	{Schema: "bnpl", Table: "merchant_terminal_credentials", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"retire_at", "retired_at", "status", "updated_at"}},
	{Schema: "bnpl", Table: "merchant_terminal_issuance_deliveries", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"api_key_ciphertext", "api_key_encryption_key_id", "consumed_at", "purged_at"}},
	{Schema: "bnpl", Table: "merchant_terminal_permissions", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"revoked_at"}},
	{
		Schema:        "bnpl",
		Table:         "merchant_payment_links",
		Migration:     PrivilegeMigration,
		Description:   "Versioned Payment Links preserve immutable source attribution and permit only lifecycle updates.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{"status", "updated_at", "valid_until"},
	},
	{Schema: "bnpl", Table: "merchant_payment_link_issuance_deliveries", Migration: PrivilegeMigration, Description: "Show-once idempotent delivery for payment-link Create/Rotate; token material stays on merchant_payment_links.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"consumed_at"}},
	{Schema: "bnpl", Table: "short_links", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"destination_url", "revoked_at", "updated_at"}},
	{Schema: "bnpl", Table: "repayment_reminders", Migration: PrivilegeMigration, Description: "Minimal UPDATE(id) compatibility exception for existing SELECT FOR UPDATE; no repository key mutation.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"id"}},
	{Schema: "bnpl", Table: "default_episodes", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"closing_decision_id", "recovered_at", "status", "updated_at"}},
	{Schema: "bnpl", Table: "default_episode_triggers", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{}},
	{Schema: "bnpl", Table: "customer_restrictions", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{"released_at", "releasing_decision_id", "status", "updated_at"}},
	{Schema: "bnpl", Table: "collections_cases", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{}},
	{Schema: "bnpl", Table: "collections_case_events", Migration: PrivilegeMigration, Description: "Reviewed business SQL; immutable financial identity is not writable.", Operations: []Operation{SelectOperation, InsertOperation}, UpdateColumns: []string{}},
	{
		Schema: "bnpl", Table: "repayment_batches", Migration: PrivilegeMigration,
		Description: "Reviewed CollectionPayment orchestration; FC remains monetary authority.",
		Operations:  []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{
			"financial_collection_payment_id", "last_aggregate_revision", "last_reason_code", "next_reconciliation_at",
			"reconciliation_consecutive_failures", "reconciliation_generation", "reconciliation_retry_reason",
			"released_at", "snapshot_accepted_at", "snapshot_expires_at", "snapshot_fingerprint",
			"snapshot_revision", "start_fingerprint", "start_idempotency_key", "start_request", "status",
			"updated_at", "version",
		},
	},
	{
		Schema: "bnpl", Table: "repayment_batch_installment_claims", Migration: PrivilegeMigration,
		Description:   "Active installment claim; logical release sets released_at, not DELETE.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{"released_at"},
	},
	{
		Schema: "bnpl", Table: "repayment_batch_settlements", Migration: PrivilegeMigration,
		Description:   "Immutable FC CollectionPayment posting evidence; insert-only.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{},
	},
	{
		Schema: "bnpl", Table: "repayment_batch_settlement_allocations", Migration: PrivilegeMigration,
		Description:   "Immutable installment-level settlement evidence; insert-only.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{},
	},
	{
		Schema: "bnpl", Table: "repayment_batch_reversal_observations", Migration: PrivilegeMigration,
		Description:   "Append-only FC reversal observations independent of original settlement and economic status.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{},
	},
	{
		Schema: "bnpl", Table: "merchant_commissions", Migration: PrivilegeMigration,
		Description:   "Immutable commission snapshot per contract; only lifecycle status, history metadata, and update time are column-granted.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{"status", "metadata", "updated_at"},
	},
	{
		Schema: "bnpl", Table: "merchant_commission_quotes", Migration: PrivilegeMigration,
		Description:   "Commission quote pinned before the first Financial Core entitlement call; insert-only so retries replay the recognized fee.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{},
	},
	{
		Schema: "bnpl", Table: "merchant_settlement_plans", Migration: PrivilegeMigration,
		Description:   "Frozen gross/commission/net settlement plan per contract; only lifecycle status, recoverable amount, history metadata, and update time are column-granted.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{"status", "recoverable_amount_minor", "metadata", "updated_at"},
	},
	{
		Schema: "bnpl", Table: "merchant_settlement_refund_inbox", Migration: PrivilegeMigration,
		Description:   "Immutable authoritative refund payload; only retry and applied markers may update.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{"applied_at", "next_attempt_at"},
	},
	{
		Schema: "bnpl", Table: "merchant_settlement_adjustments", Migration: PrivilegeMigration,
		Description:   "Immutable refund financial identity and amounts; only recovery lifecycle fields may update.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{"authoritative_occurred_at", "authoritative_result_ref", "claim_generation", "dispatch_authorized_at", "financial_adjustment_id", "next_attempt_at", "state", "updated_at"},
	},
	{
		Schema: "bnpl", Table: "merchant_settlement_installments", Migration: PrivilegeMigration,
		Description: "Scheduled merchant payout shares; schedule identity, idempotency key, claim origin, and failure/reversal revision attribution are read-only; " +
			"claim lease, payout lifecycle, FC evidence, and revised unpaid amount are column-granted.",
		Operations: []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{
			"amount_minor",
			"claim_generation",
			"claim_owner",
			"claim_until",
			"dispatch_entitlement_id",
			"dispatch_merchant_id",
			"failed_at",
			"financial_settlement_allocation_id",
			"financial_settlement_attempt_id",
			"payout_status_evidence",
			"payout_status_history",
			"payout_status_conflict",
			"financial_settlement_instruction_id",
			"last_error_code",
			"last_reconciled_at",
			"next_dispatch_at",
			"pre_dispatch_attempt_count",
			"next_reconcile_at",
			"reconcile_attempt_count",
			"status",
			"succeeded_at",
			"updated_at",
		},
	},
	{
		Schema: "bnpl", Table: "payment_attempt_payers", Migration: PrivilegeMigration,
		Description:   "Immutable BusinessPartner payer and operator attribution per payment attempt; no UPDATE columns are granted.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{},
	},
	{
		Schema: "bnpl", Table: "credit_kinds", Migration: PrivilegeMigration,
		Description:   "Registered credit kinds; read-only for Runtime, new kinds arrive through reviewed migrations.",
		Operations:    []Operation{SelectOperation},
		UpdateColumns: []string{},
	},
	{
		Schema: "bnpl", Table: "financing_plans", Migration: PrivilegeMigration,
		Description:   "Financing plan identity; code and credit kind stay read-only, only lifecycle status, the current version, and the update time are column-granted.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{"status", "current_version", "updated_at"},
	},
	{
		Schema: "bnpl", Table: "financing_plan_versions", Migration: PrivilegeMigration,
		Description:   "Financing plan version terms are immutable; only the one-time publication evidence is column-granted and guarded by a trigger.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{"published_at", "published_by"},
	},
	{
		Schema: "bnpl", Table: "business_partners", Migration: PrivilegeMigration,
		Description:   "Business partner organizations; the Identity organization id and identity stay read-only, only the display projection and BNPL status are column-granted.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{"display_name", "status", "updated_at"},
	},
	{Schema: "bnpl",
		Table:       "business_partner_membership_eligibilities",
		Migration:   PrivilegeMigration,
		Description: "Immutable bindings from eligibility Decisions to the approved member and sponsoring partner.",
		Operations:  []Operation{SelectOperation, InsertOperation},
	},
	{
		Schema: "bnpl", Table: "business_partner_memberships", Migration: PrivilegeMigration,
		Description:   "Business partner membership lifecycle; partner and credit-owner identity stay read-only, only status, lifecycle timestamps, and the last decision are column-granted.",
		Operations:    []Operation{SelectOperation, InsertOperation},
		UpdateColumns: []string{"status", "suspended_at", "termination_requested_at", "termination_prior_status", "terminated_at", "last_decision_id", "updated_at"},
	},
}

// PrivilegeMigrationSHA256 fingerprints the reviewed baseline privilege grants.
const PrivilegeMigrationSHA256 = "sha256:53d119bc24c40c09bac0b99fe32815ba1878ca346f9021fdedfe5f0a8423d223"

const PermissionHistoryMigration = "000_schema.sql"

// PermissionHistoryMigrationSHA256 pins the canonical baseline and grant definitions.
const PermissionHistoryMigrationSHA256 = "sha256:53d119bc24c40c09bac0b99fe32815ba1878ca346f9021fdedfe5f0a8423d223"

// RuntimeReadFunction identifies a reviewed, unprivileged SQL projection
// whose execution is required by the Runtime query path. All other non-trigger
// functions remain denied. Body and exact signature are drift checked.
type RuntimeReadFunction struct {
	Name       string
	Arguments  string
	ReturnType string
	ReturnsSet bool
	BodySHA256 string
}

func RuntimeReadFunctions() []RuntimeReadFunction {
	return []RuntimeReadFunction{
		{Name: "merchant_point_channel_held", Arguments: "uuid, text", ReturnType: "boolean", ReturnsSet: false, BodySHA256: "5de8baf05eaebe16ef8def4922a11512e5a4426a262f67e049fb22a348ce53fb"},
		{Name: "merchant_point_channel_generation", Arguments: "uuid, text", ReturnType: "bigint", ReturnsSet: false, BodySHA256: "4f6e39ee9886d8c8c47b936ee88e50419da44b74b3058efacdc4248a3efac571"},
		{Name: "point_plan_blocked", Arguments: "uuid, uuid", ReturnType: "boolean", ReturnsSet: false, BodySHA256: "235d9839634e16b3e4802e871201f955d8e23a42f98a26312d429f369fec5196"},
		{Name: "point_live_plan_evidence", Arguments: "uuid, bigint, timestamp with time zone", ReturnType: "record", ReturnsSet: true, BodySHA256: "9831e332409fc24895deda811912f9747df1f9eceb59ec9d8cb9b7e0667eb316"},
	}
}
