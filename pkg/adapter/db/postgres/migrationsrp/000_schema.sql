SET search_path TO bnpl;

-- -----------------------------------------------------------------------------
-- Migrations
-- -----------------------------------------------------------------------------
-- Tracks applied database schema migrations.
--
-- Each successfully executed migration is recorded exactly once and used to
-- determine which migrations still need to be applied.
CREATE TABLE IF NOT EXISTS migrations (
    -- Monotonically increasing migration record identifier.
    id bigserial PRIMARY KEY,
    -- Unique migration name.
    --
    -- Example:
    --   000001_create_contracts_table.sql
    name text NOT NULL UNIQUE,
    -- Immutable digest of the applied migration contents.
    checksum text NOT NULL CHECK (checksum ~ '^sha256:[0-9a-f]{64}$'),
    -- True only while a non-transactional migration is unresolved.
    -- A dirty row blocks automatic re-execution until an operator verifies the
    -- actual database state and resolves the migration deliberately.
    dirty boolean NOT NULL DEFAULT FALSE,
    -- Time at which the migration was successfully applied or started.
    created_at timestamptz NOT NULL DEFAULT now()
);

-- -----------------------------------------------------------------------------
-- Integration Outbox
-- -----------------------------------------------------------------------------
-- Stores integration messages that must be delivered to external systems.
--
-- Producers insert rows into this table in the same database transaction as the
-- business change. A background publisher later reads pending rows and delivers
-- them to the configured destination, such as Kafka.
--
-- This table is used for reliable delivery. It does not guarantee exactly-once
-- consumption; downstream consumers must handle duplicate messages idempotently.
CREATE TABLE IF NOT EXISTS integration_outbox (
    -- Unique message identifier assigned by the database.
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Logical destination for this message.
    -- Examples: kafka.audit_events, kafka.notifications, kafka.payments.
    destination text NOT NULL,
    -- Kafka partition key for ordered delivery of related messages.
    message_key text NOT NULL,
    -- Machine-readable event type.
    -- Examples: audit.logged, installment.overdue_marked, contract.created.
    event_type text NOT NULL,
    -- Logical aggregate/entity type related to this message.
    -- Examples: contract, installment, payment_attempt, audit_event.
    aggregate_type text NULL,
    -- Serialized event payload.
    payload jsonb NOT NULL,
    -- Delivery status managed by the outbox publisher.
    status text NOT NULL DEFAULT 'pending',
    -- Number of delivery attempts already performed.
    attempt_count integer NOT NULL DEFAULT 0,
    -- Maximum number of attempts before the message is marked as failed.
    max_attempts integer NOT NULL DEFAULT 10,
    -- Earliest time at which this message may be retried.
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    -- Timestamp set when a publisher worker claims this message.
    locked_at timestamptz NULL,
    -- Identifier of the publisher worker that claimed this message.
    locked_by text NULL,
    -- Monotonic lease fence incremented on every claim or reclaim.
    lock_version bigint NOT NULL DEFAULT 0,
    -- Last delivery error, if any.
    last_error text NULL,
    -- Time at which the message was created.
    created_at timestamptz NOT NULL DEFAULT now(),
    -- Time at which the message was successfully published.
    published_at timestamptz NULL,
    CONSTRAINT chk_integration_outbox_status CHECK (
        status IN ('pending', 'processing', 'published', 'skipped', 'failed')
    ),
    CONSTRAINT chk_integration_outbox_attempt_count CHECK (attempt_count >= 0),
    CONSTRAINT chk_integration_outbox_max_attempts CHECK (max_attempts > 0),
    CONSTRAINT chk_integration_outbox_lock_version CHECK (lock_version >= 0),
    CONSTRAINT chk_integration_outbox_text_lengths CHECK (
        char_length(destination) BETWEEN 1 AND 256
        AND char_length(message_key) BETWEEN 1 AND 512
        AND char_length(event_type) BETWEEN 1 AND 256
        AND (aggregate_type IS NULL OR char_length(aggregate_type) BETWEEN 1 AND 128)
        AND (locked_by IS NULL OR char_length(locked_by) BETWEEN 1 AND 128)
        AND (last_error IS NULL OR char_length(last_error) <= 4096)
    )
);

-- Efficient polling for messages ready to be published.
CREATE INDEX IF NOT EXISTS idx_integration_outbox_pending ON integration_outbox (next_attempt_at ASC, created_at ASC)
WHERE
status = 'pending';

CREATE INDEX IF NOT EXISTS idx_integration_outbox_processing_locked_at ON integration_outbox (locked_at)
WHERE
status = 'processing';

CREATE INDEX IF NOT EXISTS idx_integration_outbox_status_locked_next_attempt ON integration_outbox (
    status, locked_at, next_attempt_at
);

-- Destination-scoped lookup for operations and debugging.
CREATE INDEX IF NOT EXISTS idx_integration_outbox_destination_status ON integration_outbox (
    destination, status, created_at DESC
);

-- Aggregate-scoped lookup for traceability.
CREATE INDEX IF NOT EXISTS idx_integration_outbox_aggregate ON integration_outbox (aggregate_type, created_at DESC)
WHERE
aggregate_type IS NOT NULL;

-- -----------------------------------------------------------------------------
-- Integration Inbox
-- -----------------------------------------------------------------------------
-- Durable inbound integration events from external systems such as Financial Core.
--
-- Producers insert rows when an event is first received. Business handlers update
-- processing status in the same transaction as domain changes.
CREATE TABLE IF NOT EXISTS integration_inbox (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    event_id text NOT NULL,
    event_type text NOT NULL,
    event_version text NOT NULL,
    source_service text NOT NULL,
    correlation_id text NULL,
    causation_id text NULL,
    payload jsonb NOT NULL,
    -- Self-describing fingerprint in algorithm:digest form (for example sha256:<64-hex>).
    payload_fingerprint text NOT NULL CHECK (payload_fingerprint ~ '^sha256:[0-9a-f]{64}$'),
    consumer_name text NOT NULL,
    subject_type text NULL,
    subject_id text NULL,
    external_reference_type text NULL,
    external_reference text NULL,
    status text NOT NULL,
    received_at timestamptz NOT NULL,
    processed_at timestamptz NULL,
    failed_at timestamptz NULL,
    failure_code text NULL,
    failure_message text NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT uq_integration_inbox_source_event UNIQUE (source_service, event_id),
    CONSTRAINT chk_integration_inbox_status CHECK (
        status IN ('received', 'processed', 'reconciliation_required', 'failed')
    ),
    CONSTRAINT chk_integration_inbox_text_lengths CHECK (
        char_length(event_id) BETWEEN 1 AND 256
        AND char_length(event_type) BETWEEN 1 AND 256
        AND char_length(event_version) BETWEEN 1 AND 64
        AND char_length(source_service) BETWEEN 1 AND 128
        AND (correlation_id IS NULL OR char_length(correlation_id) BETWEEN 1 AND 256)
        AND (causation_id IS NULL OR char_length(causation_id) BETWEEN 1 AND 256)
        AND char_length(consumer_name) BETWEEN 1 AND 128
        AND (subject_type IS NULL OR char_length(subject_type) BETWEEN 1 AND 128)
        AND (subject_id IS NULL OR char_length(subject_id) BETWEEN 1 AND 256)
        AND (external_reference_type IS NULL OR char_length(external_reference_type) BETWEEN 1 AND 128)
        AND (external_reference IS NULL OR char_length(external_reference) BETWEEN 1 AND 256)
        AND (failure_code IS NULL OR char_length(failure_code) BETWEEN 1 AND 256)
        AND (failure_message IS NULL OR char_length(failure_message) <= 4096)
    )
);

CREATE INDEX IF NOT EXISTS idx_integration_inbox_status_received_at ON integration_inbox (status, received_at ASC);

CREATE INDEX IF NOT EXISTS idx_integration_inbox_consumer_subject ON integration_inbox (
    consumer_name, subject_type, subject_id
)
WHERE
subject_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_integration_inbox_external_reference ON integration_inbox (
    external_reference_type, external_reference
)
WHERE
external_reference IS NOT NULL;

-- Records payload identity conflicts for reused event ids without mutating terminal inbox rows.
CREATE TABLE IF NOT EXISTS integration_inbox_conflicts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    inbox_id uuid NOT NULL REFERENCES integration_inbox (id),
    source_service text NOT NULL,
    event_id text NOT NULL,
    existing_payload_fingerprint text NOT NULL CHECK (existing_payload_fingerprint ~ '^sha256:[0-9a-f]{64}$'),
    incoming_payload_fingerprint text NOT NULL CHECK (incoming_payload_fingerprint ~ '^sha256:[0-9a-f]{64}$'),
    incoming_payload jsonb NOT NULL,
    failure_code text NOT NULL,
    detected_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT uq_integration_inbox_conflicts_event_fingerprint UNIQUE (
        source_service, event_id, incoming_payload_fingerprint
    ),
    CONSTRAINT chk_integration_inbox_conflicts_text_lengths CHECK (
        char_length(source_service) BETWEEN 1 AND 128
        AND char_length(event_id) BETWEEN 1 AND 256
        AND char_length(failure_code) BETWEEN 1 AND 256
    )
);

CREATE INDEX IF NOT EXISTS idx_integration_inbox_conflicts_inbox_id ON integration_inbox_conflicts (inbox_id);

-- -----------------------------------------------------------------------------
-- Durable Sagas
-- -----------------------------------------------------------------------------
-- Stores durable orchestration state for long-running Saga instances.
--
-- Business state remains in its owning tables. These rows contain only process
-- coordination metadata required for recovery, retries, leasing, fencing, and
-- compensation progress.
CREATE TABLE IF NOT EXISTS saga_instances (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    saga_type text NOT NULL,
    definition_version integer NOT NULL,
    business_key text NOT NULL,
    subject_type text NULL,
    subject_id text NULL,
    phase text NOT NULL,
    status text NOT NULL,
    current_step text NOT NULL,
    step_attempt_count integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NULL,
    lease_until timestamptz NULL,
    locked_by text NULL,
    -- Monotonic fencing token incremented on every claim and durable state
    -- mutation. Stale workers must update with the exact version they claimed.
    version bigint NOT NULL DEFAULT 0,
    last_error text NULL,
    correlation_id text NULL,
    causation_id text NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    finished_at timestamptz NULL,
    CONSTRAINT uq_saga_instances_type_business_key UNIQUE (saga_type, business_key),
    CONSTRAINT chk_saga_instances_definition_version CHECK (definition_version > 0),
    CONSTRAINT chk_saga_instances_phase CHECK (phase IN ('forward', 'compensating')),
    CONSTRAINT chk_saga_instances_status CHECK (
        status IN (
            'running',
            'waiting',
            'reconciliation_required',
            'manual_review_required',
            'completed',
            'compensated',
            'failed'
        )
    ),
    CONSTRAINT chk_saga_instances_counters CHECK (step_attempt_count >= 0 AND version >= 0),
    CONSTRAINT chk_saga_instances_subject_pair CHECK ((subject_type IS NULL) = (subject_id IS NULL)),
    CONSTRAINT chk_saga_instances_lease_pair CHECK ((lease_until IS NULL) = (locked_by IS NULL)),
    CONSTRAINT chk_saga_instances_running_metadata CHECK (
        status = 'running' OR (next_attempt_at IS NULL AND lease_until IS NULL AND locked_by IS NULL)
    ),
    CONSTRAINT chk_saga_instances_terminal_time CHECK (
        (status IN ('completed', 'compensated', 'failed') AND finished_at IS NOT NULL)
        OR (status NOT IN ('completed', 'compensated', 'failed') AND finished_at IS NULL)
    ),
    CONSTRAINT chk_saga_instances_terminal_phase CHECK (
        (status <> 'completed' OR phase = 'forward') AND (status <> 'compensated' OR phase = 'compensating')
    ),
    CONSTRAINT chk_saga_instances_timestamps CHECK (
        updated_at >= created_at AND (finished_at IS NULL OR finished_at >= created_at)
    ),
    CONSTRAINT chk_saga_instances_text_lengths CHECK (
        char_length(saga_type) BETWEEN 1 AND 128
        AND char_length(business_key) BETWEEN 1 AND 512
        AND char_length(current_step) BETWEEN 1 AND 128
        AND (subject_type IS NULL OR char_length(subject_type) BETWEEN 1 AND 128)
        AND (subject_id IS NULL OR char_length(subject_id) BETWEEN 1 AND 256)
        AND (locked_by IS NULL OR char_length(locked_by) BETWEEN 1 AND 128)
        AND (last_error IS NULL OR char_length(last_error) <= 4096)
        AND (correlation_id IS NULL OR char_length(correlation_id) BETWEEN 1 AND 256)
        AND (causation_id IS NULL OR char_length(causation_id) BETWEEN 1 AND 256)
    )
);

-- Supports worker polling for runnable Saga instances. next_attempt_at is NULL
-- for immediately runnable work and non-NULL for delayed retries.
CREATE INDEX IF NOT EXISTS idx_saga_instances_running_due ON saga_instances (
    next_attempt_at ASC, created_at ASC, id ASC
)
WHERE
status = 'running';

-- Supports stale-lease recovery and operational inspection of active claims.
CREATE INDEX IF NOT EXISTS idx_saga_instances_running_lease ON saga_instances (lease_until ASC)
WHERE
status = 'running' AND lease_until IS NOT NULL;

-- Optional subject lookup for operational tooling and event-driven resumption.
CREATE INDEX IF NOT EXISTS idx_saga_instances_subject ON saga_instances (subject_type, subject_id, created_at DESC)
WHERE
subject_id IS NOT NULL;

-- Records committed forward-step completions in durable execution order. The
-- history is used to determine compensation order and must not be inferred from
-- the current Saga snapshot.
CREATE TABLE IF NOT EXISTS saga_forward_step_completions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    saga_id uuid NOT NULL REFERENCES saga_instances (id),
    step text NOT NULL,
    sequence bigint
    NOT NULL,
    attempt_count integer NOT NULL,
    compensation_state text NOT NULL DEFAULT 'not_compensated',
    completed_at timestamptz NOT NULL,
    compensation_resolved_at timestamptz NULL,
    CONSTRAINT uq_saga_forward_step_completions_saga_sequence UNIQUE (saga_id, SEQUENCE),
    CONSTRAINT chk_saga_forward_step_completions_sequence CHECK (
        SEQUENCE
        > 0
    ),
    CONSTRAINT chk_saga_forward_step_completions_attempt_count CHECK (attempt_count > 0),
    CONSTRAINT chk_saga_forward_step_completions_compensation_state CHECK (
        compensation_state IN ('not_compensated', 'compensated', 'not_required')
    ),
    CONSTRAINT chk_saga_forward_step_completions_resolution CHECK (
        (compensation_state = 'not_compensated' AND compensation_resolved_at IS NULL)
        OR (compensation_state IN ('compensated', 'not_required') AND compensation_resolved_at IS NOT NULL)
    ),
    CONSTRAINT chk_saga_forward_step_completions_timestamps CHECK (
        compensation_resolved_at IS NULL OR compensation_resolved_at >= completed_at
    ),
    CONSTRAINT chk_saga_forward_step_completions_step_length CHECK (char_length(step) BETWEEN 1 AND 128)
);

-- Compensation walks unresolved forward completions in reverse completion order.
CREATE INDEX IF NOT EXISTS idx_saga_forward_step_completions_unresolved ON saga_forward_step_completions (
    saga_id, SEQUENCE DESC
)
WHERE
compensation_state = 'not_compensated';

-- -----------------------------------------------------------------------------
-- Decisions
-- -----------------------------------------------------------------------------
-- Immutable audit envelope for governed BNPL decisions.
CREATE TABLE IF NOT EXISTS decisions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    type text NOT NULL,
    target_type text NOT NULL,
    target_id uuid NOT NULL,
    outcome text NOT NULL,
    reason_codes text[] NOT NULL DEFAULT '{}',
    policy_id text NOT NULL,
    policy_version text NOT NULL,
    jurisdiction text NOT NULL,
    actor_type text NOT NULL,
    actor_id uuid NULL,
    prior_decision_id uuid NULL REFERENCES decisions (id),
    reviewable_until timestamptz NULL,
    expires_at timestamptz NULL,
    decided_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    idempotency_key text NOT NULL DEFAULT '',
    -- Self-describing idempotency fingerprint in algorithm:digest form (for example sha256:<64-hex>).
    idempotency_fingerprint text NOT NULL DEFAULT '' CHECK (
        idempotency_fingerprint = ''
        OR idempotency_fingerprint ~ '^sha256:[0-9a-f]{64}$'
    ),
    CONSTRAINT chk_decisions_idempotency CHECK (
        (idempotency_key = '' AND idempotency_fingerprint = '')
        OR (idempotency_key <> '' AND idempotency_fingerprint <> '')
    ),
    CONSTRAINT chk_decisions_type CHECK (
        type IN (
            'eligibility',
            'credit_limit',
            'restriction',
            'contract_approval',
            'manual_override',
            'policy_governance',
            'membership',
            'credit_scope'
        )
    ),
    CONSTRAINT chk_decisions_target_type CHECK (
        target_type IN (
            'customer_profile',
            'merchant_profile',
            'merchant_outlet',
            'contract',
            'checkout_key',
            'policy_version',
            'policy_assignment',
            'business_partner',
            'business_partner_membership',
            'credit_owner',
            'merchant_participation_request',
            'merchant_acceptance_point',
            'merchant_onboarding_draft',
            'merchant_financing_eligibility',
            'merchant_purchase_channel_eligibility',
            'agreement',
            'signing_authority'
        )
    ),
    CONSTRAINT chk_decisions_outcome CHECK (
        outcome IN ('approved', 'denied', 'conditional', 'limit_set', 'restricted', 'unrestricted')
    ),
    CONSTRAINT chk_decisions_actor_type CHECK (
        actor_type IN ('system', 'admin')
        OR (
            actor_type = 'merchant' AND target_type = 'merchant_acceptance_point'
            AND type IN ('restriction', 'membership') AND actor_id IS NOT NULL
        )
    ),
    CONSTRAINT chk_decisions_jurisdiction CHECK (jurisdiction IN ('IR')),
    CONSTRAINT chk_decisions_text_lengths CHECK (
        char_length(policy_id) BETWEEN 1 AND 128
        AND char_length(policy_version) BETWEEN 1 AND 64
        AND char_length(idempotency_key) <= 256
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_decisions_idempotency_key ON decisions (idempotency_key)
WHERE
idempotency_key <> '';

CREATE INDEX IF NOT EXISTS idx_decisions_target ON decisions (target_type, target_id);

CREATE INDEX IF NOT EXISTS idx_decisions_prior_decision_id ON decisions (prior_decision_id)
WHERE
prior_decision_id IS NOT NULL;

-- Decision UPDATE privilege enables existing row locks, not alteration of
-- immutable participation decisions. Other Decision families are unchanged.
CREATE OR REPLACE FUNCTION bnpl.guard_point_governance_decision() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF OLD.target_type IN ('merchant_acceptance_point', 'merchant_onboarding_draft')
       OR (TG_OP = 'UPDATE' AND NEW.target_type IN ('merchant_acceptance_point', 'merchant_onboarding_draft')) THEN
        RAISE EXCEPTION 'merchant governance Decision is immutable'
            USING ERRCODE = '23514', CONSTRAINT = 'guard_point_governance_decision';
    END IF;
    IF TG_OP = 'DELETE' THEN
        RETURN OLD;
    END IF;
    RETURN NEW;
END;
$body$;
CREATE TRIGGER guard_point_governance_decision BEFORE UPDATE OR DELETE ON decisions
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_point_governance_decision();


-- -----------------------------------------------------------------------------
-- Credit owners (one immutable Iranian national code per legal person)
-- -----------------------------------------------------------------------------
-- Raw national_code is intentionally stored as text. It is never a mobile
-- number or a Customer Reference Service account identifier.
CREATE TABLE IF NOT EXISTS credit_owners (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    national_code text NOT NULL UNIQUE,
    created_at timestamptz NOT NULL DEFAULT now(),
    -- The one valid credit scope of this legal person. NULL means no explicit
    -- scope was ever assigned (personal credit applies while no membership is
    -- open). Internal-only; never exposed on customer APIs.
    credit_scope text NULL,
    scope_generation bigint NOT NULL DEFAULT 1 CHECK (scope_generation > 0),
    -- Fence to the owner's open business partner membership
    -- (pending | active | suspended | pending_termination). The foreign key
    -- to business_partner_memberships is added after that table exists.
    open_membership_id uuid NULL,
    CONSTRAINT chk_credit_owners_national_code CHECK (national_code ~ '^[0-9]{10}$'),
    CONSTRAINT chk_credit_owners_credit_scope CHECK (
        credit_scope IS NULL OR credit_scope IN ('personal', 'organizational')
    ),
    -- An organizational scope is meaningful only while a membership is open.
    CONSTRAINT chk_credit_owners_organizational_scope_membership CHECK (
        credit_scope IS DISTINCT FROM 'organizational' OR open_membership_id IS NOT NULL
    ),
    CONSTRAINT uq_credit_owners_id_national_code UNIQUE (id, national_code)
);

-- Generation is server-owned; changing the effective scope or organizational
-- membership retires the previous generation. A suspension does neither.
CREATE OR REPLACE FUNCTION bnpl.guard_credit_owner_scope_generation() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF TG_OP = 'INSERT' THEN
        NEW.scope_generation := 1;
    ELSIF COALESCE(OLD.credit_scope,'personal') IS DISTINCT FROM COALESCE(NEW.credit_scope,'personal')
          OR (NEW.credit_scope = 'organizational'
              AND NEW.open_membership_id IS DISTINCT FROM OLD.open_membership_id) THEN
        NEW.scope_generation := OLD.scope_generation + 1;
    ELSE
        NEW.scope_generation := OLD.scope_generation;
    END IF;
    RETURN NEW;
END
$body$;

CREATE TRIGGER guard_credit_owner_scope_generation
BEFORE INSERT OR UPDATE ON credit_owners FOR EACH ROW
EXECUTE FUNCTION bnpl.guard_credit_owner_scope_generation();

-- A legitimate correction is an operator-reviewed process, not an UPDATE on
-- an existing national code or on a profile's immutable legal-person link.
CREATE OR REPLACE FUNCTION bnpl.guard_credit_owner_identity() RETURNS trigger
LANGUAGE plpgsql SET search_path = bnpl, pg_temp AS $guard_credit_owner$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION USING ERRCODE = '23503', CONSTRAINT = 'credit_owner_identity_immutable', MESSAGE = 'Credit owner cannot be deleted';
    END IF;
    IF OLD.id IS DISTINCT FROM NEW.id OR OLD.national_code IS DISTINCT FROM NEW.national_code THEN
        RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'credit_owner_identity_immutable', MESSAGE = 'Credit owner national code is immutable';
    END IF;
    RETURN NEW;
END
$guard_credit_owner$;

CREATE TRIGGER credit_owners_identity_immutable
BEFORE UPDATE OR DELETE ON credit_owners FOR EACH ROW
EXECUTE FUNCTION bnpl.guard_credit_owner_identity();

-- -----------------------------------------------------------------------------
-- Business partners (legal-entity organizations sponsoring organizational credit)
-- -----------------------------------------------------------------------------
-- A business partner is an organization validated against the Identity Service
-- organization reference. It carries no person identity and is intentionally
-- independent from merchant_profiles.
CREATE TABLE IF NOT EXISTS business_partners (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Identity Service organization id; never an authenticated subject id.
    external_organization_id uuid NOT NULL,
    display_name text NOT NULL,
    status text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT uq_business_partners_external_organization_id UNIQUE (external_organization_id),
    CONSTRAINT chk_business_partners_status CHECK (status IN ('active', 'suspended', 'terminated')),
    CONSTRAINT chk_business_partners_display_name CHECK (char_length(btrim(display_name)) BETWEEN 1 AND 256)
);

-- An eligibility approval authorizes exactly one membership of the approved
-- owner and partner. Its Decision and purpose are immutable and can be audited
-- after a membership terminates.
CREATE TABLE IF NOT EXISTS business_partner_membership_eligibilities (
    decision_id uuid PRIMARY KEY REFERENCES decisions (id),
    business_partner_id uuid NOT NULL REFERENCES business_partners (id),
    credit_owner_id uuid NOT NULL REFERENCES credit_owners (id),
    CONSTRAINT uq_membership_eligibility_identity UNIQUE (decision_id, business_partner_id, credit_owner_id)
);

CREATE OR REPLACE FUNCTION bnpl.guard_membership_eligibility() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF TG_OP <> 'INSERT' THEN
        RAISE EXCEPTION 'membership eligibility binding is immutable' USING ERRCODE = '23514';
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM decisions d
        WHERE d.id = NEW.decision_id AND d.type = 'eligibility'
          AND d.outcome = 'approved' AND d.target_type = 'credit_owner' AND d.target_id = NEW.credit_owner_id
          AND d.policy_id = 'business-partner-membership' AND d.policy_version = 'v1'
          AND d.reason_codes = ARRAY['MEMBERSHIP_ELIGIBILITY_APPROVED']::text[]
    ) THEN
        RAISE EXCEPTION 'membership eligibility requires its approved decision' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$body$;

CREATE TRIGGER guard_membership_eligibility BEFORE INSERT OR UPDATE OR DELETE
ON business_partner_membership_eligibilities FOR EACH ROW EXECUTE FUNCTION bnpl.guard_membership_eligibility();

-- Membership of one credit owner in one business partner. A credit owner has
-- at most one open membership; open memberships block membership in another
-- organization and credit scope transfer.
CREATE TABLE IF NOT EXISTS business_partner_memberships (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    business_partner_id uuid NOT NULL REFERENCES business_partners (id),
    credit_owner_id uuid NOT NULL REFERENCES credit_owners (id),
    eligibility_decision_id uuid NOT NULL UNIQUE,
    status text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    suspended_at timestamptz NULL,
    termination_requested_at timestamptz NULL,
    termination_prior_status text NULL,
    terminated_at timestamptz NULL,
    last_decision_id uuid NULL REFERENCES decisions (id),
    CONSTRAINT chk_business_partner_memberships_status CHECK (
        status IN ('pending', 'active', 'suspended', 'pending_termination', 'terminated')
    ),
    CONSTRAINT chk_business_partner_memberships_suspended_at CHECK (status <> 'suspended' OR suspended_at IS NOT NULL),
    CONSTRAINT chk_business_partner_memberships_termination_request CHECK (
        CASE
            WHEN status = 'pending_termination'
                THEN
                    termination_requested_at IS NOT NULL AND termination_prior_status IS NOT NULL
                    AND termination_prior_status IN ('active', 'suspended')
            ELSE termination_requested_at IS NULL AND termination_prior_status IS NULL
        END
    ),
    CONSTRAINT fk_membership_approved_eligibility
    FOREIGN KEY (eligibility_decision_id, business_partner_id, credit_owner_id)
    REFERENCES business_partner_membership_eligibilities (decision_id, business_partner_id, credit_owner_id),
    CONSTRAINT chk_business_partner_memberships_terminated_at CHECK (
        (status = 'terminated') = (terminated_at IS NOT NULL)
    ),
    CONSTRAINT uq_business_partner_memberships_id_credit_owner UNIQUE (id, credit_owner_id)
);

-- credit_owners.open_membership_id may only reference a membership of the same
-- credit owner. Owners and memberships reference each other, so this foreign
-- key is added once both tables exist.
ALTER TABLE credit_owners
ADD CONSTRAINT fk_credit_owners_open_membership FOREIGN KEY (
    open_membership_id, id
) REFERENCES business_partner_memberships (id, credit_owner_id);

-- Identity and lifecycle are immutable except for explicit transitions.
CREATE OR REPLACE FUNCTION bnpl.guard_business_partner_membership() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
DECLARE
    expected_type text;
    expected_outcome text;
    expected_reason text;
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.status = 'pending' AND NEW.last_decision_id = NEW.eligibility_decision_id THEN
            RETURN NEW;
        END IF;
        IF NEW.status = 'active' AND EXISTS (
            SELECT 1 FROM decisions d
            WHERE d.id = NEW.last_decision_id AND d.type = 'credit_scope'
              AND d.outcome = 'approved' AND d.target_type = 'credit_owner' AND d.target_id = NEW.credit_owner_id
              AND d.policy_id = 'business-partner-membership' AND d.policy_version = 'v1'
              AND d.prior_decision_id = NEW.eligibility_decision_id
              AND 'CREDIT_SCOPE_TRANSFERRED_TO_ORGANIZATIONAL' = ANY(d.reason_codes)
        ) THEN
            RETURN NEW;
        END IF;
        RAISE EXCEPTION 'initial membership status requires its originating decision' USING ERRCODE = '23514';
    END IF;
    IF TG_OP = 'DELETE' OR OLD.status = 'terminated' THEN
        RAISE EXCEPTION 'membership history is immutable' USING ERRCODE = '23514';
    END IF;
    IF (OLD.id, OLD.business_partner_id, OLD.credit_owner_id, OLD.eligibility_decision_id, OLD.created_at)
        IS DISTINCT FROM
       (NEW.id, NEW.business_partner_id, NEW.credit_owner_id, NEW.eligibility_decision_id, NEW.created_at) THEN
        RAISE EXCEPTION 'membership identity is immutable' USING ERRCODE = '23514';
    END IF;
    IF NOT (
        (OLD.status = 'pending' AND NEW.status IN ('active', 'terminated'))
        OR (OLD.status = 'active' AND NEW.status IN ('suspended', 'pending_termination', 'terminated'))
        OR (OLD.status = 'suspended' AND NEW.status IN ('active', 'pending_termination', 'terminated'))
        OR (OLD.status = 'pending_termination' AND (NEW.status = OLD.termination_prior_status OR NEW.status = 'terminated'))
    ) THEN
        RAISE EXCEPTION 'invalid membership lifecycle transition' USING ERRCODE = '23514';
    END IF;
    IF NEW.status = 'pending_termination' AND NEW.termination_prior_status IS DISTINCT FROM OLD.status THEN
        RAISE EXCEPTION 'termination must record the actual previous status' USING ERRCODE = '23514';
    END IF;

    IF NEW.status = 'terminated' THEN
        expected_type := 'membership';
        expected_outcome := 'approved';
        expected_reason := 'MEMBERSHIP_TERMINATED';
    ELSIF OLD.status = 'pending' AND NEW.status = 'active' THEN
        expected_type := 'membership';
        expected_outcome := 'approved';
        expected_reason := 'MEMBERSHIP_ACTIVATED';
    ELSIF OLD.status = 'active' THEN
        expected_type := 'restriction';
        expected_outcome := 'restricted';
        expected_reason := CASE WHEN NEW.status = 'suspended'
            THEN 'MEMBERSHIP_SUSPENDED' ELSE 'MEMBERSHIP_TERMINATION_REQUESTED' END;
    ELSIF NEW.status = 'active' THEN
        expected_type := 'restriction';
        expected_outcome := 'unrestricted';
        expected_reason := CASE WHEN OLD.status = 'suspended'
            THEN 'MEMBERSHIP_REACTIVATED' ELSE 'MEMBERSHIP_TERMINATION_CANCELLED' END;
    END IF;

    IF expected_reason IS NOT NULL AND (
        NEW.last_decision_id IS NOT DISTINCT FROM OLD.last_decision_id OR NOT EXISTS (
            SELECT 1 FROM decisions d
            WHERE d.id = NEW.last_decision_id AND d.type = expected_type
              AND d.outcome = expected_outcome AND d.target_type = 'business_partner_membership' AND d.target_id = NEW.id
              AND d.policy_id = 'business-partner-membership' AND d.policy_version = 'v1'
              AND d.prior_decision_id IS NOT DISTINCT FROM OLD.last_decision_id
              AND expected_reason = ANY(d.reason_codes)
        )
    ) THEN
        RAISE EXCEPTION 'membership transition requires its governed decision' USING ERRCODE = '23514';
    END IF;
    IF expected_reason IS NULL AND NEW.last_decision_id IS DISTINCT FROM OLD.last_decision_id THEN
        RAISE EXCEPTION 'unchanged purchase restriction cannot replace the last decision' USING ERRCODE = '23514';
    END IF;

    RETURN NEW;
END;
$body$;

CREATE TRIGGER guard_business_partner_membership BEFORE INSERT OR UPDATE OR DELETE
ON business_partner_memberships FOR EACH ROW EXECUTE FUNCTION bnpl.guard_business_partner_membership();

-- Check both directions after both rows have been updated. The unique partial
-- index below guarantees that a lookup can return at most one open membership.
CREATE OR REPLACE FUNCTION bnpl.guard_credit_owner_open_membership() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
DECLARE
    owner_id uuid;
    owner_scope text;
    owner_pointer uuid;
    membership_id uuid;
    membership_status text;
BEGIN
    IF TG_TABLE_NAME = 'credit_owners' THEN
        owner_id := NEW.id;
    ELSE
        owner_id := NEW.credit_owner_id;
    END IF;
    SELECT o.credit_scope, o.open_membership_id INTO owner_scope, owner_pointer
    FROM credit_owners o WHERE o.id = owner_id;
    SELECT m.id, m.status INTO membership_id, membership_status
    FROM business_partner_memberships m WHERE m.credit_owner_id = owner_id
       AND m.status IN ('pending', 'active', 'suspended', 'pending_termination');

    IF owner_pointer IS DISTINCT FROM membership_id THEN
        RAISE EXCEPTION 'credit owner and open membership must identify each other' USING ERRCODE = '23514';
    END IF;
    IF (owner_scope IS NOT DISTINCT FROM 'organizational') IS DISTINCT FROM
       COALESCE(membership_status IN ('active', 'suspended', 'pending_termination'), false) THEN
        RAISE EXCEPTION 'credit scope does not agree with the membership lifecycle' USING ERRCODE = '23514';
    END IF;
    RETURN NULL;
END;
$body$;

CREATE CONSTRAINT TRIGGER guard_credit_owner_open_membership AFTER INSERT OR UPDATE ON credit_owners
DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION bnpl.guard_credit_owner_open_membership();

CREATE CONSTRAINT TRIGGER guard_open_membership_credit_owner AFTER INSERT OR UPDATE ON business_partner_memberships
DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION bnpl.guard_credit_owner_open_membership();

CREATE UNIQUE INDEX IF NOT EXISTS uq_business_partner_memberships_open_credit_owner ON business_partner_memberships (
    credit_owner_id
)
WHERE
status IN ('pending', 'active', 'suspended', 'pending_termination');

CREATE INDEX IF NOT EXISTS idx_business_partner_memberships_partner ON business_partner_memberships (
    business_partner_id, created_at, id
);

-- -----------------------------------------------------------------------------
-- Customer Profiles
-- -----------------------------------------------------------------------------
-- BNPL-specific customer profiles.
--
-- A customer profile never owns raw identity data such as national ID,
-- phone number, or birthdate, and never performs or persists identity
-- verification. Customer identity verification is owned by the upstream
-- Identity Service; BNPL receives an already authenticated Identity subject
-- (external_subject_id / x-auth-subject-id) through the trusted gateway
-- boundary. Customer Reference Service customer_id is stored separately as
-- external_customer_id.
CREATE TABLE IF NOT EXISTS customer_profiles (
    -- Unique profile identifier assigned by the database.
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Identity Service subject UUID (x-auth-subject-id).
    external_subject_id uuid NOT NULL UNIQUE,
    -- Customer Reference Service customer_id this BNPL profile belongs to.
    external_customer_id uuid NOT NULL UNIQUE,
    -- Permanent one-to-many relationship between a legal person and CRS accounts.
    credit_owner_id uuid NOT NULL REFERENCES credit_owners (id),
    -- Regulatory jurisdiction that governs this customer's BNPL profile.
    jurisdiction text NOT NULL,
    -- Current lifecycle state of the BNPL profile.
    status text NOT NULL,
    -- Creation and update timestamps.
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT chk_customer_profiles_status CHECK (status IN ('active', 'deactivated', 'terminated')),
    CONSTRAINT chk_customer_profiles_jurisdiction CHECK (jurisdiction IN ('IR')),
    CONSTRAINT uq_customer_profiles_id_owner UNIQUE (id, credit_owner_id),
    CONSTRAINT uq_customer_profiles_id_external_customer UNIQUE (id, external_customer_id)
);

CREATE INDEX IF NOT EXISTS idx_customer_profiles_credit_owner ON customer_profiles (credit_owner_id);

CREATE OR REPLACE FUNCTION bnpl.guard_customer_profile_identity() RETURNS trigger
LANGUAGE plpgsql SET search_path = bnpl, pg_temp AS $guard_customer_identity$
BEGIN
    IF OLD.id IS DISTINCT FROM NEW.id
       OR OLD.external_subject_id IS DISTINCT FROM NEW.external_subject_id
       OR OLD.external_customer_id IS DISTINCT FROM NEW.external_customer_id
       OR OLD.credit_owner_id IS DISTINCT FROM NEW.credit_owner_id THEN
        RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'customer_profile_identity_immutable', MESSAGE = 'Customer account identity and legal person are immutable';
    END IF;
    RETURN NEW;
END
$guard_customer_identity$;

CREATE TRIGGER customer_profiles_identity_immutable
BEFORE UPDATE ON customer_profiles FOR EACH ROW
EXECUTE FUNCTION bnpl.guard_customer_profile_identity();

COMMENT ON COLUMN customer_profiles.external_subject_id IS 'Identity Service subject UUID from x-auth-subject-id; never NULL; distinct from Customer Reference Service customer_id (external_customer_id) and from customer_profiles.id.';

-- -----------------------------------------------------------------------------
-- Policy Assignments
-- -----------------------------------------------------------------------------
-- Runtime business data mapping a generic subject to one versioned policy
-- family. Policy definitions/limits live in code; this table stores only who
-- receives which policy and preserves assignment history over time.
-- Business-owned policies. Configuration versions are immutable after publication;
-- only effective assignment intervals can be closed or replaced.
CREATE TABLE IF NOT EXISTS policies (
    id uuid PRIMARY KEY,
    family text NOT NULL CHECK (char_length(family) BETWEEN 1 AND 64),
    code text NOT NULL CHECK (code ~ '^[a-z][a-z0-9_]{0,63}$'),
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 200),
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL,
    UNIQUE (family, code)
);

-- Each family has an independent cache revision. Readers fence it with the
-- same transaction-scoped lock as assignment writers.
CREATE TABLE IF NOT EXISTS policy_family_revisions (
    family text PRIMARY KEY CHECK (char_length(family) BETWEEN 1 AND 64),
    revision bigint NOT NULL CHECK (revision > 0)
);

-- Successful command receipts are immutable, including their original result.
-- This is technical idempotency evidence, not a business Decision.
CREATE TABLE IF NOT EXISTS policy_command_receipts (
    operation text NOT NULL CHECK (char_length(operation) BETWEEN 1 AND 64),
    command_id uuid NOT NULL,
    actor_id uuid NOT NULL,
    target_id uuid NOT NULL,
    fingerprint text NOT NULL CHECK (fingerprint ~ '^[0-9a-f]{64}$'),
    response jsonb NOT NULL,
    PRIMARY KEY (operation, command_id)
);
CREATE INDEX IF NOT EXISTS idx_policy_command_editors ON policy_command_receipts (target_id, actor_id) WHERE operation
= 'edit_draft';

-- Administrative receipts share one command namespace across membership,
-- eligibility configuration and financing plan commands. Runtime reads and
-- inserts snapshots, but may not overwrite or delete the original result.
CREATE TABLE IF NOT EXISTS admin_command_receipts (
    command_id uuid PRIMARY KEY CHECK (command_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    operation text NOT NULL CHECK (operation ~ '^[a-z][a-z0-9._]{0,95}$'),
    fingerprint text NOT NULL CHECK (fingerprint ~ '^[0-9a-f]{64}$'),
    result jsonb NOT NULL CHECK (jsonb_typeof(result) IN ('object', 'array'))
);

-- Durable exclusive execution for Financial Core commands. Identity and
-- immutable inputs are stored before any network call. A lease and generation
-- fence concurrent workers; receipts remain the authoritative local result.
CREATE TABLE IF NOT EXISTS financial_command_executions (
    command_id uuid PRIMARY KEY CHECK (command_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    operation text NOT NULL CHECK (operation ~ '^[a-z][a-z0-9._]{0,95}$'),
    fingerprint text NOT NULL CHECK (fingerprint ~ '^[0-9a-f]{64}$'),
    immutable_input jsonb NOT NULL CHECK (jsonb_typeof(immutable_input) = 'object'),
    status text NOT NULL CHECK (status IN ('pending', 'dispatching', 'succeeded', 'unresolved')),
    generation bigint NOT NULL DEFAULT 0 CHECK (generation >= 0),
    lease_token uuid NULL,
    lease_until timestamptz NULL,
    result jsonb NULL CHECK (result IS NULL OR jsonb_typeof(result) IN ('object', 'array')),
    dispatch_tokens jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(dispatch_tokens) = 'object'),
    evidence jsonb NULL CHECK (evidence IS NULL OR jsonb_typeof(evidence) = 'object'),
    conflict_evidence jsonb NULL CHECK (
        conflict_evidence IS NULL
        OR (jsonb_typeof(conflict_evidence) = 'array' AND jsonb_array_length(conflict_evidence) > 0)
    ),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT chk_financial_command_executions_lease_pair CHECK ((lease_token IS NULL) = (lease_until IS NULL)),
    CONSTRAINT chk_financial_command_executions_succeeded_result CHECK (status <> 'succeeded' OR result IS NOT NULL)
);

CREATE INDEX IF NOT EXISTS idx_financial_command_executions_lease
ON financial_command_executions (lease_until, command_id)
WHERE lease_until IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_financial_command_checkout_sep_predecessor
ON financial_command_executions ((immutable_input ->> 'PredecessorID'))
WHERE operation = 'checkout.sep_retry.admit';

CREATE INDEX IF NOT EXISTS idx_financial_command_checkout_sep_recovery
ON financial_command_executions (updated_at, command_id)
WHERE operation IN ('checkout.sep_retry.admit', 'checkout.sep_retry.replace') AND conflict_evidence IS NULL;

CREATE INDEX IF NOT EXISTS idx_financial_command_collection_sep_batch
ON financial_command_executions ((immutable_input ->> 'BatchID'), created_at)
WHERE operation IN ('collection.sep_retry.admit', 'collection.sep_retry.replace');

CREATE INDEX IF NOT EXISTS idx_financial_command_collection_sep_recovery
ON financial_command_executions (updated_at, command_id)
WHERE operation IN ('collection.sep_retry.admit', 'collection.sep_retry.replace') AND conflict_evidence IS NULL;

CREATE OR REPLACE FUNCTION bnpl.guard_financial_command_execution() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, bnpl
AS $body$
BEGIN
    IF TG_OP = 'UPDATE' AND (
        NEW.command_id IS DISTINCT FROM OLD.command_id
        OR NEW.operation IS DISTINCT FROM OLD.operation
        OR NEW.fingerprint IS DISTINCT FROM OLD.fingerprint
        OR NEW.immutable_input IS DISTINCT FROM OLD.immutable_input
        OR NEW.created_at IS DISTINCT FROM OLD.created_at
    ) THEN
        RAISE EXCEPTION 'financial command identity is immutable' USING ERRCODE = '23514';
    END IF;

    IF TG_OP = 'UPDATE' AND OLD.status = 'succeeded' AND NEW.status IS DISTINCT FROM 'succeeded' THEN
        RAISE EXCEPTION 'succeeded financial command cannot be reopened' USING ERRCODE = '23514';
    END IF;

    IF TG_OP = 'UPDATE' AND OLD.conflict_evidence IS NOT NULL AND (
        NEW.generation IS DISTINCT FROM OLD.generation
        OR (OLD.result IS NULL AND NEW.result IS NOT NULL)
        OR (NEW.lease_token IS NOT NULL AND NEW.lease_token IS DISTINCT FROM OLD.lease_token)
        OR (NEW.lease_until IS NOT NULL AND NEW.lease_until IS DISTINCT FROM OLD.lease_until)
    ) THEN
        RAISE EXCEPTION 'unresolved financial conflict blocks new execution' USING ERRCODE = '23514';
    END IF;

    IF TG_OP = 'UPDATE' AND OLD.result IS NOT NULL AND NEW.result IS DISTINCT FROM OLD.result THEN
        RAISE EXCEPTION 'financial command result is immutable' USING ERRCODE = '23514';
    END IF;

    -- Dispatch tokens are a map of generation to UUID string: containment
    -- protects existing scalar values while allowing new generation keys.
    IF NOT (NEW.dispatch_tokens @> OLD.dispatch_tokens) THEN
        RAISE EXCEPTION 'financial command evidence is immutable' USING ERRCODE = '23514';
    END IF;

    -- Evidence may contain arbitrary nested JSON. New top-level facts may be
    -- added, but containment is too weak to protect an existing fact's value.
    IF OLD.evidence IS NOT NULL AND NEW.evidence IS DISTINCT FROM OLD.evidence THEN
        IF NEW.evidence IS NULL OR EXISTS (
            SELECT 1
            FROM jsonb_each(OLD.evidence) AS previous(key, value)
            WHERE NEW.evidence -> previous.key IS DISTINCT FROM previous.value
        ) THEN
            RAISE EXCEPTION 'financial command evidence is immutable' USING ERRCODE = '23514';
        END IF;
    END IF;

    -- Conflict observations form an ordered, append-only history. Require
    -- every prior observation to remain exactly equal at its old ordinal;
    -- set containment would allow reordering, duplicates to disappear, and
    -- nested edits. Expand each JSONB array once, rather than repeatedly
    -- extracting from a potentially TOASTed value inside a loop.
    IF OLD.conflict_evidence IS NOT NULL AND NEW.conflict_evidence IS DISTINCT FROM OLD.conflict_evidence THEN
        IF jsonb_typeof(NEW.conflict_evidence) IS DISTINCT FROM 'array' THEN
            RAISE EXCEPTION 'financial command conflict history is append-only' USING ERRCODE = '23514';
        END IF;

        IF EXISTS (
            SELECT 1
            FROM jsonb_array_elements(OLD.conflict_evidence) WITH ORDINALITY AS previous(value, ordinal)
            LEFT JOIN jsonb_array_elements(NEW.conflict_evidence) WITH ORDINALITY AS revised(value, ordinal)
                USING (ordinal)
            WHERE revised.value IS DISTINCT FROM previous.value
        ) THEN
            RAISE EXCEPTION 'financial command conflict history is append-only' USING ERRCODE = '23514';
        END IF;
    END IF;

    RETURN NEW;
END;
$body$;

DROP TRIGGER IF EXISTS guard_financial_command_execution ON financial_command_executions;
CREATE TRIGGER guard_financial_command_execution
BEFORE UPDATE ON financial_command_executions
FOR EACH ROW
EXECUTE FUNCTION bnpl.guard_financial_command_execution();

CREATE TABLE IF NOT EXISTS policy_versions (
    id uuid PRIMARY KEY,
    policy_id uuid NOT NULL REFERENCES policies (id),
    version integer NOT NULL CHECK (version > 0),
    revision integer NOT NULL CHECK (revision > 0),
    schema_version integer NOT NULL CHECK (schema_version > 0),
    evaluator_version text NOT NULL CHECK (char_length(evaluator_version) BETWEEN 1 AND 64),
    configuration jsonb NOT NULL CHECK (jsonb_typeof(configuration) = 'object'),
    conditions jsonb NOT NULL DEFAULT 'null'::jsonb CHECK (jsonb_typeof(conditions) IN ('object', 'null')),
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    updated_by uuid NOT NULL,
    published_at timestamptz NULL,
    published_by uuid NULL,
    CHECK ((published_at IS NULL) = (published_by IS NULL)),
    UNIQUE (policy_id, version)
);

-- Enforce publication immutability even if a future runtime caller forgets
-- the optimistic-lock predicate. Draft identity and evaluator are immutable.
CREATE OR REPLACE FUNCTION bnpl.guard_policy_version_update() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF OLD.published_at IS NOT NULL OR NEW.id IS DISTINCT FROM OLD.id
        OR NEW.policy_id IS DISTINCT FROM OLD.policy_id OR NEW.version IS DISTINCT FROM OLD.version
        OR NEW.schema_version IS DISTINCT FROM OLD.schema_version
        OR NEW.evaluator_version IS DISTINCT FROM OLD.evaluator_version
        OR NEW.created_by IS DISTINCT FROM OLD.created_by OR NEW.created_at IS DISTINCT FROM OLD.created_at
        OR NEW.revision <> OLD.revision + 1 THEN
        RAISE EXCEPTION 'immutable policy version or invalid revision' USING ERRCODE = '23514';
    END IF;
    IF NEW.published_at IS NOT NULL AND (NEW.configuration IS DISTINCT FROM OLD.configuration OR NEW.conditions IS DISTINCT FROM OLD.conditions) THEN
        RAISE EXCEPTION 'publication must not edit a draft' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$body$;
DROP TRIGGER IF EXISTS guard_policy_version_update ON policy_versions;
CREATE TRIGGER guard_policy_version_update BEFORE UPDATE ON policy_versions
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_policy_version_update();

-- Structured evidence is attached only to significant business decisions.
CREATE TABLE IF NOT EXISTS decision_reasons (
    decision_id uuid NOT NULL REFERENCES decisions (id),
    sequence_no integer NOT NULL CHECK (sequence_no > 0),
    reason_code text NOT NULL CHECK (char_length(reason_code) BETWEEN 1 AND 128),
    rule_code text NOT NULL CHECK (char_length(rule_code) BETWEEN 1 AND 128),
    rule_version text NOT NULL CHECK (char_length(rule_version) BETWEEN 1 AND 64),
    evaluation_outcome text NOT NULL CHECK (evaluation_outcome IN ('passed', 'failed', 'not_applicable')),
    evidence jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(evidence) = 'object'),
    created_at timestamptz NOT NULL,
    PRIMARY KEY (decision_id, sequence_no)
);

CREATE TABLE IF NOT EXISTS policy_assignments (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    managed_version_id uuid NULL REFERENCES policy_versions (id),
    priority integer NOT NULL DEFAULT 0 CHECK (priority BETWEEN -100000 AND 100000),
    subject_type text NOT NULL,
    subject_id text NOT NULL,
    policy_family text NOT NULL,
    policy_id text NOT NULL,
    policy_version text NOT NULL,
    reason text NOT NULL DEFAULT '', source text NOT NULL DEFAULT '',
    valid_from timestamptz NOT NULL,
    valid_until timestamptz NULL,
    created_by text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT chk_policy_assignments_text_lengths CHECK (
        char_length(subject_id) BETWEEN 1 AND 256
        AND char_length(policy_id) BETWEEN 1 AND 128
        AND char_length(policy_version) BETWEEN 1 AND 64
        AND char_length(reason) <= 512
        AND char_length(source) <= 128
        AND char_length(created_by) BETWEEN 1 AND 256
    ),
    CONSTRAINT chk_policy_assignments_interval CHECK (valid_until IS NULL OR valid_until >= valid_from)
);

-- At most one open-ended assignment may exist for one subject/policy family.
-- Historical rows remain queryable after they are closed.
CREATE UNIQUE INDEX IF NOT EXISTS uq_policy_assignments_open ON policy_assignments (
    subject_type, subject_id, policy_family
)
WHERE
valid_until IS NULL AND managed_version_id IS NULL;

-- Managed rows can have several simultaneously applicable priorities.
CREATE INDEX IF NOT EXISTS idx_managed_policy_assignment_scope ON policy_assignments (
    policy_family, subject_type, subject_id, priority DESC, valid_from
) WHERE managed_version_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_managed_policy_assignment_version ON policy_assignments (
    managed_version_id
) WHERE managed_version_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_policy_assignments_active_lookup ON policy_assignments (
    subject_type, subject_id, policy_family, valid_from DESC
);

-- Managed assignment denormalized identity must stay aligned with the published
-- version row. Expiration may only shorten valid_until; reactivation requires
-- a new assignment row. Business priority/composition rules stay in the app.
--
-- Insert identity checks use a CONSTRAINT TRIGGER so sibling data-modifying
-- CTEs (policy + version + assignment in one WITH) are visible: plain BEFORE
-- INSERT SELECT cannot see rows inserted by peer CTEs in the same statement.
CREATE OR REPLACE FUNCTION bnpl.guard_policy_assignment_update() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF NEW.id IS DISTINCT FROM OLD.id
        OR NEW.managed_version_id IS DISTINCT FROM OLD.managed_version_id
        OR NEW.policy_family IS DISTINCT FROM OLD.policy_family
        OR NEW.policy_id IS DISTINCT FROM OLD.policy_id
        OR NEW.policy_version IS DISTINCT FROM OLD.policy_version
        OR NEW.subject_type IS DISTINCT FROM OLD.subject_type
        OR NEW.subject_id IS DISTINCT FROM OLD.subject_id
        OR NEW.priority IS DISTINCT FROM OLD.priority
        OR NEW.valid_from IS DISTINCT FROM OLD.valid_from
        OR NEW.created_by IS DISTINCT FROM OLD.created_by
        OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'managed policy assignment identity is immutable' USING ERRCODE = '23514';
    END IF;
    IF OLD.valid_until IS NOT NULL AND (NEW.valid_until IS NULL OR NEW.valid_until > OLD.valid_until) THEN
        RAISE EXCEPTION 'managed policy assignment expiration may only shorten' USING ERRCODE = '23514';
    END IF;
    IF NEW.valid_until IS NOT NULL AND NEW.valid_until < NEW.valid_from THEN
        RAISE EXCEPTION 'managed policy assignment interval invalid' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$body$;

CREATE OR REPLACE FUNCTION bnpl.guard_policy_assignment_insert() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
DECLARE
    v_policy_id uuid;
    v_family text;
    v_version integer;
    v_published_at timestamptz;
BEGIN
    IF NEW.managed_version_id IS NULL THEN
        RETURN NULL;
    END IF;

    SELECT p.id, p.family, v.version, v.published_at
      INTO v_policy_id, v_family, v_version, v_published_at
      FROM policy_versions v
      JOIN policies p ON p.id = v.policy_id
     WHERE v.id = NEW.managed_version_id;

    IF v_policy_id IS NULL THEN
        RAISE EXCEPTION 'managed policy assignment version missing' USING ERRCODE = '23503';
    END IF;
    IF v_published_at IS NULL THEN
        RAISE EXCEPTION 'managed policy assignment requires published version' USING ERRCODE = '23514';
    END IF;
    IF NEW.policy_family IS DISTINCT FROM v_family
        OR NEW.policy_id IS DISTINCT FROM v_policy_id::text
        OR NEW.policy_version IS DISTINCT FROM v_version::text THEN
        RAISE EXCEPTION 'managed policy assignment identity mismatch' USING ERRCODE = '23514';
    END IF;
    RETURN NULL;
END;
$body$;

DROP TRIGGER IF EXISTS guard_policy_assignment_insert ON policy_assignments;
DROP TRIGGER IF EXISTS guard_policy_assignment_update ON policy_assignments;
DROP TRIGGER IF EXISTS guard_policy_assignment_write ON policy_assignments;

CREATE TRIGGER guard_policy_assignment_update BEFORE UPDATE ON policy_assignments
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_policy_assignment_update();

-- AFTER ROW + CONSTRAINT TRIGGER DEFERRABLE INITIALLY DEFERRED: runs at
-- commit so WITH inserts of policy_versions in the same transaction are
-- visible (plain BEFORE INSERT SELECT cannot see sibling CTE rows).
CREATE CONSTRAINT TRIGGER guard_policy_assignment_insert
AFTER INSERT ON policy_assignments
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_policy_assignment_insert();

-- Revision counters are monotonic; resets are rejected.
CREATE OR REPLACE FUNCTION bnpl.guard_policy_family_revision_update() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF NEW.family IS DISTINCT FROM OLD.family OR NEW.revision <= OLD.revision THEN
        RAISE EXCEPTION 'policy family revision must increase' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$body$;
DROP TRIGGER IF EXISTS guard_policy_family_revision_update ON policy_family_revisions;
CREATE TRIGGER guard_policy_family_revision_update BEFORE UPDATE ON policy_family_revisions
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_policy_family_revision_update();

-- Revision ownership stays in the database, including writes outside the
-- repository. This runs only after a row has changed (no ON CONFLICT/no-op
-- increments), and increments and assignment writes commit or roll back together.
CREATE OR REPLACE FUNCTION bnpl.bump_managed_policy_assignment_revision() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, bnpl, pg_temp AS $body$
DECLARE
    affected_family text;
BEGIN
    IF TG_OP = 'DELETE' THEN
        IF OLD.managed_version_id IS NULL OR OLD.valid_until = OLD.valid_from THEN
            RETURN NULL;
        END IF;
        affected_family := OLD.policy_family;
    ELSE
        IF NEW.managed_version_id IS NULL THEN
            RETURN NULL;
        END IF;
        IF TG_OP = 'UPDATE' THEN
            IF NEW.valid_until IS NOT DISTINCT FROM OLD.valid_until THEN
                RETURN NULL;
            END IF;
        ELSIF NEW.valid_until = NEW.valid_from THEN
            RETURN NULL;
        END IF;
        affected_family := NEW.policy_family;
    END IF;

    -- Lifecycle commands already hold this fence before reading or writing
    -- rows. An alternate SQL writer may already hold a row lock here, so
    -- never wait to acquire the family fence out of order.
    IF NOT pg_catalog.pg_try_advisory_xact_lock(pg_catalog.hashtextextended('bnpl' || '.policy:' || affected_family, 0)) THEN
        RAISE EXCEPTION 'managed policy family is busy; acquire family fence before retry' USING ERRCODE = '55P03';
    END IF;
    INSERT INTO bnpl.policy_family_revisions AS revisions (family, revision)
    VALUES (affected_family, 1)
    ON CONFLICT (family) DO UPDATE SET revision = revisions.revision + 1;
    RETURN NULL;
END;
$body$;
REVOKE ALL ON FUNCTION bnpl.bump_managed_policy_assignment_revision() FROM PUBLIC;

DROP TRIGGER IF EXISTS bump_managed_policy_assignment_revision ON policy_assignments;
CREATE TRIGGER bump_managed_policy_assignment_revision
AFTER INSERT OR UPDATE OR DELETE ON policy_assignments
FOR EACH ROW EXECUTE FUNCTION bnpl.bump_managed_policy_assignment_revision();


-- Durable evidence for operational/bulk assignment imports. Each import item
-- is independent. The original source file and row number provide the audit
-- cross-reference.
CREATE TABLE IF NOT EXISTS policy_assignment_imports (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    import_type text NOT NULL,
    source_file text NOT NULL,
    status text NOT NULL,
    total_count integer NOT NULL,
    success_count integer NOT NULL DEFAULT 0,
    failure_count integer NOT NULL DEFAULT 0,
    created_by text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz NULL,
    CONSTRAINT chk_policy_assignment_imports_status CHECK (
        status IN ('processing', 'completed', 'completed_with_failures')
    ),
    CONSTRAINT chk_policy_assignment_imports_counts CHECK (
        total_count >= 0 AND success_count >= 0 AND failure_count >= 0
    ),
    CONSTRAINT chk_policy_assignment_imports_text_lengths CHECK (
        char_length(import_type) BETWEEN 1 AND 128
        AND char_length(source_file) BETWEEN 1 AND 1024
        AND char_length(created_by) BETWEEN 1 AND 256
    )
);

CREATE TABLE IF NOT EXISTS policy_assignment_import_items (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    import_id uuid NOT NULL REFERENCES policy_assignment_imports (id) ON DELETE RESTRICT,
    row_number integer NOT NULL,
    -- Subject identifier for the imported row (NULL when invalid or unavailable).
    subject_id text NULL,
    -- Optional mobile fingerprint for the imported row.
    mobile_hash text NULL,
    status text NOT NULL,
    error_code text NULL,
    error_message text NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT uq_policy_assignment_import_items_row UNIQUE (import_id, row_number),
    CONSTRAINT chk_policy_assignment_import_items_row_number CHECK (row_number > 0),
    CONSTRAINT chk_policy_assignment_import_items_status CHECK (status IN ('pending', 'succeeded', 'failed')),
    CONSTRAINT chk_policy_assignment_import_items_text_lengths CHECK (
        (subject_id IS NULL OR char_length(subject_id) BETWEEN 1 AND 256)
        AND (mobile_hash IS NULL OR char_length(mobile_hash) BETWEEN 1 AND 256)
        AND (error_code IS NULL OR char_length(error_code) <= 256)
        AND (error_message IS NULL OR char_length(error_message) <= 4096)
    )
);

CREATE INDEX IF NOT EXISTS idx_policy_assignment_import_items_import_status ON policy_assignment_import_items (
    import_id, status, row_number
);

-- Registered credit kinds. Every credit_kind column references this table, so a
-- new kind needs a reviewed migration row plus application registration
-- (model.RegisterCreditKind). `enabled` is financial activation: a kind that
-- requires an evaluator version must only be enabled once its Checkout Policy
-- evaluator is registered in code.
CREATE TABLE credit_kinds (
    code text PRIMARY KEY CHECK (code ~ '^[a-z][a-z0-9_]{0,63}$'),
    display_name text NOT NULL CHECK (char_length(btrim(display_name)) BETWEEN 1 AND 128),
    enabled boolean NOT NULL,
    requires_evaluator_version boolean NOT NULL
);
INSERT INTO credit_kinds (code, display_name, enabled, requires_evaluator_version)
VALUES ('pay_in_installments', 'Pay in installments', TRUE, TRUE),
('pay_next_month', 'Pay next month', TRUE, TRUE);

-- Financing Plans are repayment arrangements (installment count, initial
-- payment, schedule) with an identity independent from Policy Maker policies.
-- Policy Maker decides who may use a plan; the plan decides what the
-- repayment arrangement is. `current_version` selects the activated published
-- version and is 0 until the first activation.
CREATE TABLE financing_plans (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    code text NOT NULL CHECK (code ~ '^[a-z][a-z0-9_]{0,63}$'),
    name text NOT NULL CHECK (char_length(btrim(name)) BETWEEN 1 AND 200),
    credit_kind text NOT NULL REFERENCES credit_kinds (code),
    status text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'active', 'retired')),
    current_version integer NOT NULL DEFAULT 0 CHECK (current_version >= 0),
    catalog_visible boolean NOT NULL DEFAULT true,
    catalog_requestable boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT chk_financing_plans_catalog CHECK (NOT catalog_requestable OR catalog_visible),
    CONSTRAINT uq_financing_plans_code UNIQUE (code),
    CONSTRAINT chk_financing_plans_active_version CHECK (status <> 'active' OR current_version > 0)
);

-- A version is created as a draft and becomes immutable when published. Terms
-- never change after insert; only the one-time publication transition is
-- allowed (see guard_financing_plan_version_update).
CREATE TABLE financing_plan_versions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    plan_id uuid NOT NULL REFERENCES financing_plans (id),
    version integer NOT NULL CHECK (version > 0),
    installment_count integer NOT NULL CHECK (installment_count BETWEEN 1 AND 12),
    initial_payment_required boolean NOT NULL,
    schedule jsonb NOT NULL CHECK (jsonb_typeof(schedule) = 'object'),
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL,
    published_at timestamptz NULL,
    published_by uuid NULL,
    CONSTRAINT uq_financing_plan_versions_plan_version UNIQUE (plan_id, version),
    -- Composite parent key so frozen snapshots cannot pair a version with another plan.
    CONSTRAINT uq_financing_plan_versions_id_plan UNIQUE (id, plan_id),
    CONSTRAINT chk_financing_plan_versions_publication CHECK ((published_at IS NULL) = (published_by IS NULL))
);

CREATE OR REPLACE FUNCTION bnpl.guard_financing_plan_version_update() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF OLD.published_at IS NOT NULL OR NEW.published_at IS NULL OR NEW.published_by IS NULL
        OR NEW.id IS DISTINCT FROM OLD.id OR NEW.plan_id IS DISTINCT FROM OLD.plan_id
        OR NEW.version IS DISTINCT FROM OLD.version
        OR NEW.installment_count IS DISTINCT FROM OLD.installment_count
        OR NEW.initial_payment_required IS DISTINCT FROM OLD.initial_payment_required
        OR NEW.schedule IS DISTINCT FROM OLD.schedule
        OR NEW.created_by IS DISTINCT FROM OLD.created_by
        OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'immutable financing plan version' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$body$;
DROP TRIGGER IF EXISTS guard_financing_plan_version_update ON financing_plan_versions;
CREATE TRIGGER guard_financing_plan_version_update BEFORE UPDATE ON financing_plan_versions
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_financing_plan_version_update();

-- Credit allocation configuration is independent of verified customer profiles.
-- A shared lock fences grants against administrative changes; grants do not
-- acquire an exclusive global lock and can run concurrently for different owners.
CREATE TABLE credit_allocation_control (
    id integer PRIMARY KEY CHECK (id = 1),
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0)
);
INSERT INTO credit_allocation_control (id) VALUES (1);

CREATE TABLE credit_groups (
    code text PRIMARY KEY CHECK (code ~ '^[a-z][a-z0-9_]{0,63}$'),
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 128),
    enabled boolean NOT NULL,
    updated_by text NOT NULL,
    updated_at timestamptz NOT NULL
);

-- Imported identity pairs are not authoritative until compared with CRS.
CREATE TABLE credit_eligibility_entries (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    national_code text NOT NULL UNIQUE CHECK (national_code ~ '^[0-9]{10}$'),
    credit_owner_id uuid UNIQUE,
    created_by text NOT NULL,
    created_at timestamptz NOT NULL,
    FOREIGN KEY (credit_owner_id, national_code) REFERENCES credit_owners (id, national_code)
);
-- Append-only membership history. The latest revision is the single current
-- membership; a NULL group ends membership without deleting history.
CREATE TABLE credit_group_memberships (
    eligibility_id uuid NOT NULL REFERENCES credit_eligibility_entries (id),
    version bigint NOT NULL CHECK (version > 0),
    group_code text REFERENCES credit_groups (code),
    created_by text NOT NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (eligibility_id, version)
);

-- Rules are immutable revisions; a request retains the exact rule ID used.
-- 'inherit' removes an override; 'disabled' defers; 'deny' rejects explicitly.
CREATE TABLE credit_allocation_rules (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    scope text NOT NULL,
    group_code text REFERENCES credit_groups (code),
    eligibility_id uuid REFERENCES credit_eligibility_entries (id),
    credit_kind text NOT NULL REFERENCES credit_kinds (code),
    currency text NOT NULL CHECK (currency = 'IRR'),
    strategy text NOT NULL CHECK (strategy IN ('disabled', 'fixed_limit', 'risk_based', 'deny', 'inherit')),
    fixed_amount_minor bigint NOT NULL DEFAULT 0,
    version bigint NOT NULL CHECK (version > 0),
    created_by text NOT NULL,
    created_at timestamptz NOT NULL,
    CHECK (
        (scope = 'default' AND group_code IS NULL AND eligibility_id IS NULL AND strategy IN ('disabled', 'risk_based'))
        OR (scope = 'group' AND group_code IS NOT NULL AND eligibility_id IS NULL)
        OR (scope = 'individual' AND group_code IS NULL AND eligibility_id IS NOT NULL)
    ),
    CHECK (
        (strategy = 'fixed_limit' AND fixed_amount_minor > 0) OR (strategy <> 'fixed_limit' AND fixed_amount_minor = 0)
    )
);
CREATE UNIQUE INDEX uq_credit_allocation_default_version ON credit_allocation_rules (
    credit_kind, currency, version
) WHERE scope
= 'default';
CREATE UNIQUE INDEX uq_credit_allocation_group_version ON credit_allocation_rules (
    group_code, credit_kind, currency, version
) WHERE scope
= 'group';
CREATE UNIQUE INDEX uq_credit_allocation_individual_version ON credit_allocation_rules (
    eligibility_id, credit_kind, currency, version
) WHERE scope
= 'individual';

-- Initially only explicitly configured persons/groups may receive credit.
INSERT INTO credit_allocation_rules (scope, credit_kind, currency, strategy, version, created_by, created_at)
VALUES ('default', 'pay_in_installments', 'IRR', 'disabled', 1, 'bnpl', now()),
('default', 'pay_next_month', 'IRR', 'disabled', 1, 'bnpl', now());

CREATE TABLE credit_requests (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    credit_owner_id uuid NOT NULL REFERENCES credit_owners (id),
    credit_scope text NOT NULL CHECK (credit_scope IN ('personal', 'organizational')),
    scope_generation bigint NOT NULL CHECK (scope_generation > 0),
    membership_id uuid,
    customer_id uuid NOT NULL,
    external_customer_id uuid NOT NULL,
    national_code text NOT NULL CHECK (national_code ~ '^[0-9]{10}$'),
    credit_kind text NOT NULL REFERENCES credit_kinds (code),
    currency text NOT NULL CHECK (currency = 'IRR'),
    status text NOT NULL CHECK (status IN ('pending', 'processing', 'approved', 'rejected', 'canceled')),
    reason_code text NOT NULL DEFAULT '',
    decision_id uuid REFERENCES decisions (id),
    allocation_rule_id uuid REFERENCES credit_allocation_rules (id),
    -- NULL means dormant until eligibility or public assessment becomes available.
    queue_source text CHECK (queue_source IN ('new_request', 'eligibility', 'public')),
    next_attempt_at timestamptz,
    attempt_count integer NOT NULL DEFAULT 0 CHECK (attempt_count BETWEEN 0 AND 1000000),
    lease_token uuid,
    lease_until timestamptz,
    requested_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    completed_at timestamptz,
    FOREIGN KEY (membership_id, credit_owner_id) REFERENCES business_partner_memberships (id, credit_owner_id),
    CHECK ((credit_scope = 'organizational') = (membership_id IS NOT NULL)),
    FOREIGN KEY (credit_owner_id, national_code) REFERENCES credit_owners (id, national_code),
    FOREIGN KEY (customer_id, credit_owner_id) REFERENCES customer_profiles (id, credit_owner_id),
    FOREIGN KEY (customer_id, external_customer_id) REFERENCES customer_profiles (id, external_customer_id),
    CHECK ((status = 'processing') = (lease_token IS NOT NULL AND lease_until IS NOT NULL)),
    CHECK ((queue_source IS NULL) = (next_attempt_at IS NULL)),
    CHECK ((status IN ('approved', 'rejected', 'canceled')) = (completed_at IS NOT NULL)),
    CHECK (completed_at IS NULL OR queue_source IS NULL),
    CHECK (status <> 'approved' OR decision_id IS NOT NULL)
);
CREATE UNIQUE INDEX uq_credit_requests_open ON credit_requests (
    credit_owner_id, currency, credit_kind
) WHERE status IN ('pending', 'processing');
CREATE INDEX idx_credit_requests_customer ON credit_requests (customer_id, credit_kind, requested_at DESC, id DESC);
CREATE INDEX idx_credit_requests_due ON credit_requests (next_attempt_at, id) WHERE queue_source IS NOT NULL;
-- Recover interrupted identity-only checks without scanning ordinary dormant requests.
CREATE INDEX idx_credit_requests_processing_lease ON credit_requests (lease_until, id) WHERE status = 'processing';
CREATE INDEX idx_credit_requests_pending ON credit_requests (credit_kind, requested_at, id) WHERE status = 'pending';


-- Every request belongs to exactly one scope generation. Production commands
-- take the owner fence before locking the request. Re-check the binding for a
-- new request, worker claim, and grant even if a future adapter writes directly.
CREATE OR REPLACE FUNCTION bnpl.guard_credit_request_scope() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
DECLARE
    generation bigint;
    scope text;
    membership uuid;
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF (OLD.credit_owner_id, OLD.credit_scope, OLD.scope_generation, OLD.membership_id) IS DISTINCT FROM
           (NEW.credit_owner_id, NEW.credit_scope, NEW.scope_generation, NEW.membership_id) THEN
            RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'credit_request_scope_immutable',
                MESSAGE = 'Credit request funding scope cannot change';
        END IF;
        IF OLD.status IN ('approved', 'rejected', 'canceled') THEN
            RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'credit_request_terminal',
                MESSAGE = 'Terminal credit request cannot change';
        END IF;
        -- A retry or scope invalidation does not authorize new credit.
        IF NEW.status NOT IN ('processing', 'approved') THEN
            RETURN NEW;
        END IF;
    END IF;
    IF TG_OP = 'INSERT' AND NEW.status <> 'pending' THEN
        RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'credit_request_initial_status',
            MESSAGE = 'Credit requests must start pending';
    END IF;
    SELECT scope_generation, coalesce(credit_scope, 'personal'),
           CASE WHEN credit_scope = 'organizational' THEN open_membership_id END
      INTO generation, scope, membership
      FROM credit_owners WHERE id = NEW.credit_owner_id
      FOR UPDATE;
    IF NOT FOUND OR (NEW.scope_generation, NEW.credit_scope, NEW.membership_id)
                      IS DISTINCT FROM (generation, scope, membership) THEN
        RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'credit_request_scope_current',
            MESSAGE = 'Credit request funding scope generation is no longer current';
    END IF;
    RETURN NEW;
END
$body$;

CREATE TRIGGER credit_requests_enforce_scope
BEFORE INSERT OR UPDATE ON credit_requests FOR EACH ROW
EXECUTE FUNCTION bnpl.guard_credit_request_scope();

CREATE OR REPLACE FUNCTION bnpl.cancel_superseded_credit_requests() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF OLD.scope_generation IS NOT DISTINCT FROM NEW.scope_generation THEN
        RETURN NEW;
    END IF;
    UPDATE credit_requests
       SET status = 'canceled', reason_code = 'CREDIT_REQUEST_SUPERSEDED',
           queue_source = NULL, next_attempt_at = NULL, lease_token = NULL, lease_until = NULL,
           updated_at = greatest(statement_timestamp(), updated_at),
           completed_at = greatest(statement_timestamp(), updated_at)
     WHERE credit_owner_id = NEW.id
       AND scope_generation <> NEW.scope_generation
       AND status IN ('pending', 'processing');
    RETURN NEW;
END
$body$;

-- No lock inversion: the owner row is already held, then open requests lock.
CREATE TRIGGER credit_owners_cancel_superseded_requests
AFTER UPDATE ON credit_owners FOR EACH ROW
EXECUTE FUNCTION bnpl.cancel_superseded_credit_requests();


-- -----------------------------------------------------------------------------
-- Merchant Profiles
-- -----------------------------------------------------------------------------
-- Merchant BNPL participation configuration.
--
-- Defines whether and how a merchant offers BNPL, including funding and
-- settlement arrangements, exposure limits, and supported currencies. Composite
-- and list-valued fields are stored as jsonb to match the domain model exactly.
-- Independent version floors survive a missing BNPL account and failed synchronization.
CREATE TABLE IF NOT EXISTS merchant_reference_versions (
    aggregate_kind text NOT NULL,
    aggregate_id uuid NOT NULL,
    merchant_id uuid NOT NULL,
    participation_request_id uuid,
    version bigint NOT NULL,
    event_version bigint NOT NULL DEFAULT 0,
    event_fingerprint text NOT NULL DEFAULT '',
    reference_version bigint NOT NULL DEFAULT 0,
    reference_fingerprint text NOT NULL DEFAULT '',
    PRIMARY KEY (aggregate_kind, aggregate_id),
    CHECK (aggregate_kind IN ('merchant', 'outlet', 'participation')),
    CHECK (aggregate_kind = 'outlet' OR aggregate_id = merchant_id),
    CHECK (aggregate_kind = 'participation' OR participation_request_id IS NULL),
    CHECK (version >= 0 AND (version > 0 OR event_version > 0 OR aggregate_kind = 'participation')),
    CHECK (event_version >= 0),
    CHECK ((event_version = 0) = (event_fingerprint = '')),
    CHECK (reference_version BETWEEN 0 AND version),
    CHECK ((reference_version = 0) = (reference_fingerprint = ''))
);

CREATE TABLE IF NOT EXISTS merchant_profiles (
    -- Unique profile identifier assigned by the database.
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Commercial identity owned by Merchant Service.
    external_merchant_id uuid NOT NULL UNIQUE,
    -- Optional merchant subject owned by Identity Service, never inferred from an actor.
    external_subject_id uuid CHECK (external_subject_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    -- BNPL-owned read-only projection for Hosted Checkout/OTP (seeded from trade_name).
    display_name text NOT NULL,
    -- Current lifecycle state of the merchant's BNPL participation.
    status text NOT NULL,
    -- Merchant-owned commercial status projected from Merchant Reference (empty = not yet projected); never derives or overwrites status.
    commercial_status text NOT NULL DEFAULT '',
    -- Funding arrangements available to this merchant.
    funding_models jsonb NOT NULL DEFAULT '[]'::jsonb,
    -- Settlement arrangements available to this merchant.
    settlement_models jsonb NOT NULL DEFAULT '[]'::jsonb,
    -- Currencies this merchant may transact in.
    currencies jsonb NOT NULL DEFAULT '[]'::jsonb,
    -- Credit risk classification used to bound BNPL exposure.
    risk_tier text NOT NULL,
    -- Maximum BNPL transaction amount in the smallest currency unit.
    max_amount_minor bigint NOT NULL DEFAULT 0,
    -- Currency of the maximum BNPL transaction amount.
    currency text NOT NULL DEFAULT '',
    -- Maximum installment tenure, in months.
    max_tenure_months integer NOT NULL,
    -- Immutable checker decision for the initial BNPL commercial terms; never synthesized for seed data.
    commercial_terms_approval_id uuid REFERENCES decisions (id),
    -- Regulatory jurisdiction governing this merchant's BNPL activity.
    jurisdiction text NOT NULL,
    -- Merchant Reference aggregate_version last applied to this projection (0 = unset).
    aggregate_version bigint NOT NULL DEFAULT 0,
    -- Durable scheduling for independent outlet reconciliation.
    reference_sync_after timestamptz NOT NULL DEFAULT now(),
    -- Creation and update timestamps.
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT uq_merchant_profiles_id_external UNIQUE (id, external_merchant_id),
    CONSTRAINT chk_merchant_profiles_status CHECK (
        status IN ('pending_review', 'active', 'deactivated', 'suspended', 'terminated')
    ),
    CONSTRAINT chk_merchant_profiles_commercial_status CHECK (
        commercial_status IN ('', 'ACTIVE', 'INACTIVE', 'SUSPENDED', 'CLOSED')
    ),
    CONSTRAINT chk_merchant_profiles_risk_tier CHECK (risk_tier IN ('low', 'medium', 'high')),
    CONSTRAINT chk_merchant_profiles_max_tenure_months CHECK (max_tenure_months >= 0),
    CONSTRAINT chk_merchant_profiles_max_amount_minor CHECK (max_amount_minor >= 0),
    CONSTRAINT chk_merchant_profiles_jurisdiction CHECK (jurisdiction IN ('IR')),
    CONSTRAINT chk_merchant_profiles_currencies CHECK (
        jsonb_typeof(currencies) = 'array' AND currencies <@ '["IRR", "EUR", "USD"]'::jsonb
    ),
    CONSTRAINT chk_merchant_profiles_currency CHECK (currency = '' OR currency IN ('IRR', 'EUR', 'USD')),
    CONSTRAINT chk_merchant_profiles_aggregate_version CHECK (aggregate_version >= 0)
);

-- Initial trusted channel binding of a BNPL acceptance point. This slice has
-- no active state or runtime update privilege; activation is a separate gate.
CREATE TABLE merchant_acceptance_points (
    id uuid PRIMARY KEY CHECK (id <> '00000000-0000-0000-0000-000000000000'::uuid),
    merchant_profile_id uuid NOT NULL,
    external_merchant_id uuid NOT NULL CHECK (external_merchant_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    external_sales_channel_id text NOT NULL CHECK (external_sales_channel_id <> ''),
    sales_channel_kind text NOT NULL CHECK (sales_channel_kind IN ('website', 'social_media')),
    sales_channel_status text NOT NULL CHECK (sales_channel_status = 'active'),
    reference_version text NOT NULL CHECK (reference_version <> ''),
    destination_revision text NOT NULL CHECK (destination_revision <> ''),
    observed_at timestamptz NOT NULL CHECK (
        isfinite(observed_at) AND observed_at > TIMESTAMPTZ '0001-01-01 00:00:00+00'
    ),
    status text NOT NULL DEFAULT 'pending_readiness' CHECK (status = 'pending_readiness'),
    CONSTRAINT fk_acceptance_points_merchant_owner FOREIGN KEY (merchant_profile_id, external_merchant_id)
    REFERENCES merchant_profiles (id, external_merchant_id),
    CONSTRAINT uq_acceptance_points_id_profile UNIQUE (id, merchant_profile_id),
    CONSTRAINT uq_acceptance_points_merchant_binding UNIQUE (id, merchant_profile_id, external_merchant_id),
    CONSTRAINT uq_acceptance_points_channel_destination UNIQUE (
        merchant_profile_id, external_sales_channel_id, destination_revision
    )
);

-- Append-only participation history is separate from Merchant's observation.
-- A predecessor FK and unique revision serialize competing transitions.
CREATE TABLE merchant_acceptance_point_lifecycle (
    acceptance_point_id uuid NOT NULL,
    merchant_profile_id uuid NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    predecessor_revision bigint GENERATED ALWAYS AS
    (CASE
        WHEN revision > 1 THEN revision - 1
    END) STORED,
    from_status text NOT NULL,
    to_status text NOT NULL,
    actor_subject_id uuid NOT NULL CHECK (actor_subject_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    actor_type text NOT NULL CHECK (actor_type IN ('system', 'admin', 'merchant')),
    actor_tenant_id uuid NOT NULL CHECK (actor_tenant_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    actor_context_id uuid NOT NULL CHECK (actor_context_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    decision_id uuid NOT NULL UNIQUE REFERENCES decisions (id),
    reason_code text NOT NULL CHECK (
        reason_code IN ('POINT_ACTIVATED', 'POINT_SUSPENDED', 'POINT_RESUMED', 'POINT_TERMINATED')
    ),
    public_reason text NOT NULL CHECK (char_length(public_reason) <= 500),
    internal_note text NOT NULL CHECK (
        char_length(internal_note) <= 500 AND (actor_type = 'admin' OR internal_note = '')
    ),
    CONSTRAINT chk_point_lifecycle_actor_reason CHECK (
        (to_status = 'active' AND actor_type = 'system' AND reason_code = 'POINT_ACTIVATED')
        OR (
            to_status = 'suspended'
            AND actor_type IN ('admin', 'merchant')
            AND reason_code = 'POINT_SUSPENDED'
            AND btrim(public_reason) <> ''
        )
        OR (
            to_status = 'pending_readiness'
            AND actor_type IN ('admin', 'merchant')
            AND reason_code = 'POINT_RESUMED'
            AND btrim(public_reason) <> ''
        )
        OR (
            to_status = 'terminated'
            AND actor_type IN ('admin', 'merchant')
            AND reason_code = 'POINT_TERMINATED'
            AND btrim(public_reason) <> ''
        )
    ),
    command_id uuid NOT NULL CHECK (command_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    occurred_at timestamptz NOT NULL CHECK (
        isfinite(occurred_at) AND occurred_at > TIMESTAMPTZ '0001-01-01 00:00:00+00'
    ),
    -- Immutable exact evidence is present only on a successful activation event.
    activation_evidence jsonb,
    CONSTRAINT pk_acceptance_point_lifecycle PRIMARY KEY (acceptance_point_id, revision),
    CONSTRAINT uq_acceptance_point_lifecycle_command UNIQUE (command_id),
    CONSTRAINT uq_acceptance_point_lifecycle_predecessor UNIQUE (acceptance_point_id, revision, to_status),
    CONSTRAINT fk_acceptance_point_lifecycle_owner FOREIGN KEY (acceptance_point_id, merchant_profile_id)
    REFERENCES merchant_acceptance_points (id, merchant_profile_id),
    CONSTRAINT fk_acceptance_point_lifecycle_predecessor
    FOREIGN KEY (acceptance_point_id, predecessor_revision, from_status)
    REFERENCES merchant_acceptance_point_lifecycle (acceptance_point_id, revision, to_status),
    CONSTRAINT chk_acceptance_point_lifecycle_initial CHECK (revision <> 1 OR from_status = 'pending_readiness'),
    CONSTRAINT chk_acceptance_point_lifecycle_transition CHECK (
        (
            from_status = 'pending_readiness' AND to_status = 'active'
            AND jsonb_typeof(activation_evidence) IS NOT DISTINCT FROM 'object'
        )
        OR (activation_evidence IS NULL AND (
            (from_status IN ('pending_readiness', 'active') AND to_status IN ('suspended', 'terminated'))
            OR (from_status = 'suspended' AND to_status IN ('pending_readiness', 'terminated'))
        ))
    )
);

-- Administrative suspension is scoped to the authoritative Merchant channel,
-- not to one destination revision or the browser's draft/Point identifier.
CREATE TABLE merchant_point_channel_suspensions (
    decision_id uuid PRIMARY KEY REFERENCES decisions (id),
    acceptance_point_id uuid NOT NULL,
    merchant_profile_id uuid NOT NULL,
    external_merchant_id uuid NOT NULL,
    external_sales_channel_id text NOT NULL CHECK (external_sales_channel_id <> ''),
    point_revision bigint NOT NULL CHECK (point_revision > 0),
    generation bigint NOT NULL CHECK (generation > 0),
    actor_subject_id uuid NOT NULL CHECK (actor_subject_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    actor_tenant_id uuid NOT NULL CHECK (actor_tenant_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    actor_context_id uuid NOT NULL CHECK (actor_context_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    public_reason text NOT NULL CHECK (char_length(public_reason) BETWEEN 1 AND 500 AND btrim(public_reason) <> ''),
    internal_note text NOT NULL CHECK (char_length(internal_note) <= 500),
    created_at timestamptz NOT NULL,
    released_decision_id uuid UNIQUE REFERENCES decisions (id),
    released_at timestamptz,
    FOREIGN KEY (acceptance_point_id, merchant_profile_id, external_merchant_id)
    REFERENCES merchant_acceptance_points (id, merchant_profile_id, external_merchant_id),
    FOREIGN KEY (acceptance_point_id, point_revision)
    REFERENCES merchant_acceptance_point_lifecycle (acceptance_point_id, revision),
    CHECK (
        (released_decision_id IS NULL AND released_at IS NULL)
        OR (released_decision_id IS NOT NULL AND released_at >= created_at)
    )
);
CREATE UNIQUE INDEX uq_point_channel_suspension_generation
ON merchant_point_channel_suspensions (external_merchant_id, external_sales_channel_id, generation);
CREATE UNIQUE INDEX uq_open_point_channel_suspension
ON merchant_point_channel_suspensions (external_merchant_id, external_sales_channel_id)
WHERE released_decision_id IS NULL;

-- A denied review never reopens its immutable historical outcome. A new
-- request must reference the same still-open suspension generation.
CREATE TABLE merchant_point_suspension_reviews (
    id uuid PRIMARY KEY CHECK (id <> '00000000-0000-0000-0000-000000000000'::uuid),
    suspension_decision_id uuid NOT NULL REFERENCES merchant_point_channel_suspensions (decision_id),
    requester_subject_id uuid NOT NULL CHECK (requester_subject_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    requester_tenant_id uuid NOT NULL CHECK (requester_tenant_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    requester_context_id uuid NOT NULL CHECK (requester_context_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    explanation text NOT NULL CHECK (char_length(explanation) BETWEEN 1 AND 500 AND btrim(explanation) <> ''),
    requested_at timestamptz NOT NULL,
    resolution_decision_id uuid UNIQUE REFERENCES decisions (id),
    resolution text CHECK (resolution IN ('approved', 'rejected')),
    reviewer_subject_id uuid,
    reviewer_tenant_id uuid,
    reviewer_context_id uuid,
    public_reason text,
    internal_note text,
    resolved_at timestamptz,
    CONSTRAINT chk_point_suspension_review_resolution CHECK (
        (
            resolution IS NULL AND resolution_decision_id IS NULL AND reviewer_subject_id IS NULL
            AND reviewer_tenant_id IS NULL AND reviewer_context_id IS NULL
            AND public_reason IS NULL AND internal_note IS NULL AND resolved_at IS NULL
        )
        OR (
            resolution IS NOT NULL AND resolution_decision_id IS NOT NULL AND reviewer_subject_id IS NOT NULL
            AND reviewer_tenant_id IS NOT NULL AND reviewer_context_id IS NOT NULL
            AND public_reason IS NOT NULL AND char_length(public_reason) BETWEEN 1 AND 500
            AND btrim(public_reason) <> '' AND internal_note IS NOT NULL AND char_length(internal_note) <= 500
            AND resolved_at IS NOT NULL AND resolved_at >= requested_at
        )
    )
);
CREATE UNIQUE INDEX uq_open_point_suspension_review ON merchant_point_suspension_reviews (suspension_decision_id)
WHERE resolution_decision_id IS NULL;
CREATE INDEX idx_point_suspension_review_history
ON merchant_point_suspension_reviews (suspension_decision_id, requested_at DESC, id DESC);
CREATE INDEX idx_point_suspension_review_queue ON merchant_point_suspension_reviews (requested_at DESC, id DESC);

CREATE OR REPLACE FUNCTION bnpl.merchant_point_channel_held(owner_id uuid, channel_id text) RETURNS boolean
LANGUAGE sql STABLE SET search_path = pg_catalog, bnpl AS $body$
    SELECT EXISTS (
        SELECT 1 FROM bnpl.merchant_point_channel_suspensions s
        WHERE s.external_merchant_id = owner_id AND s.external_sales_channel_id = channel_id
          AND s.released_decision_id IS NULL
    )
$body$;

-- Every administrative hold changes the channel's security generation.
-- A release does not restore a previous activation or its published links.
CREATE OR REPLACE FUNCTION bnpl.merchant_point_channel_generation(owner_id uuid, channel_id text) RETURNS bigint
LANGUAGE sql STABLE SET search_path = pg_catalog, bnpl AS $body$
    SELECT COALESCE((
        SELECT s.generation FROM bnpl.merchant_point_channel_suspensions s
        WHERE s.external_merchant_id = owner_id AND s.external_sales_channel_id = channel_id
        ORDER BY s.generation DESC LIMIT 1
    ), 0)
$body$;

CREATE OR REPLACE FUNCTION bnpl.guard_point_channel_binding() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    PERFORM 1 FROM bnpl.merchant_profiles WHERE id = NEW.merchant_profile_id FOR NO KEY UPDATE;
    IF bnpl.merchant_point_channel_held(NEW.external_merchant_id, NEW.external_sales_channel_id) THEN
        RAISE EXCEPTION 'administrative channel suspension prevents a new Point'
            USING ERRCODE = '23514', CONSTRAINT = 'guard_point_channel_binding';
    END IF;
    RETURN NEW;
END;
$body$;
CREATE TRIGGER guard_point_channel_binding BEFORE INSERT ON merchant_acceptance_points
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_point_channel_binding();

CREATE OR REPLACE FUNCTION bnpl.guard_point_channel_suspension() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'point suspension history is immutable' USING ERRCODE = '23514';
    END IF;
    PERFORM 1 FROM bnpl.merchant_profiles WHERE id = NEW.merchant_profile_id FOR NO KEY UPDATE;
    IF TG_OP = 'INSERT' THEN
        NEW.generation := bnpl.merchant_point_channel_generation(NEW.external_merchant_id, NEW.external_sales_channel_id) + 1;
        IF NEW.released_decision_id IS NOT NULL OR NEW.released_at IS NOT NULL OR NOT EXISTS (
            SELECT 1 FROM bnpl.merchant_acceptance_points p
            JOIN LATERAL (
                SELECT e.revision,e.to_status FROM bnpl.merchant_acceptance_point_lifecycle e
                WHERE e.acceptance_point_id = p.id ORDER BY e.revision DESC LIMIT 1
            ) latest ON true
            JOIN bnpl.decisions d ON d.id = NEW.decision_id
            WHERE p.id = NEW.acceptance_point_id AND p.merchant_profile_id = NEW.merchant_profile_id
              AND p.external_merchant_id = NEW.external_merchant_id AND p.external_sales_channel_id = NEW.external_sales_channel_id
              AND latest.revision = NEW.point_revision AND latest.to_status = 'suspended'
              AND EXISTS (SELECT 1 FROM bnpl.merchant_acceptance_point_lifecycle h WHERE h.acceptance_point_id=p.id AND h.to_status='active')
              AND d.target_type = 'merchant_acceptance_point' AND d.target_id = p.id
              AND d.type = 'restriction' AND d.outcome = 'restricted' AND d.actor_type = 'admin'
              AND d.actor_id = NEW.actor_subject_id AND d.decided_at = NEW.created_at
              AND d.policy_id = 'merchant-acceptance-point-lifecycle' AND d.policy_version = '1'
              AND d.reason_codes = ARRAY['POINT_SUSPENDED']
        ) THEN
            RAISE EXCEPTION 'channel suspension requires exact Point and admin Decision'
                USING ERRCODE = '23514', CONSTRAINT = 'guard_point_channel_suspension';
        END IF;
    ELSE
        IF OLD.released_decision_id IS NOT NULL OR NEW.released_decision_id IS NULL
            OR (to_jsonb(NEW) - ARRAY['released_decision_id', 'released_at']) IS DISTINCT FROM
                (to_jsonb(OLD) - ARRAY['released_decision_id', 'released_at'])
            OR NOT EXISTS (
                SELECT 1 FROM bnpl.merchant_point_suspension_reviews r
                WHERE r.suspension_decision_id = OLD.decision_id AND r.resolution = 'approved'
                  AND r.resolution_decision_id = NEW.released_decision_id AND r.resolved_at = NEW.released_at
            ) THEN
            RAISE EXCEPTION 'channel suspension release requires its approved review'
                USING ERRCODE = '23514', CONSTRAINT = 'guard_point_channel_suspension';
        END IF;
    END IF;
    RETURN NEW;
END;
$body$;
CREATE TRIGGER guard_point_channel_suspension BEFORE INSERT OR UPDATE OR DELETE ON merchant_point_channel_suspensions
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_point_channel_suspension();

CREATE OR REPLACE FUNCTION bnpl.guard_point_suspension_review() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
DECLARE
    hold bnpl.merchant_point_channel_suspensions%ROWTYPE;
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'point suspension review history is immutable' USING ERRCODE = '23514';
    END IF;
    SELECT * INTO hold FROM bnpl.merchant_point_channel_suspensions s
    WHERE s.decision_id = NEW.suspension_decision_id;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'review requires an existing suspension' USING ERRCODE = '23514';
    END IF;
    PERFORM 1 FROM bnpl.merchant_profiles WHERE id = hold.merchant_profile_id FOR NO KEY UPDATE;
    SELECT * INTO hold FROM bnpl.merchant_point_channel_suspensions s
    WHERE s.decision_id = NEW.suspension_decision_id AND s.released_decision_id IS NULL FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'review requires the exact open suspension' USING ERRCODE = '23514';
    END IF;
    IF TG_OP = 'INSERT' THEN
        IF NEW.resolution_decision_id IS NOT NULL OR NEW.requested_at < hold.created_at THEN
            RAISE EXCEPTION 'review must start as an open request' USING ERRCODE = '23514';
        END IF;
    ELSE
        IF OLD.resolution_decision_id IS NOT NULL OR NEW.resolution_decision_id IS NULL
            OR (to_jsonb(NEW) - ARRAY['resolution_decision_id', 'resolution', 'reviewer_subject_id', 'reviewer_tenant_id',
                'reviewer_context_id', 'public_reason', 'internal_note', 'resolved_at']) IS DISTINCT FROM
                (to_jsonb(OLD) - ARRAY['resolution_decision_id', 'resolution', 'reviewer_subject_id', 'reviewer_tenant_id',
                'reviewer_context_id', 'public_reason', 'internal_note', 'resolved_at'])
            OR NOT EXISTS (
                SELECT 1 FROM bnpl.decisions d
                WHERE d.id = NEW.resolution_decision_id AND d.target_type = 'merchant_acceptance_point'
                  AND d.target_id = hold.acceptance_point_id AND d.actor_type = 'admin'
                  AND d.actor_id = NEW.reviewer_subject_id AND d.decided_at = NEW.resolved_at
                  AND d.prior_decision_id = hold.decision_id
                  AND d.policy_id = 'merchant-acceptance-point-lifecycle' AND d.policy_version = '1'
                  AND ((NEW.resolution = 'approved' AND d.type = 'restriction' AND d.outcome = 'unrestricted'
                        AND d.reason_codes = ARRAY['POINT_RESUMED'])
                    OR (NEW.resolution = 'rejected' AND d.type = 'eligibility' AND d.outcome = 'denied'
                        AND d.reason_codes = ARRAY['POINT_RESUMPTION_REJECTED']))
            ) THEN
            RAISE EXCEPTION 'review resolution requires its exact governing Decision'
                USING ERRCODE = '23514', CONSTRAINT = 'guard_point_suspension_review';
        END IF;
    END IF;
    RETURN NEW;
END;
$body$;
CREATE TRIGGER guard_point_suspension_review BEFORE INSERT OR UPDATE OR DELETE ON merchant_point_suspension_reviews
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_point_suspension_review();

-- Accountable BNPL approval of a single published plan version and purchase
-- channel on one Acceptance Point. A Merchant channel observation is not a grant.
CREATE TABLE merchant_point_eligibility_history (
    acceptance_point_id uuid NOT NULL,
    merchant_profile_id uuid NOT NULL,
    financing_plan_version_id uuid NOT NULL,
    financing_plan_id uuid NOT NULL,
    channel text NOT NULL CHECK (channel = 'payment_link'),
    revision bigint NOT NULL CHECK (revision > 0),
    predecessor_revision bigint GENERATED ALWAYS AS
    (CASE
        WHEN revision > 1 THEN revision - 1
    END) STORED,
    status text NOT NULL CHECK (status IN ('approved', 'revoked')),
    source text NOT NULL CHECK (source IN ('administrator', 'governed_selection', 'merchant_withdrawal')),
    predecessor_status text GENERATED ALWAYS AS
    (CASE status
        WHEN 'approved' THEN 'revoked'
        WHEN 'revoked' THEN 'approved'
    END) STORED,
    actor_subject_id uuid NOT NULL CHECK (actor_subject_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    command_id uuid NOT NULL CHECK (command_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    occurred_at timestamptz NOT NULL CHECK (
        isfinite(occurred_at) AND occurred_at > TIMESTAMPTZ '0001-01-01 00:00:00+00'
    ),
    CONSTRAINT pk_point_eligibility_history PRIMARY KEY (
        acceptance_point_id, financing_plan_version_id, channel, revision
    ),
    CONSTRAINT uq_point_eligibility_command UNIQUE (command_id),
    CONSTRAINT uq_point_eligibility_predecessor UNIQUE (
        acceptance_point_id, financing_plan_version_id, channel, revision, status
    ),
    CONSTRAINT fk_point_eligibility_owner FOREIGN KEY (acceptance_point_id, merchant_profile_id)
    REFERENCES merchant_acceptance_points (id, merchant_profile_id),
    CONSTRAINT fk_point_eligibility_plan FOREIGN KEY (financing_plan_version_id, financing_plan_id)
    REFERENCES financing_plan_versions (id, plan_id),
    CONSTRAINT fk_point_eligibility_predecessor
    FOREIGN KEY (acceptance_point_id, financing_plan_version_id, channel, predecessor_revision, predecessor_status)
    REFERENCES merchant_point_eligibility_history (
        acceptance_point_id, financing_plan_version_id, channel, revision, status
    ),
    CONSTRAINT chk_point_eligibility_initial CHECK (revision <> 1 OR status = 'approved'),
    CONSTRAINT chk_point_eligibility_source CHECK (
        source = 'administrator' OR (status = 'approved' AND source = 'governed_selection')
        OR (status = 'revoked' AND source = 'merchant_withdrawal')
    )
);

CREATE OR REPLACE FUNCTION bnpl.guard_merchant_point_eligibility() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF TG_OP <> 'INSERT' THEN
        RAISE EXCEPTION 'point eligibility history is immutable' USING ERRCODE = '23514';
    END IF;
    -- The same profile lock fences approval, revocation and point activation.
    PERFORM 1 FROM merchant_profiles WHERE id = NEW.merchant_profile_id FOR NO KEY UPDATE;
    IF NEW.status = 'approved' OR NEW.source = 'merchant_withdrawal' THEN
        IF (SELECT COALESCE(
                (SELECT e.to_status FROM merchant_acceptance_point_lifecycle e
                 WHERE e.acceptance_point_id = p.id ORDER BY e.revision DESC LIMIT 1),
                p.status)
            FROM merchant_acceptance_points p
            WHERE p.id = NEW.acceptance_point_id AND p.merchant_profile_id = NEW.merchant_profile_id
        ) IN ('pending_readiness', 'active') IS NOT TRUE THEN
            RAISE EXCEPTION 'point eligibility requires a pending or active point of the same merchant'
                USING ERRCODE = '23514', CONSTRAINT = 'point_eligibility_pending_owner';
        END IF;
    END IF;
    IF NEW.status = 'approved' THEN
        IF NOT EXISTS (
            SELECT 1 FROM financing_plans p
            JOIN financing_plan_versions v ON v.plan_id = p.id AND v.version = p.current_version
            WHERE p.id = NEW.financing_plan_id AND v.id = NEW.financing_plan_version_id
              AND p.status = 'active' AND v.published_at IS NOT NULL
            FOR SHARE OF p
        ) THEN
            RAISE EXCEPTION 'point eligibility requires the exact active published plan version'
                USING ERRCODE = '23514', CONSTRAINT = 'point_eligibility_published_version';
        END IF;
    END IF;
    IF NEW.source = 'merchant_withdrawal' AND (
        NOT EXISTS (
            SELECT 1 FROM bnpl.merchant_point_eligibility_history prior
            WHERE prior.acceptance_point_id = NEW.acceptance_point_id
              AND prior.financing_plan_version_id = NEW.financing_plan_version_id
              AND prior.revision = NEW.revision - 1 AND prior.status = 'approved' AND prior.source = 'governed_selection'
        ) OR EXISTS (
            SELECT 1 FROM bnpl.agreements a
            JOIN bnpl.merchant_onboarding_consents consent ON consent.agreement_id = a.id
            WHERE a.acceptance_point_id = NEW.acceptance_point_id AND a.merchant_profile_id = NEW.merchant_profile_id
              AND a.agreement_type = 'acceptance_point_commercial_annex'
              AND a.terms_snapshot #>> '{merchant_terms,0,plan_version_id}' = NEW.financing_plan_version_id::text
              AND a.terms_snapshot->>'point_approval_revision' = (NEW.revision - 1)::text
        )
    ) THEN
        RAISE EXCEPTION 'merchant withdrawal requires unsigned governed initial selection'
            USING ERRCODE = '23514', CONSTRAINT = 'point_eligibility_selection_withdrawal';
    END IF;
    IF NEW.source = 'governed_selection' AND (
        (NEW.revision > 1 AND NOT EXISTS (
            SELECT 1 FROM bnpl.merchant_point_eligibility_history prior
            WHERE prior.acceptance_point_id = NEW.acceptance_point_id
              AND prior.financing_plan_version_id = NEW.financing_plan_version_id
              AND prior.revision = NEW.revision - 1 AND prior.status = 'revoked' AND prior.source = 'merchant_withdrawal'
        )) OR EXISTS (
            SELECT 1 FROM (
                SELECT DISTINCT ON (h.financing_plan_version_id) h.status, h.source
                FROM bnpl.merchant_point_eligibility_history h
                WHERE h.acceptance_point_id = NEW.acceptance_point_id AND h.financing_plan_id = NEW.financing_plan_id
                ORDER BY h.financing_plan_version_id, h.revision DESC
            ) previous WHERE previous.status = 'revoked' AND previous.source = 'administrator'
        )
    ) THEN
        RAISE EXCEPTION 'governed selection cannot restore administrative revocation'
            USING ERRCODE = '23514', CONSTRAINT = 'point_eligibility_administrative_revocation';
    END IF;
    RETURN NEW;
END;
$body$;

CREATE TRIGGER guard_merchant_point_eligibility BEFORE INSERT OR UPDATE OR DELETE
ON merchant_point_eligibility_history FOR EACH ROW EXECUTE FUNCTION bnpl.guard_merchant_point_eligibility();

-- Independent controls retain administrative holds even when the merchant
-- pauses or resumes the same stable plan, and across plan/Point revisions.
CREATE TABLE merchant_point_plan_controls (
    acceptance_point_id uuid NOT NULL,
    merchant_profile_id uuid NOT NULL,
    financing_plan_id uuid NOT NULL REFERENCES financing_plans (id),
    revision bigint NOT NULL CHECK (revision > 0),
    predecessor_revision bigint GENERATED ALWAYS AS (CASE
        WHEN revision > 1 THEN revision - 1
    END) STORED,
    axis text NOT NULL CHECK (axis IN ('merchant', 'administrator')),
    blocked boolean NOT NULL,
    actor_subject_id uuid NOT NULL CHECK (actor_subject_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    actor_tenant_id uuid NOT NULL CHECK (actor_tenant_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    actor_context_id uuid NOT NULL CHECK (actor_context_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    reason text NOT NULL CHECK (char_length(btrim(reason)) BETWEEN 1 AND 500),
    command_id uuid NOT NULL UNIQUE CHECK (command_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    occurred_at timestamptz NOT NULL CHECK (isfinite(occurred_at)),
    PRIMARY KEY (acceptance_point_id, financing_plan_id, revision),
    FOREIGN KEY (acceptance_point_id, merchant_profile_id) REFERENCES merchant_acceptance_points (
        id, merchant_profile_id
    ),
    FOREIGN KEY (acceptance_point_id, financing_plan_id, predecessor_revision)
    REFERENCES merchant_point_plan_controls (acceptance_point_id, financing_plan_id, revision)
);

CREATE INDEX idx_merchant_point_plan_controls_axis ON merchant_point_plan_controls (
    acceptance_point_id, financing_plan_id, axis, revision DESC
);

CREATE OR REPLACE FUNCTION bnpl.guard_merchant_point_plan_control() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF TG_OP <> 'INSERT' THEN
        RAISE EXCEPTION 'point plan controls are immutable' USING ERRCODE = '23514';
    END IF;
    PERFORM 1 FROM bnpl.merchant_profiles WHERE id = NEW.merchant_profile_id FOR NO KEY UPDATE;
    IF NOT EXISTS (
        SELECT 1 FROM bnpl.merchant_point_eligibility_history h
         WHERE h.acceptance_point_id = NEW.acceptance_point_id AND h.merchant_profile_id = NEW.merchant_profile_id
           AND h.financing_plan_id = NEW.financing_plan_id
    ) OR COALESCE((SELECT e.to_status FROM bnpl.merchant_acceptance_point_lifecycle e
        WHERE e.acceptance_point_id = NEW.acceptance_point_id ORDER BY e.revision DESC LIMIT 1), 'pending_readiness') = 'terminated'
        OR COALESCE((SELECT e.blocked FROM bnpl.merchant_point_plan_controls e
        WHERE e.acceptance_point_id = NEW.acceptance_point_id AND e.financing_plan_id = NEW.financing_plan_id AND e.axis = NEW.axis
        ORDER BY e.revision DESC LIMIT 1), false) = NEW.blocked THEN
        RAISE EXCEPTION 'invalid point plan control transition' USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_point_plan_control';
    END IF;
    RETURN NEW;
END;
$body$;

CREATE TRIGGER guard_merchant_point_plan_control BEFORE INSERT OR UPDATE OR DELETE ON merchant_point_plan_controls
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_merchant_point_plan_control();

-- All new commitments use exactly the effective independent control axes.
-- Historical confirmations and already permitted financial recovery do not.
CREATE OR REPLACE FUNCTION bnpl.point_plan_blocked(point_id uuid, plan_id uuid) RETURNS boolean
LANGUAGE sql STABLE SET search_path = pg_catalog, bnpl AS $body$
    SELECT COALESCE(bool_or(current_control.blocked), false)
    FROM (
        SELECT DISTINCT ON (axis) axis, blocked
        FROM bnpl.merchant_point_plan_controls c
        WHERE c.acceptance_point_id = point_id AND c.financing_plan_id = plan_id
        ORDER BY axis, revision DESC
    ) current_control;
$body$;

CREATE INDEX idx_merchant_profiles_reference_sync ON merchant_profiles (reference_sync_after, id);

COMMENT ON COLUMN merchant_profiles.aggregate_version IS 'Merchant Reference aggregate_version applied to this local projection; never apply an older version over a newer one.';

CREATE OR REPLACE FUNCTION bnpl.guard_merchant_commercial_terms() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
DECLARE
    new_terms jsonb;
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.commercial_terms_approval_id IS NOT NULL OR (current_user = 'bnpl' AND (
            NEW.status <> 'pending_review' OR NEW.funding_models <> '[]'::jsonb OR
            NEW.settlement_models <> '[]'::jsonb OR NEW.currencies <> '[]'::jsonb OR
            NEW.risk_tier <> 'high' OR NEW.max_amount_minor <> 0 OR NEW.currency <> '' OR NEW.max_tenure_months <> 0
        )) THEN
            RAISE EXCEPTION 'runtime merchant profile must start without commercial terms'
                USING ERRCODE = '23514';
        END IF;
        RETURN NEW;
    END IF;

    IF (OLD.funding_models, OLD.settlement_models, OLD.currencies, OLD.risk_tier, OLD.max_amount_minor,
        OLD.currency, OLD.max_tenure_months, OLD.commercial_terms_approval_id)
        IS NOT DISTINCT FROM
       (NEW.funding_models, NEW.settlement_models, NEW.currencies, NEW.risk_tier, NEW.max_amount_minor,
        NEW.currency, NEW.max_tenure_months, NEW.commercial_terms_approval_id) THEN
        RETURN NEW;
    END IF;

    IF OLD.status <> 'active' OR OLD.commercial_status <> 'ACTIVE' OR OLD.commercial_terms_approval_id IS NOT NULL OR
       OLD.funding_models <> '[]'::jsonb OR OLD.settlement_models <> '[]'::jsonb OR OLD.currencies <> '[]'::jsonb OR
       OLD.risk_tier <> 'high' OR OLD.max_amount_minor <> 0 OR OLD.currency <> '' OR OLD.max_tenure_months <> 0 THEN
        RAISE EXCEPTION 'merchant commercial terms cannot be replaced or initialized outside active participation'
            USING ERRCODE = '23514';
    END IF;

    IF (OLD.id, OLD.external_merchant_id, OLD.external_subject_id, OLD.display_name, OLD.status, OLD.commercial_status,
        OLD.jurisdiction, OLD.aggregate_version, OLD.reference_sync_after, OLD.created_at)
        IS DISTINCT FROM
       (NEW.id, NEW.external_merchant_id, NEW.external_subject_id, NEW.display_name, NEW.status, NEW.commercial_status,
        NEW.jurisdiction, NEW.aggregate_version, NEW.reference_sync_after, NEW.created_at) THEN
        RAISE EXCEPTION 'merchant commercial terms issuance cannot change the merchant profile identity, lifecycle, or projection'
            USING ERRCODE = '23514';
    END IF;

    IF NEW.commercial_terms_approval_id IS NULL OR NEW.max_amount_minor <= 0 OR NEW.max_tenure_months NOT BETWEEN 1 AND 12 OR
       NEW.funding_models <> '["platform_funded"]'::jsonb OR NEW.settlement_models <> '["direct"]'::jsonb OR
       NEW.currency <> 'IRR' OR NEW.currencies <> '["IRR"]'::jsonb THEN
        RAISE EXCEPTION 'invalid or unapproved initial merchant commercial terms' USING ERRCODE = '23514';
    END IF;

    new_terms := jsonb_build_object(
        'funding_models', NEW.funding_models, 'settlement_models', NEW.settlement_models,
        'currencies', NEW.currencies, 'risk_tier', NEW.risk_tier, 'max_amount_minor', NEW.max_amount_minor,
        'currency', NEW.currency, 'max_tenure_months', NEW.max_tenure_months
    );
    IF NOT EXISTS (
        SELECT 1 FROM bnpl.decisions checker
        JOIN bnpl.decisions maker ON maker.id = checker.prior_decision_id
        JOIN bnpl.decision_reasons checked ON checked.decision_id = checker.id AND checked.sequence_no = 1
        JOIN bnpl.decision_reasons proposed ON proposed.decision_id = maker.id AND proposed.sequence_no = 1
        WHERE checker.id = NEW.commercial_terms_approval_id
          AND checker.type = 'policy_governance' AND maker.type = checker.type
          AND checker.target_type = 'merchant_profile' AND maker.target_type = checker.target_type
          AND checker.target_id = NEW.id AND maker.target_id = NEW.id
          AND checker.jurisdiction = NEW.jurisdiction AND maker.jurisdiction = checker.jurisdiction
          AND checker.outcome = 'approved' AND maker.outcome = 'conditional' AND maker.prior_decision_id IS NULL
          AND checker.reason_codes = ARRAY['MERCHANT_COMMERCIAL_TERMS_APPROVED']
          AND maker.reason_codes = ARRAY['MERCHANT_COMMERCIAL_TERMS_PROPOSED']
          AND checker.policy_id = 'merchant_commercial_terms' AND maker.policy_id = checker.policy_id
          AND checker.policy_version = 'v1' AND maker.policy_version = checker.policy_version
          AND checker.actor_type = 'admin' AND maker.actor_type = 'admin' AND checker.actor_id <> maker.actor_id
          AND checker.decided_at = NEW.updated_at AND checker.decided_at >= maker.decided_at
          AND checked.reason_code = 'MERCHANT_COMMERCIAL_TERMS_APPROVED'
          AND proposed.reason_code = 'MERCHANT_COMMERCIAL_TERMS_PROPOSED'
          AND checked.rule_code = checker.policy_id AND proposed.rule_code = maker.policy_id
          AND checked.rule_version = checker.policy_version AND proposed.rule_version = maker.policy_version
          AND checked.evaluation_outcome = 'passed' AND proposed.evaluation_outcome = 'passed'
          AND checked.evidence->'terms' = new_terms AND proposed.evidence->'terms' = new_terms
          AND checked.evidence->>'proposal_id' = maker.id::text
          AND checked.evidence->>'merchant_profile_id' = NEW.id::text
          AND proposed.evidence->>'merchant_profile_id' = NEW.id::text
          AND checked.evidence->>'subject_id' = checker.actor_id::text
          AND proposed.evidence->>'subject_id' = maker.actor_id::text
          AND checked.evidence#>>'{maker,subject_id}' = maker.actor_id::text
          AND checked.evidence#>>'{maker,tenant_id}' = proposed.evidence->>'tenant_id'
          AND checked.evidence#>>'{maker,context_id}' = proposed.evidence->>'context_id'
          AND checked.evidence->>'tenant_id' = proposed.evidence->>'tenant_id'
          AND checked.evidence->>'context_id' = proposed.evidence->>'context_id'
          AND NULLIF(proposed.evidence->>'agreement_id', '') IS NOT NULL
          AND checked.evidence->>'agreement_id' = proposed.evidence->>'agreement_id'
          AND NULLIF(proposed.evidence->>'financing_plan_version_id', '') IS NOT NULL
          AND checked.evidence->>'financing_plan_version_id' = proposed.evidence->>'financing_plan_version_id'
          AND proposed.evidence->>'purchase_channel' IN ('online', 'pos', 'payment_link')
          AND checked.evidence->>'purchase_channel' = proposed.evidence->>'purchase_channel'
          AND jsonb_typeof(proposed.evidence->'qualification') = 'object'
          AND proposed.evidence->'qualification' <> '{}'::jsonb
          AND checked.evidence->'qualification' = proposed.evidence->'qualification'
    ) THEN
        RAISE EXCEPTION 'merchant commercial terms must match distinct maker and checker evidence'
            USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$body$;

CREATE TRIGGER guard_merchant_commercial_terms BEFORE INSERT OR UPDATE ON merchant_profiles
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_merchant_commercial_terms();

-- -----------------------------------------------------------------------------
-- Merchant Participation (BNPL-owned HTTP lifecycle)
-- -----------------------------------------------------------------------------
-- A resumable onboarding draft is not yet a participation request. It is
-- scoped to the Merchant even before the first local MerchantProfile exists.
CREATE TABLE merchant_onboarding_drafts (
    id uuid PRIMARY KEY CHECK (id <> '00000000-0000-0000-0000-000000000000'::uuid),
    external_merchant_id uuid NOT NULL CHECK (
        external_merchant_id <> '00000000-0000-0000-0000-000000000000'::uuid
    ),
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    selected_channel_id text CHECK (selected_channel_id <> ''),
    selected_channel_observation jsonb CHECK (jsonb_typeof(selected_channel_observation) = 'object'),
    submission_snapshot jsonb CHECK (jsonb_typeof(submission_snapshot) = 'object'),
    sealed_at timestamptz,
    CONSTRAINT chk_onboarding_draft_seal CHECK (
        (sealed_at IS NULL AND submission_snapshot IS NULL)
        OR (
            sealed_at IS NOT NULL AND sealed_at = updated_at AND selected_channel_id IS NOT NULL
            AND submission_snapshot IS NOT NULL
            AND submission_snapshot ->> 'Schema' IS NOT DISTINCT FROM '1'
            AND submission_snapshot ->> 'DraftID' IS NOT DISTINCT FROM id::text
            AND submission_snapshot ->> 'Revision' IS NOT DISTINCT FROM revision::text
            AND submission_snapshot ->> 'Merchant' IS NOT DISTINCT FROM external_merchant_id::text
            AND submission_snapshot #>> '{Channel,ID}' IS NOT DISTINCT FROM selected_channel_id
            AND submission_snapshot #>> '{Channel,ExternalMerchantID}' IS NOT DISTINCT FROM external_merchant_id::text
            AND submission_snapshot #>> '{Channel,Status}' IS NOT DISTINCT FROM 'active'
            AND submission_snapshot #>> '{Channel,DestinationRevision}' IS NOT DISTINCT FROM
            selected_channel_observation ->> 'DestinationRevision'
        )
    ),
    updated_by uuid NOT NULL CHECK (updated_by <> '00000000-0000-0000-0000-000000000000'::uuid),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL CHECK (updated_at >= created_at),
    CONSTRAINT chk_onboarding_draft_channel CHECK (
        (selected_channel_id IS NULL AND selected_channel_observation IS NULL)
        OR (
            selected_channel_id IS NOT NULL AND selected_channel_observation IS NOT NULL
            AND selected_channel_observation ->> 'ID' IS NOT DISTINCT FROM selected_channel_id
            AND selected_channel_observation ->> 'ExternalMerchantID' IS NOT DISTINCT FROM external_merchant_id::text
            AND selected_channel_observation ->> 'Status' IS NOT DISTINCT FROM 'active'
        )
    )
);

-- A sealed application remains immutable. Only the editable slot is unique;
-- later applications do not replace the authority of earlier points.
CREATE UNIQUE INDEX uq_merchant_onboarding_open_draft ON merchant_onboarding_drafts (external_merchant_id)
WHERE sealed_at IS NULL;
CREATE INDEX idx_merchant_onboarding_sealed_channel ON merchant_onboarding_drafts (
    external_merchant_id, selected_channel_id, sealed_at DESC
)
WHERE sealed_at IS NOT NULL;
CREATE INDEX idx_merchant_onboarding_created ON merchant_onboarding_drafts (created_at DESC, id DESC);
CREATE INDEX idx_merchant_onboarding_owner_created ON merchant_onboarding_drafts (
    external_merchant_id, created_at DESC, id DESC
);

CREATE OR REPLACE FUNCTION bnpl.guard_merchant_onboarding_draft() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.revision <> 1 OR NEW.sealed_at IS NOT NULL THEN
            RAISE EXCEPTION 'onboarding draft must start unsealed at revision one' USING ERRCODE = '23514';
        END IF;
        RETURN NEW;
    END IF;
    IF NEW.selected_channel_id IS NOT NULL THEN
        PERFORM 1 FROM bnpl.merchant_profiles WHERE external_merchant_id = NEW.external_merchant_id FOR NO KEY UPDATE;
        IF bnpl.merchant_point_channel_held(NEW.external_merchant_id, NEW.selected_channel_id) THEN
            RAISE EXCEPTION 'administrative channel suspension prevents onboarding selection or seal'
                USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_onboarding_draft';
        END IF;
    END IF;
    IF OLD.sealed_at IS NOT NULL THEN
        RAISE EXCEPTION 'sealed onboarding draft is immutable' USING ERRCODE = '23514';
    END IF;
    IF NEW.id IS DISTINCT FROM OLD.id OR NEW.external_merchant_id IS DISTINCT FROM OLD.external_merchant_id
        OR NEW.created_at IS DISTINCT FROM OLD.created_at OR NEW.updated_at < OLD.updated_at THEN
        RAISE EXCEPTION 'onboarding draft scope is immutable' USING ERRCODE = '23514';
    END IF;
    IF NEW.sealed_at IS NULL THEN
        IF NEW.revision <> OLD.revision + 1 THEN
            RAISE EXCEPTION 'onboarding draft revision must advance once' USING ERRCODE = '23514';
        END IF;
    ELSIF NEW.revision <> OLD.revision OR NEW.selected_channel_id IS DISTINCT FROM OLD.selected_channel_id
        OR NEW.selected_channel_observation IS DISTINCT FROM OLD.selected_channel_observation THEN
        RAISE EXCEPTION 'seal must bind the exact selected draft revision' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$body$;
CREATE TRIGGER guard_merchant_onboarding_draft BEFORE INSERT OR UPDATE ON merchant_onboarding_drafts
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_merchant_onboarding_draft();

-- Immutable exception history is scoped to a sealed application, never the
-- Merchant-wide Master or another acceptance point. Review approval only
-- authorizes retrying the usual prerequisite checks.
ALTER TABLE merchant_onboarding_drafts ADD CONSTRAINT uq_onboarding_draft_owner UNIQUE (id, external_merchant_id);
CREATE TABLE merchant_onboarding_reviews (
    draft_id uuid NOT NULL,
    external_merchant_id uuid NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    predecessor_revision bigint GENERATED ALWAYS AS (CASE
        WHEN revision > 1 THEN revision - 1
    END) STORED,
    stage text NOT NULL CHECK (length(stage) BETWEEN 1 AND 100),
    status text NOT NULL CHECK (status IN ('retryable', 'review_required', 'retry_approved', 'rejected', 'resolved')),
    reason_code text NOT NULL CHECK (length(reason_code) BETWEEN 1 AND 100),
    reason text NOT NULL CHECK (length(reason) <= 500),
    actor_type text NOT NULL CHECK (actor_type IN ('system', 'admin')),
    actor_subject_id uuid NOT NULL CHECK (actor_subject_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    actor_tenant_id uuid NOT NULL CHECK (actor_tenant_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    actor_context_id uuid NOT NULL CHECK (actor_context_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    command_id uuid NOT NULL UNIQUE CHECK (command_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    occurred_at timestamptz NOT NULL,
    decision_id uuid UNIQUE REFERENCES decisions (id),
    CONSTRAINT chk_onboarding_review_decision CHECK (
        (status IN ('review_required', 'retry_approved', 'rejected')) = (decision_id IS NOT NULL)
    ),
    PRIMARY KEY (draft_id, revision),
    UNIQUE (draft_id, external_merchant_id, revision),
    FOREIGN KEY (draft_id, external_merchant_id) REFERENCES merchant_onboarding_drafts (id, external_merchant_id),
    FOREIGN KEY (draft_id, external_merchant_id, predecessor_revision)
    REFERENCES merchant_onboarding_reviews (draft_id, external_merchant_id, revision),
    CHECK (
        (actor_type = 'admin' AND status IN ('retry_approved', 'rejected') AND btrim(reason) <> '')
        OR (actor_type = 'system' AND status IN ('retryable', 'review_required', 'resolved') AND reason = '')
    )
);

CREATE OR REPLACE FUNCTION bnpl.guard_merchant_onboarding_review() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
DECLARE
    prior bnpl.merchant_onboarding_reviews%ROWTYPE;
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM bnpl.merchant_onboarding_drafts d
        WHERE d.id = NEW.draft_id AND d.external_merchant_id = NEW.external_merchant_id
          AND d.sealed_at IS NOT NULL AND d.sealed_at <= NEW.occurred_at
    ) THEN
        RAISE EXCEPTION 'onboarding review requires exact sealed application' USING ERRCODE = '23514';
    END IF;
    IF NEW.decision_id IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM bnpl.decisions d
        WHERE d.id = NEW.decision_id AND d.target_type = 'merchant_onboarding_draft'
          AND d.target_id = NEW.draft_id AND d.type = 'eligibility' AND d.actor_type = NEW.actor_type
          AND d.actor_id IS NOT DISTINCT FROM (CASE WHEN NEW.actor_type = 'system' THEN NULL ELSE NEW.actor_subject_id END)
          AND d.decided_at = NEW.occurred_at AND d.reason_codes = ARRAY[NEW.reason_code]
          AND d.policy_id = 'merchant-onboarding-review' AND d.policy_version = '1'
          AND ((NEW.status = 'review_required' AND d.outcome = 'conditional')
            OR (NEW.status = 'retry_approved' AND d.outcome = 'approved')
            OR (NEW.status = 'rejected' AND d.outcome = 'denied'))
    ) THEN
        RAISE EXCEPTION 'application review requires the exact governing Decision' USING ERRCODE = '23514';
    END IF;
    IF NEW.revision = 1 THEN
        IF NEW.status NOT IN ('retryable', 'review_required') THEN
            RAISE EXCEPTION 'onboarding review must start with an exception' USING ERRCODE = '23514';
        END IF;
        RETURN NEW;
    END IF;
    SELECT * INTO prior FROM bnpl.merchant_onboarding_reviews r
    WHERE r.draft_id = NEW.draft_id AND r.external_merchant_id = NEW.external_merchant_id
      AND r.revision = NEW.revision - 1;
    IF NOT FOUND OR NEW.occurred_at < prior.occurred_at OR NOT (
        (NEW.status IN ('retryable', 'review_required') AND prior.status IN ('retryable', 'retry_approved', 'resolved'))
        OR (NEW.status = 'resolved' AND prior.status IN ('retryable', 'retry_approved') AND NEW.stage = prior.stage)
        OR (NEW.status IN ('retry_approved', 'rejected') AND prior.status IN ('retryable', 'review_required') AND NEW.stage = prior.stage)
    ) THEN
        RAISE EXCEPTION 'invalid onboarding review transition' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$body$;
CREATE TRIGGER guard_merchant_onboarding_review BEFORE INSERT ON merchant_onboarding_reviews
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_merchant_onboarding_review();

-- Approve ≠ activate credit sales. Activation requires a valid cooperation
-- agreement, financing/channel eligibility, and local BNPL status gates.
CREATE TABLE merchant_participation_requests (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    external_merchant_id uuid NOT NULL,
    merchant_profile_id uuid,
    status text NOT NULL,
    -- Merchant panel subject or admin actor who submitted the request.
    submitted_by uuid NOT NULL,
    -- When an admin submits on behalf of a merchant, actor_kind = 'admin'.
    actor_kind text NOT NULL,
    command_id uuid NOT NULL,
    idempotency_key text NOT NULL,
    idempotency_fingerprint text NOT NULL,
    -- Reference snapshot at submit time (Merchant Service facts; not editable SoT).
    merchant_reference_snapshot jsonb NOT NULL DEFAULT '{}'::jsonb,
    requested_financing_plan_codes jsonb NOT NULL DEFAULT '[]'::jsonb,
    requested_purchase_channels jsonb NOT NULL DEFAULT '[]'::jsonb,
    requested_external_outlet_ids jsonb NOT NULL DEFAULT '[]'::jsonb,
    applicant_notes text NOT NULL DEFAULT '',
    review_notes text NOT NULL DEFAULT '',
    last_decision_id uuid REFERENCES decisions (id),
    reviewed_at timestamptz,
    reviewed_by uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT uq_merchant_participation_requests_command UNIQUE (command_id),
    CONSTRAINT uq_merchant_participation_requests_idempotency UNIQUE (idempotency_key),
    CONSTRAINT fk_merchant_participation_requests_profile FOREIGN KEY (merchant_profile_id, external_merchant_id)
    REFERENCES merchant_profiles (id, external_merchant_id),
    CONSTRAINT chk_merchant_participation_requests_status CHECK (
        status IN ('submitted', 'under_review', 'approved', 'rejected', 'withdrawn')
    ),
    CONSTRAINT chk_merchant_participation_requests_actor_kind CHECK (actor_kind IN ('merchant', 'admin')),
    CONSTRAINT chk_merchant_participation_requests_plans CHECK (jsonb_typeof(requested_financing_plan_codes) = 'array'),
    CONSTRAINT chk_merchant_participation_requests_channels CHECK (
        jsonb_typeof(requested_purchase_channels) = 'array'
        AND requested_purchase_channels <@ '["online", "pos", "payment_link"]'::jsonb
    ),
    CONSTRAINT chk_merchant_participation_requests_outlets CHECK (jsonb_typeof(requested_external_outlet_ids) = 'array')
);

CREATE INDEX idx_merchant_participation_requests_merchant ON merchant_participation_requests (
    external_merchant_id, created_at DESC
);

CREATE INDEX idx_merchant_participation_requests_status ON merchant_participation_requests (status, created_at DESC);

-- At most one open (submitted or under_review) request per merchant.
CREATE UNIQUE INDEX uq_merchant_participation_requests_open_merchant ON merchant_participation_requests (
    external_merchant_id
)
WHERE
status IN ('submitted', 'under_review');

COMMENT ON TABLE merchant_participation_requests IS 'BNPL-owned participation lifecycle. Kafka request ingestion and Merchant ReportProgress are retired.';

-- -----------------------------------------------------------------------------
-- Merchant Financing Eligibility (relational; not Policy Maker duplication)
-- -----------------------------------------------------------------------------
CREATE TABLE merchant_financing_eligibilities (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    merchant_profile_id uuid NOT NULL REFERENCES merchant_profiles (id),
    financing_plan_id uuid NOT NULL REFERENCES financing_plans (id),
    financing_plan_version_id uuid NOT NULL,
    status text NOT NULL,
    last_decision_id uuid REFERENCES decisions (id),
    requested_at timestamptz NOT NULL DEFAULT now(),
    decided_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT uq_mfe_merchant_plan_version UNIQUE (merchant_profile_id, financing_plan_id, financing_plan_version_id),
    CONSTRAINT fk_mfe_exact_plan_version FOREIGN KEY (financing_plan_version_id, financing_plan_id)
    REFERENCES financing_plan_versions (id, plan_id),
    CONSTRAINT chk_merchant_financing_eligibilities_status CHECK (
        status IN ('requested', 'approved', 'suspended', 'revoked', 'rejected')
    ),
    CONSTRAINT chk_mfe_decision_time CHECK ((status = 'requested') = (decided_at IS NULL))
);

CREATE INDEX idx_merchant_financing_eligibilities_merchant ON merchant_financing_eligibilities (
    merchant_profile_id, status
);

CREATE OR REPLACE FUNCTION bnpl.guard_merchant_financing_eligibility() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'merchant financing eligibility history is immutable' USING ERRCODE = '23514';
    END IF;
    IF TG_OP = 'UPDATE' THEN
        IF (OLD.id, OLD.merchant_profile_id, OLD.financing_plan_id, OLD.financing_plan_version_id, OLD.created_at)
            IS DISTINCT FROM
           (NEW.id, NEW.merchant_profile_id, NEW.financing_plan_id, NEW.financing_plan_version_id, NEW.created_at) THEN
            RAISE EXCEPTION 'merchant financing eligibility version identity is immutable' USING ERRCODE = '23514';
        END IF;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM financing_plan_versions v WHERE v.id = NEW.financing_plan_version_id
        AND v.plan_id = NEW.financing_plan_id AND v.published_at IS NOT NULL) THEN
        RAISE EXCEPTION 'merchant financing eligibility requires the exact published plan version' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$body$;

CREATE TRIGGER guard_merchant_financing_eligibility BEFORE INSERT OR UPDATE OR DELETE
ON merchant_financing_eligibilities FOR EACH ROW EXECUTE FUNCTION bnpl.guard_merchant_financing_eligibility();

-- -----------------------------------------------------------------------------
-- Merchant Purchase Channel Eligibility
-- -----------------------------------------------------------------------------
CREATE TABLE merchant_purchase_channel_eligibilities (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    merchant_profile_id uuid NOT NULL REFERENCES merchant_profiles (id),
    channel text NOT NULL,
    status text NOT NULL,
    last_decision_id uuid REFERENCES decisions (id),
    requested_at timestamptz NOT NULL DEFAULT now(),
    decided_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT uq_merchant_purchase_channel_eligibilities UNIQUE (merchant_profile_id, channel),
    CONSTRAINT chk_merchant_purchase_channel_eligibilities_channel CHECK (channel IN ('online', 'pos', 'payment_link')),
    CONSTRAINT chk_merchant_purchase_channel_eligibilities_status CHECK (
        status IN ('requested', 'approved', 'suspended', 'revoked', 'rejected')
    )
);

-- -----------------------------------------------------------------------------
-- Signing Authority evidence (Authentication ≠ Authorization ≠ Signing Authority)
-- -----------------------------------------------------------------------------
CREATE TABLE signing_authorities (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Identity subject of the prospective signer.
    subject_id uuid NOT NULL,
    party_type text NOT NULL,
    -- merchant_profiles.id or business_partners.id depending on party_type.
    party_id uuid NOT NULL,
    title text NOT NULL DEFAULT '',
    authority_scope text NOT NULL DEFAULT '',
    scope jsonb NOT NULL DEFAULT '{}'::jsonb,
    evidence_sha256 text NOT NULL DEFAULT '',
    evidence_source text NOT NULL DEFAULT '',
    submitted_by uuid,
    validated_by uuid,
    validated_at timestamptz,
    supersedes_id uuid REFERENCES signing_authorities (id),
    valid_from timestamptz NOT NULL,
    valid_to timestamptz,
    evidence_reference text NOT NULL DEFAULT '',
    evidence_storage_key text NOT NULL DEFAULT '',
    status text NOT NULL,
    reviewed_by uuid,
    reviewed_at timestamptz,
    last_decision_id uuid REFERENCES decisions (id),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT chk_signing_authorities_party_type CHECK (party_type IN ('merchant', 'business_partner')),
    CONSTRAINT chk_signing_authorities_status CHECK (
        status IN ('pending_review', 'approved', 'rejected', 'expired', 'revoked')
    ),
    CONSTRAINT chk_signing_authorities_scope_object CHECK (jsonb_typeof(scope) = 'object'),
    CONSTRAINT chk_signing_authorities_evidence CHECK (
        submitted_by IS NULL OR (
            scope <> '{}'::jsonb
            AND evidence_sha256 ~ '^[0-9a-f]{64}$'
            AND evidence_storage_key = 'signing-authority-evidence/sha256/' || evidence_sha256
            AND btrim(evidence_source) <> ''
            AND btrim(evidence_reference) <> ''
        )
    ),
    CONSTRAINT chk_signing_authorities_validity CHECK (valid_to IS NULL OR valid_to > valid_from)
);

CREATE INDEX idx_signing_authorities_party ON signing_authorities (party_type, party_id, status);

CREATE INDEX idx_signing_authorities_subject ON signing_authorities (subject_id, status);

CREATE OR REPLACE FUNCTION bnpl.guard_signing_authority_history() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'signing authority history is immutable' USING ERRCODE = '23514';
    END IF;
    IF TG_OP = 'INSERT' THEN
        IF (current_user = 'bnpl' OR NEW.submitted_by IS NOT NULL)
            AND (NEW.submitted_by IS NULL OR NEW.status <> 'pending_review' OR NEW.validated_by IS NOT NULL
              OR NEW.validated_at IS NOT NULL OR NEW.reviewed_by IS NOT NULL
              OR NEW.reviewed_at IS NOT NULL OR NEW.last_decision_id IS NOT NULL) THEN
            RAISE EXCEPTION 'new signing authority must be submitted pending review' USING ERRCODE = '23514';
        END IF;
        IF NEW.submitted_by IS NOT NULL AND NOT (
            (NEW.party_type = 'merchant' AND EXISTS (SELECT 1 FROM bnpl.merchant_profiles p WHERE p.id = NEW.party_id))
            OR (NEW.party_type = 'business_partner' AND EXISTS (SELECT 1 FROM bnpl.business_partners p WHERE p.id = NEW.party_id))
        ) THEN
            RAISE EXCEPTION 'signing authority party not found' USING ERRCODE = '23514';
        END IF;
        IF NEW.supersedes_id IS NOT NULL AND NOT EXISTS (
            SELECT 1 FROM bnpl.signing_authorities p WHERE p.id = NEW.supersedes_id
                AND p.subject_id = NEW.subject_id AND p.party_type = NEW.party_type AND p.party_id = NEW.party_id
        ) THEN
            RAISE EXCEPTION 'signing authority predecessor scope does not match' USING ERRCODE = '23514';
        END IF;
        RETURN NEW;
    END IF;
    IF ((to_jsonb(OLD) - ARRAY['status','validated_by','validated_at','reviewed_by','reviewed_at','last_decision_id','updated_at'])
        IS DISTINCT FROM
        (to_jsonb(NEW) - ARRAY['status','validated_by','validated_at','reviewed_by','reviewed_at','last_decision_id','updated_at'])) THEN
        RAISE EXCEPTION 'signing authority evidence must be replaced with a new version' USING ERRCODE = '23514';
    END IF;
    IF OLD.status <> NEW.status AND NOT (
        (OLD.status = 'pending_review' AND NEW.status IN ('approved','rejected','revoked','expired'))
        OR (OLD.status = 'approved' AND NEW.status IN ('expired','revoked'))
    ) THEN
        RAISE EXCEPTION 'invalid signing authority transition' USING ERRCODE = '23514';
    END IF;
    IF (OLD.validated_by IS NOT NULL OR OLD.status <> 'pending_review')
        AND (NEW.validated_by, NEW.validated_at) IS DISTINCT FROM (OLD.validated_by, OLD.validated_at) THEN
        RAISE EXCEPTION 'signing authority validation is immutable' USING ERRCODE = '23514';
    END IF;
    IF (NEW.validated_by IS NULL) <> (NEW.validated_at IS NULL)
        OR (NEW.reviewed_by IS NULL) <> (NEW.reviewed_at IS NULL) THEN
        RAISE EXCEPTION 'incomplete signing authority review evidence' USING ERRCODE = '23514';
    END IF;
    IF OLD.status <> 'pending_review'
       AND (NEW.reviewed_by, NEW.reviewed_at) IS DISTINCT FROM (OLD.reviewed_by, OLD.reviewed_at) THEN
        RAISE EXCEPTION 'signing authority review is immutable' USING ERRCODE = '23514';
    END IF;
    IF OLD.status = NEW.status AND (NEW.reviewed_by, NEW.reviewed_at, NEW.last_decision_id)
       IS DISTINCT FROM (OLD.reviewed_by, OLD.reviewed_at, OLD.last_decision_id) THEN
        RAISE EXCEPTION 'signing authority review requires state transition' USING ERRCODE = '23514';
    END IF;
    IF NEW.status IN ('approved','rejected','revoked') AND OLD.status <> NEW.status AND (
       NEW.last_decision_id IS NULL OR NEW.last_decision_id IS NOT DISTINCT FROM OLD.last_decision_id
       OR NOT EXISTS (SELECT 1 FROM bnpl.decisions d WHERE d.id = NEW.last_decision_id
            AND d.target_type = 'signing_authority' AND d.target_id = NEW.id
            AND d.prior_decision_id IS NOT DISTINCT FROM OLD.last_decision_id)
    ) THEN
        RAISE EXCEPTION 'signing authority transition requires a new decision' USING ERRCODE = '23514';
    END IF;
    IF NEW.status = 'expired' AND (NEW.valid_to IS NULL OR NEW.updated_at < NEW.valid_to) THEN
        RAISE EXCEPTION 'signing authority has not expired' USING ERRCODE = '23514';
    END IF;
    IF NEW.status = 'approved' AND (
        OLD.validated_by IS NULL OR OLD.validated_at IS NULL
        OR
        NEW.submitted_by IS NULL OR NEW.validated_by IS NULL OR NEW.reviewed_by IS NULL
        OR NEW.reviewed_by IN (NEW.submitted_by, NEW.validated_by)
        OR NEW.reviewed_at < NEW.validated_at
        OR (NEW.valid_to IS NOT NULL AND NEW.reviewed_at >= NEW.valid_to)
    ) THEN
        RAISE EXCEPTION 'signing authority approval lacks independent review or has expired' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$body$;

CREATE TRIGGER signing_authorities_guard_history
BEFORE INSERT OR UPDATE OR DELETE ON signing_authorities
FOR EACH ROW EXECUTE FUNCTION guard_signing_authority_history();

-- -----------------------------------------------------------------------------
-- Agreement templates and instances (distinct from customer purchase contracts)
-- -----------------------------------------------------------------------------
CREATE TABLE agreement_templates (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    code text NOT NULL,
    agreement_type text NOT NULL,
    name text NOT NULL,
    status text NOT NULL,
    current_version integer NOT NULL DEFAULT 0,
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT uq_agreement_templates_code UNIQUE (code),
    CONSTRAINT chk_agreement_templates_type CHECK (
        agreement_type IN (
            'merchant_cooperation',
            'organizational_credit_guarantee',
            'merchant_master',
            'acceptance_point_commercial_annex'
        )
    ),
    CONSTRAINT chk_agreement_templates_status CHECK (status IN ('draft', 'active', 'retired')),
    CONSTRAINT chk_agreement_templates_active_version CHECK (status <> 'active' OR current_version > 0)
);

CREATE TABLE agreement_template_versions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    template_id uuid NOT NULL REFERENCES agreement_templates (id),
    version integer NOT NULL,
    -- Versioned HTML body used by the PDF renderer (immutable after publish).
    html_body text NOT NULL,
    published_at timestamptz,
    published_by uuid,
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT uq_agreement_template_versions UNIQUE (template_id, version),
    CONSTRAINT chk_agreement_template_versions_version CHECK (version > 0),
    CONSTRAINT chk_agreement_template_versions_publication CHECK ((published_at IS NULL) = (published_by IS NULL))
);

CREATE OR REPLACE FUNCTION bnpl.guard_agreement_template_version_update() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF OLD.published_at IS NOT NULL OR NEW.published_at IS NULL OR NEW.published_by IS NULL
        OR NEW.id IS DISTINCT FROM OLD.id OR NEW.template_id IS DISTINCT FROM OLD.template_id
        OR NEW.version IS DISTINCT FROM OLD.version
        OR NEW.html_body IS DISTINCT FROM OLD.html_body
        OR NEW.created_by IS DISTINCT FROM OLD.created_by
        OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'immutable agreement template version' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$body$;

DROP TRIGGER IF EXISTS guard_agreement_template_version_update ON agreement_template_versions;
CREATE TRIGGER guard_agreement_template_version_update BEFORE UPDATE ON agreement_template_versions
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_agreement_template_version_update();

CREATE TABLE agreements (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    agreement_type text NOT NULL,
    template_id uuid NOT NULL REFERENCES agreement_templates (id),
    template_version integer NOT NULL,
    party_type text NOT NULL,
    merchant_profile_id uuid REFERENCES merchant_profiles (id),
    business_partner_id uuid REFERENCES business_partners (id),
    acceptance_point_id uuid,
    master_agreement_id uuid,
    -- Immutable scheduling provenance only; the commercial Annex remains Point-scoped.
    onboarding_origin_draft_id uuid REFERENCES merchant_onboarding_drafts (id),
    onboarding_origin_draft_revision bigint,
    master_agreement_type text GENERATED ALWAYS AS
    (CASE
        WHEN master_agreement_id IS NOT NULL THEN 'merchant_master'::text
    END) STORED,
    status text NOT NULL,
    change_kind text NOT NULL DEFAULT 'initial',
    predecessor_id uuid REFERENCES agreements (id),
    governing_since timestamptz,
    superseded_at timestamptz,
    -- Durable generation reservation. This is not a successful command receipt.
    generation_command_id uuid,
    generation_fingerprint text NOT NULL DEFAULT '',
    -- Snapshots freeze accepted commercial/legal facts; Policy changes must not mutate them.
    party_snapshot jsonb NOT NULL DEFAULT '{}'::jsonb,
    terms_snapshot jsonb NOT NULL DEFAULT '{}'::jsonb,
    -- Guarantee ceiling for organizational_credit_guarantee (minor units). Zero when N/A.
    guaranteed_limit_minor bigint NOT NULL DEFAULT 0,
    guaranteed_limit_currency text NOT NULL DEFAULT 'IRR',
    document_storage_key text NOT NULL DEFAULT '',
    document_sha256 text NOT NULL DEFAULT '',
    document_content_type text NOT NULL DEFAULT 'application/pdf',
    valid_from timestamptz,
    valid_to timestamptz,
    required_acceptance_count integer NOT NULL DEFAULT 1,
    last_decision_id uuid REFERENCES decisions (id),
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT chk_agreements_type CHECK (
        agreement_type IN (
            'merchant_cooperation',
            'organizational_credit_guarantee',
            'merchant_master',
            'acceptance_point_commercial_annex'
        )
    ),
    CONSTRAINT chk_agreements_party_type CHECK (party_type IN ('merchant', 'business_partner')),
    CONSTRAINT chk_agreements_party_fk CHECK (
        (party_type = 'merchant' AND merchant_profile_id IS NOT NULL AND business_partner_id IS NULL)
        OR (party_type = 'business_partner' AND business_partner_id IS NOT NULL AND merchant_profile_id IS NULL)
    ),
    CONSTRAINT chk_agreements_status CHECK (
        status IN ('draft', 'pending_acceptance', 'active', 'suspended', 'expired', 'terminated', 'superseded')
    ),
    CONSTRAINT chk_agreements_lineage CHECK (
        (change_kind = 'initial' AND predecessor_id IS NULL)
        OR (
            change_kind IN ('renewal', 'replacement', 'addendum')
            AND predecessor_id IS NOT NULL
            AND predecessor_id <> id
        )
    ),
    CONSTRAINT chk_agreements_onboarding_origin CHECK (
        (onboarding_origin_draft_id IS NULL AND onboarding_origin_draft_revision IS NULL)
        OR (
            agreement_type = 'acceptance_point_commercial_annex'
            AND onboarding_origin_draft_id IS NOT NULL AND onboarding_origin_draft_revision IS NOT NULL
            AND onboarding_origin_draft_revision > 0
        )
    ),
    CONSTRAINT chk_agreements_scope_type CHECK (
        (
            agreement_type IN ('merchant_cooperation', 'merchant_master') AND party_type = 'merchant'
            AND acceptance_point_id IS NULL AND master_agreement_id IS NULL
        )
        OR (
            agreement_type = 'acceptance_point_commercial_annex' AND party_type = 'merchant'
            AND acceptance_point_id IS NOT NULL AND master_agreement_id IS NOT NULL AND master_agreement_id <> id
        )
        OR (
            agreement_type = 'organizational_credit_guarantee' AND party_type = 'business_partner'
            AND acceptance_point_id IS NULL AND master_agreement_id IS NULL
        )
    ),
    CONSTRAINT uq_agreements_id_merchant_type UNIQUE (id, merchant_profile_id, agreement_type),
    CONSTRAINT fk_agreements_acceptance_point_owner FOREIGN KEY (acceptance_point_id, merchant_profile_id)
    REFERENCES merchant_acceptance_points (id, merchant_profile_id),
    CONSTRAINT fk_agreements_merchant_master_scope FOREIGN KEY (
        master_agreement_id, merchant_profile_id, master_agreement_type
    )
    REFERENCES agreements (id, merchant_profile_id, agreement_type),
    -- An initial Master may govern only after the separate activation guard.
    -- A point Annex can be issued, but remains non-governing until separately enabled.
    CONSTRAINT chk_agreements_onboarding_draft_only CHECK (
        agreement_type NOT IN ('merchant_master', 'acceptance_point_commercial_annex')
        OR (
            status = 'draft' AND governing_since IS NULL AND document_storage_key = ''
            AND document_sha256 = '' AND generation_command_id IS NULL
        )
        OR (
            agreement_type = 'acceptance_point_commercial_annex' AND generation_command_id IS NULL
            AND governing_since IS NULL AND superseded_at IS NULL AND last_decision_id IS NULL
            AND change_kind IN ('initial', 'replacement') AND required_acceptance_count = 1
            AND status IN ('draft', 'pending_acceptance')
            AND document_storage_key = 'agreements/' || id::text || '/issued.pdf'
            AND document_sha256 ~ '^[0-9a-f]{64}$' AND document_content_type = 'application/pdf'
        )
        OR (
            agreement_type = 'merchant_master' AND generation_command_id IS NOT NULL
            AND governing_since IS NULL AND superseded_at IS NULL AND last_decision_id IS NULL
            AND change_kind = 'initial' AND predecessor_id IS NULL
            AND (
                (status = 'draft' AND document_storage_key = '' AND document_sha256 = '')
                OR (
                    status IN ('draft', 'pending_acceptance')
                    AND document_storage_key = 'agreements/' || id::text || '/issued.pdf'
                    AND document_sha256 ~ '^[0-9a-f]{64}$'
                    AND document_content_type = 'application/pdf'
                )
            )
        )
        OR (
            agreement_type = 'acceptance_point_commercial_annex' AND generation_command_id IS NULL
            AND governing_since IS NOT NULL AND last_decision_id IS NOT NULL
            AND change_kind IN ('initial', 'replacement') AND required_acceptance_count = 1
            AND status IN ('active', 'suspended', 'expired', 'terminated', 'superseded')
            AND document_storage_key = 'agreements/' || id::text || '/issued.pdf'
            AND document_sha256 ~ '^[0-9a-f]{64}$' AND document_content_type = 'application/pdf'
        )
        OR (
            agreement_type = 'merchant_master' AND generation_command_id IS NOT NULL
            AND change_kind = 'initial' AND predecessor_id IS NULL
            AND governing_since IS NOT NULL AND superseded_at IS NULL AND last_decision_id IS NOT NULL
            AND status IN ('active', 'suspended', 'expired', 'terminated')
            AND document_storage_key = 'agreements/' || id::text || '/issued.pdf'
            AND document_sha256 ~ '^[0-9a-f]{64}$' AND document_content_type = 'application/pdf'
        )
    ),
    CONSTRAINT chk_agreements_governance CHECK (
        (status NOT IN ('active', 'suspended', 'expired', 'superseded') OR governing_since IS NOT NULL)
        AND (status NOT IN ('draft', 'pending_acceptance') OR governing_since IS NULL)
        AND (superseded_at IS NULL OR (governing_since IS NOT NULL AND superseded_at >= governing_since))
        AND (superseded_at IS NULL OR status IN ('superseded', 'terminated', 'expired'))
        AND (status <> 'superseded' OR superseded_at IS NOT NULL)
    ),
    CONSTRAINT chk_agreements_guaranteed_limit CHECK (guaranteed_limit_minor >= 0),
    CONSTRAINT chk_agreements_guaranteed_currency CHECK (guaranteed_limit_currency IN ('IRR', 'EUR', 'USD')),
    CONSTRAINT chk_agreements_required_acceptances CHECK (required_acceptance_count >= 1),
    CONSTRAINT chk_agreements_validity CHECK (valid_to IS NULL OR valid_from IS NULL OR valid_to > valid_from),
    CONSTRAINT uq_agreements_generation_command UNIQUE (generation_command_id),
    CONSTRAINT chk_agreements_generation_marker CHECK (
        (generation_command_id IS NULL AND generation_fingerprint = '')
        OR (generation_command_id IS NOT NULL AND generation_fingerprint ~ '^[0-9a-f]{64}$')
    ),
    CONSTRAINT chk_agreements_generated_snapshot CHECK (
        generation_command_id IS NULL OR (
            party_snapshot ->> 'schema' IS NOT DISTINCT FROM '1'
            AND terms_snapshot ->> 'schema' IS NOT DISTINCT FROM '1'
            AND terms_snapshot ->> 'currency' IS NOT DISTINCT FROM guaranteed_limit_currency
            AND COALESCE(party_snapshot #>> '{issuer,name}', '') <> ''
            AND COALESCE(party_snapshot #>> '{issuer,registration_id}', '') <> ''
            AND COALESCE(party_snapshot #>> '{counterparty,name}', '') <> ''
            AND (
                (
                    agreement_type IN ('merchant_cooperation', 'merchant_master')
                    AND CASE
                        WHEN agreement_type = 'merchant_cooperation'
                            THEN
                                jsonb_typeof(terms_snapshot -> 'merchant_terms') IS NOT DISTINCT FROM 'array'
                                AND terms_snapshot -> 'merchant_terms' IS DISTINCT FROM '[]'::jsonb
                        ELSE
                            guaranteed_limit_currency = 'IRR'
                            AND jsonb_typeof(terms_snapshot -> 'onboarding_draft_id') IS NOT DISTINCT FROM 'string'
                            AND COALESCE(terms_snapshot ->> 'onboarding_draft_id', '')
                            ~ '^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$'
                            AND jsonb_typeof(
                                terms_snapshot -> 'onboarding_draft_revision'
                            ) IS NOT DISTINCT FROM 'number'
                            AND COALESCE(terms_snapshot ->> 'onboarding_draft_revision', '') ~ '^[1-9][0-9]*$'
                            AND terms_snapshot
                            - ARRAY['schema', 'currency', 'onboarding_draft_id', 'onboarding_draft_revision']
                            = '{}'::jsonb
                    END
                    AND CASE
                        WHEN party_snapshot #>> '{counterparty,source}' = 'merchant_legal_reference_v1'
                            THEN
                                -- Official evidence has a dedicated typed object, not legacy registration fields.
                                jsonb_typeof(
                                    party_snapshot #> '{counterparty,merchant_legal}'
                                ) IS NOT DISTINCT FROM 'object'
                                AND COALESCE(party_snapshot #>> '{counterparty,registration_id}', '') = ''
                                AND COALESCE(party_snapshot #>> '{counterparty,authority_subject_id}', '') = ''
                                AND COALESCE(party_snapshot #>> '{counterparty,merchant_version}', '') ~ '^[1-9][0-9]*$'
                                AND COALESCE(
                                    party_snapshot #>> '{counterparty,merchant_legal,external_merchant_id}', ''
                                )
                                <> ''
                                AND COALESCE(party_snapshot #>> '{counterparty,merchant_legal,subject_id}', '') <> ''
                                AND btrim(
                                    COALESCE(party_snapshot #>> '{counterparty,merchant_legal,legal_data_version}', '')
                                )
                                <> ''
                                AND btrim(
                                    COALESCE(party_snapshot #>> '{counterparty,merchant_legal,evidence_reference}', '')
                                )
                                <> ''
                                AND COALESCE(party_snapshot #>> '{counterparty,merchant_legal,verified_at}', '') <> ''
                                AND CASE party_snapshot #>> '{counterparty,merchant_legal,kind}'
                                    WHEN 'individual'
                                        THEN
                                            COALESCE(
                                                party_snapshot #>> '{counterparty,merchant_legal,national_code}', ''
                                            )
                                            ~ '^[0-9]{10}$'
                                            AND COALESCE(
                                                party_snapshot #>> '{counterparty,merchant_legal,national_identifier}',
                                                ''
                                            )
                                            = ''
                                    WHEN 'company'
                                        THEN
                                            agreement_type IN ('merchant_cooperation', 'merchant_master')
                                            AND COALESCE(
                                                party_snapshot #>> '{counterparty,merchant_legal,national_identifier}',
                                                ''
                                            )
                                            ~ '^[0-9]{11}$'
                                            AND COALESCE(
                                                party_snapshot #>> '{counterparty,merchant_legal,national_code}', ''
                                            )
                                            = ''
                                    ELSE false
                                END
                        ELSE
                            -- Only structural historical compatibility; not a current authorization.
                            agreement_type = 'merchant_cooperation'
                            AND COALESCE(party_snapshot #>> '{counterparty,registration_id}', '') <> ''
                    END
                )
                OR
                (
                    agreement_type = 'organizational_credit_guarantee'
                    AND COALESCE(party_snapshot #>> '{counterparty,registration_id}', '') <> ''
                    AND terms_snapshot -> 'guaranteed_limit_minor' IS NOT DISTINCT FROM to_jsonb(guaranteed_limit_minor)
                    AND terms_snapshot ->> 'coverage' IS NOT DISTINCT FROM 'organizational_credit_commitments'
                )
            )
        )
    ),
    CONSTRAINT chk_agreements_document_sha CHECK (
        document_sha256 = '' OR document_sha256 ~ '^[0-9a-f]{64}$'
    )
);

CREATE UNIQUE INDEX uq_agreements_master_onboarding_revision
ON agreements ((terms_snapshot ->> 'onboarding_draft_id'), (terms_snapshot ->> 'onboarding_draft_revision'))
WHERE agreement_type = 'merchant_master' AND generation_command_id IS NOT NULL;

-- Several point applications may share this Merchant-wide agreement. Keep at
-- most one unresolved initial Master, regardless of which sealed draft began it.
CREATE UNIQUE INDEX uq_agreements_open_initial_merchant_master ON agreements (merchant_profile_id)
WHERE agreement_type = 'merchant_master' AND generation_command_id IS NOT NULL
AND change_kind = 'initial' AND status IN ('draft', 'pending_acceptance');

CREATE INDEX idx_agreements_merchant ON agreements (merchant_profile_id) WHERE merchant_profile_id IS NOT NULL;

CREATE INDEX idx_agreements_business_partner ON agreements (business_partner_id) WHERE business_partner_id IS NOT NULL;

CREATE INDEX idx_agreements_status_type ON agreements (agreement_type, status);

-- Governing heads persist across expiry/termination. Only an explicit,
-- accepted successor can take the slot, so an older row can never resurrect.
CREATE UNIQUE INDEX uq_agreements_governing_merchant
ON agreements (merchant_profile_id, agreement_type)
WHERE merchant_profile_id IS NOT NULL AND acceptance_point_id IS NULL
AND governing_since IS NOT NULL AND superseded_at IS NULL;
CREATE UNIQUE INDEX uq_agreements_governing_point_annex
ON agreements (acceptance_point_id, (terms_snapshot #>> '{merchant_terms,0,plan_id}'))
WHERE acceptance_point_id IS NOT NULL AND governing_since IS NOT NULL AND superseded_at IS NULL;
CREATE UNIQUE INDEX uq_agreements_governing_guarantee
ON agreements (business_partner_id, agreement_type, guaranteed_limit_currency)
WHERE business_partner_id IS NOT NULL AND governing_since IS NOT NULL AND superseded_at IS NULL;
CREATE UNIQUE INDEX uq_agreements_activated_successor
ON agreements (predecessor_id)
WHERE predecessor_id IS NOT NULL AND governing_since IS NOT NULL;

CREATE OR REPLACE FUNCTION bnpl.guard_agreement_lineage() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
DECLARE
    prior bnpl.agreements%ROWTYPE;
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF NEW.acceptance_point_id IS DISTINCT FROM OLD.acceptance_point_id
            OR NEW.master_agreement_id IS DISTINCT FROM OLD.master_agreement_id
            OR NEW.predecessor_id IS DISTINCT FROM OLD.predecessor_id
            OR NEW.change_kind IS DISTINCT FROM OLD.change_kind
            OR (OLD.governing_since IS NOT NULL AND NEW.governing_since IS DISTINCT FROM OLD.governing_since)
            OR (OLD.superseded_at IS NOT NULL AND NEW.superseded_at IS DISTINCT FROM OLD.superseded_at)
        THEN RAISE EXCEPTION 'immutable agreement governance history' USING ERRCODE = '23514'; END IF;
        IF NEW.governing_since IS NOT DISTINCT FROM OLD.governing_since THEN RETURN NEW; END IF;
    ELSE
        IF NEW.governing_since IS NOT NULL OR NEW.superseded_at IS NOT NULL
        THEN RAISE EXCEPTION 'agreement must be issued before activation' USING ERRCODE = '23514'; END IF;
    END IF;

    IF NEW.governing_since IS NOT NULL AND (
        NEW.status <> 'active'
        OR (NEW.valid_from IS NOT NULL AND NEW.governing_since < NEW.valid_from)
        OR (NEW.valid_to IS NOT NULL AND NEW.governing_since >= NEW.valid_to)
    ) THEN RAISE EXCEPTION 'agreement activation outside validity window' USING ERRCODE = '23514'; END IF;

    IF NEW.predecessor_id IS NULL THEN RETURN NEW; END IF;

    SELECT * INTO prior FROM bnpl.agreements WHERE id = NEW.predecessor_id;
    IF NOT FOUND OR prior.governing_since IS NULL
        OR prior.agreement_type <> NEW.agreement_type
        OR prior.party_type <> NEW.party_type
        OR prior.merchant_profile_id IS DISTINCT FROM NEW.merchant_profile_id
        OR prior.acceptance_point_id IS DISTINCT FROM NEW.acceptance_point_id
        OR (NEW.agreement_type = 'acceptance_point_commercial_annex' AND
            prior.terms_snapshot #>> '{merchant_terms,0,plan_id}' IS DISTINCT FROM NEW.terms_snapshot #>> '{merchant_terms,0,plan_id}')
        OR prior.business_partner_id IS DISTINCT FROM NEW.business_partner_id
        OR (NEW.business_partner_id IS NOT NULL AND prior.guaranteed_limit_currency <> NEW.guaranteed_limit_currency)
    THEN RAISE EXCEPTION 'invalid agreement predecessor scope or state' USING ERRCODE = '23514'; END IF;
    IF NEW.change_kind = 'renewal' AND (prior.valid_to IS NULL OR NEW.valid_from IS NULL OR NEW.valid_from < prior.valid_to)
    THEN RAISE EXCEPTION 'agreement renewal overlaps predecessor validity' USING ERRCODE = '23514'; END IF;
    IF (TG_OP = 'INSERT' AND prior.superseded_at IS NOT NULL)
        OR (NEW.governing_since IS NOT NULL AND prior.superseded_at IS DISTINCT FROM NEW.governing_since)
    THEN RAISE EXCEPTION 'agreement predecessor is not being handed off' USING ERRCODE = '23514'; END IF;
    RETURN NEW;
END;
$body$;

CREATE TRIGGER guard_agreement_lineage BEFORE INSERT OR UPDATE ON agreements
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_agreement_lineage();

-- A direct update cannot retire a head without the matching activation
-- being committed in the same transaction. The unique predecessor index
-- rules out two historical winners and the earlier-activated parent rules out cycles.
CREATE OR REPLACE FUNCTION bnpl.check_agreement_handoff() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF OLD.superseded_at IS NOT NULL OR NEW.superseded_at IS NULL THEN RETURN NULL; END IF;
    IF NOT EXISTS (
        SELECT 1 FROM bnpl.agreements a WHERE a.predecessor_id = NEW.id
            AND a.governing_since = NEW.superseded_at
    ) THEN RAISE EXCEPTION 'agreement supersession requires an activated successor' USING ERRCODE = '23514'; END IF;
    RETURN NULL;
END;
$body$;

CREATE CONSTRAINT TRIGGER check_agreement_handoff AFTER UPDATE ON agreements
DEFERRABLE INITIALLY DEFERRED FOR EACH ROW
EXECUTE FUNCTION bnpl.check_agreement_handoff();

-- V1 merchant acknowledgment is independent of historical formal signing.
CREATE TABLE merchant_onboarding_consents (
    command_id uuid PRIMARY KEY CHECK (command_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    agreement_id uuid NOT NULL UNIQUE REFERENCES agreements (id),
    merchant_profile_id uuid NOT NULL REFERENCES merchant_profiles (id),
    template_id uuid NOT NULL,
    template_version integer NOT NULL,
    document_sha256 text NOT NULL CHECK (document_sha256 ~ '^[0-9a-f]{64}$'),
    actor_subject_id uuid NOT NULL CHECK (actor_subject_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    actor_tenant_id uuid NOT NULL CHECK (actor_tenant_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    actor_context_id uuid NOT NULL CHECK (actor_context_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    acknowledged_at timestamptz NOT NULL,
    FOREIGN KEY (template_id, template_version) REFERENCES agreement_template_versions (template_id, version)
);

-- Durable continuation is scheduling metadata, not consent or authorization.
-- Every row references one immutable consent and exact application, and is independently leased.
CREATE TABLE merchant_onboarding_continuations (
    consent_command_id uuid NOT NULL REFERENCES merchant_onboarding_consents (command_id),
    draft_id uuid NOT NULL REFERENCES merchant_onboarding_drafts (id),
    next_attempt_at timestamptz NOT NULL,
    generation bigint NOT NULL DEFAULT 0 CHECK (generation >= 0),
    completed_at timestamptz,
    disposition text NOT NULL DEFAULT 'ready' CHECK (
        disposition IN (
            'ready',
            'waiting_consent',
            'waiting_plan_selection',
            'waiting_prerequisites',
            'waiting_review',
            'completed',
            'rejected',
            'stale'
        )
    ),
    PRIMARY KEY (consent_command_id, draft_id)
);

CREATE INDEX idx_merchant_onboarding_continuations_due
ON merchant_onboarding_continuations (next_attempt_at, consent_command_id, draft_id)
WHERE completed_at IS NULL AND disposition IN ('ready', 'waiting_prerequisites');

CREATE OR REPLACE FUNCTION bnpl.guard_merchant_onboarding_consent() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
DECLARE
    issued bnpl.agreements%ROWTYPE;
BEGIN
    -- Serialize consent against changes to initial selection and administrator grants.
    PERFORM 1 FROM bnpl.merchant_profiles WHERE id = NEW.merchant_profile_id FOR NO KEY UPDATE;
    SELECT * INTO issued FROM bnpl.agreements WHERE id = NEW.agreement_id FOR SHARE;
    IF NOT FOUND OR issued.agreement_type NOT IN ('merchant_master', 'acceptance_point_commercial_annex')
        OR issued.party_type <> 'merchant'
        OR issued.merchant_profile_id IS DISTINCT FROM NEW.merchant_profile_id
        OR (issued.agreement_type = 'merchant_master'
            AND (issued.acceptance_point_id IS NOT NULL OR issued.master_agreement_id IS NOT NULL))
        OR (issued.agreement_type = 'acceptance_point_commercial_annex' AND NOT EXISTS (
            SELECT 1 FROM bnpl.agreements m
            WHERE m.id = issued.master_agreement_id AND m.merchant_profile_id = issued.merchant_profile_id
              AND m.agreement_type = 'merchant_master' AND m.status = 'active' AND m.governing_since <= NEW.acknowledged_at
              AND m.superseded_at IS NULL AND (m.valid_from IS NULL OR m.valid_from <= NEW.acknowledged_at)
              AND (m.valid_to IS NULL OR m.valid_to > NEW.acknowledged_at)
              AND m.party_snapshot = issued.party_snapshot
        ))
        OR (issued.agreement_type = 'acceptance_point_commercial_annex' AND NOT EXISTS (
            SELECT 1 FROM bnpl.financing_plans plan
            JOIN bnpl.financing_plan_versions version ON version.plan_id = plan.id AND version.version = plan.current_version
            JOIN LATERAL (
                SELECT h.status, h.revision FROM bnpl.merchant_point_eligibility_history h
                WHERE h.acceptance_point_id = issued.acceptance_point_id AND h.merchant_profile_id = issued.merchant_profile_id
                  AND h.financing_plan_id = plan.id AND h.financing_plan_version_id = version.id
                ORDER BY h.revision DESC LIMIT 1
            ) approval ON true
            WHERE plan.id::text = issued.terms_snapshot #>> '{merchant_terms,0,plan_id}'
              AND version.id::text = issued.terms_snapshot #>> '{merchant_terms,0,plan_version_id}'
              AND plan.status = 'active' AND version.published_at <= NEW.acknowledged_at
              AND approval.status = 'approved' AND approval.revision::text = issued.terms_snapshot->>'point_approval_revision'
            FOR SHARE OF plan
        ))
        OR issued.status <> 'pending_acceptance'
        OR issued.governing_since IS NOT NULL OR issued.superseded_at IS NOT NULL
        OR issued.document_storage_key = '' OR issued.document_content_type <> 'application/pdf'
        OR issued.template_id <> NEW.template_id OR issued.template_version <> NEW.template_version
        OR issued.document_sha256 <> NEW.document_sha256
        OR issued.party_snapshot #>> '{counterparty,merchant_legal,kind}' IS DISTINCT FROM 'individual'
        OR issued.party_snapshot #>> '{counterparty,merchant_legal,subject_id}' IS DISTINCT FROM NEW.actor_subject_id::text
        OR NEW.acknowledged_at < issued.created_at
        OR (issued.valid_from IS NOT NULL AND NEW.acknowledged_at < issued.valid_from)
        OR (issued.valid_to IS NOT NULL AND NEW.acknowledged_at >= issued.valid_to)
    THEN RAISE EXCEPTION 'consent requires an exact pending onboarding agreement' USING ERRCODE = '23514'; END IF;
    RETURN NEW;
END;
$body$;

CREATE TRIGGER guard_merchant_onboarding_consent BEFORE INSERT ON merchant_onboarding_consents
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_merchant_onboarding_consent();

-- The current point security activation and each separately signed Annex are
-- independent authorities. New plan consent does not rewrite the point event.
CREATE OR REPLACE FUNCTION bnpl.point_live_plan_evidence(point_id uuid, security_revision bigint, at_time timestamptz)
RETURNS TABLE (
    plan_id uuid,
    plan_version_id uuid,
    annex_id uuid,
    annex_consent_command_id uuid,
    master_consent_command_id uuid,
    approval_revision bigint
)
LANGUAGE sql STABLE SET search_path = pg_catalog, bnpl AS $body$
    WITH latest AS (
        SELECT e.* FROM bnpl.merchant_acceptance_point_lifecycle e
        WHERE e.acceptance_point_id = point_id ORDER BY e.revision DESC LIMIT 1
    )
    SELECT fp.id, fv.id, annex.id, ac.command_id, mc.command_id, approval.revision
    FROM latest active
    JOIN bnpl.merchant_acceptance_points point ON point.id=active.acceptance_point_id AND point.merchant_profile_id=active.merchant_profile_id
    JOIN bnpl.merchant_profiles profile ON profile.id=point.merchant_profile_id
    JOIN bnpl.agreements master ON master.id::text=active.activation_evidence #>> '{master,ID}'
        AND master.merchant_profile_id=profile.id AND master.agreement_type='merchant_master'
        AND master.status='active' AND master.superseded_at IS NULL AND master.governing_since <= at_time
        AND (master.valid_from IS NULL OR master.valid_from <= at_time) AND (master.valid_to IS NULL OR master.valid_to > at_time)
    JOIN bnpl.merchant_onboarding_consents mc ON mc.agreement_id=master.id AND mc.merchant_profile_id=profile.id
        AND mc.command_id::text=active.activation_evidence->>'master_consent_command_id'
        AND mc.document_sha256=master.document_sha256 AND mc.template_id=master.template_id AND mc.template_version=master.template_version
        AND mc.document_sha256=active.activation_evidence #>> '{master,DocumentSHA256}'
        AND mc.template_id::text=active.activation_evidence #>> '{master,TemplateID}'
        AND mc.template_version::text=active.activation_evidence #>> '{master,TemplateVersion}'
        AND mc.acknowledged_at <= at_time
    JOIN bnpl.agreements annex ON annex.acceptance_point_id=point.id AND annex.merchant_profile_id=profile.id
        AND annex.agreement_type='acceptance_point_commercial_annex' AND annex.master_agreement_id=master.id
        AND annex.party_snapshot=master.party_snapshot AND annex.status='active' AND annex.superseded_at IS NULL AND annex.governing_since <= at_time
        AND (annex.valid_from IS NULL OR annex.valid_from <= at_time) AND (annex.valid_to IS NULL OR annex.valid_to > at_time)
    JOIN bnpl.merchant_onboarding_consents ac ON ac.agreement_id=annex.id AND ac.merchant_profile_id=profile.id
        AND ac.actor_subject_id=mc.actor_subject_id AND ac.document_sha256=annex.document_sha256
        AND ac.template_id=annex.template_id AND ac.template_version=annex.template_version AND ac.acknowledged_at <= at_time
    JOIN bnpl.financing_plans fp ON fp.id::text=annex.terms_snapshot #>> '{merchant_terms,0,plan_id}' AND fp.status='active'
    JOIN bnpl.financing_plan_versions fv ON fv.plan_id=fp.id AND fv.version=fp.current_version
        AND fv.id::text=annex.terms_snapshot #>> '{merchant_terms,0,plan_version_id}' AND fv.published_at <= at_time
    JOIN LATERAL (
        SELECT h.revision,h.status FROM bnpl.merchant_point_eligibility_history h
        WHERE h.acceptance_point_id=point.id AND h.merchant_profile_id=profile.id AND h.financing_plan_id=fp.id
            AND h.financing_plan_version_id=fv.id AND h.channel='payment_link'
        ORDER BY h.revision DESC LIMIT 1
    ) approval ON approval.status='approved' AND approval.revision::text=annex.terms_snapshot->>'point_approval_revision'
    WHERE active.to_status='active' AND active.revision=security_revision AND active.occurred_at <= at_time
      AND profile.status IN ('active','pending_review') AND profile.commercial_status IN ('','ACTIVE')
      AND point.sales_channel_status='active' AND NOT bnpl.merchant_point_channel_held(point.external_merchant_id, point.external_sales_channel_id)
      AND COALESCE((active.activation_evidence->>'channel_suspension_generation')::bigint,0)
            = bnpl.merchant_point_channel_generation(point.external_merchant_id,point.external_sales_channel_id)
      AND annex.terms_snapshot #>> '{merchant_terms,0,purchase_channel}'='payment_link'
      AND NOT bnpl.point_plan_blocked(point.id,fp.id);
$body$;


-- A new local activation is tied to exact, currently effective consent and
-- independently approved point terms. The external observations are evidence,
-- not administrative approval and not a reservation at Financial Core.
CREATE OR REPLACE FUNCTION bnpl.guard_merchant_acceptance_point_lifecycle() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
DECLARE
    proof jsonb;
    plan_proof jsonb;
BEGIN
    IF TG_OP <> 'INSERT' THEN
        RAISE EXCEPTION 'point lifecycle history is immutable'
            USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_acceptance_point_lifecycle';
    END IF;
    PERFORM 1 FROM bnpl.merchant_profiles WHERE id = NEW.merchant_profile_id FOR NO KEY UPDATE;
    IF NOT EXISTS (
        SELECT 1 FROM bnpl.decisions d
        WHERE d.id = NEW.decision_id AND d.target_type = 'merchant_acceptance_point'
          AND d.target_id = NEW.acceptance_point_id AND d.actor_type = NEW.actor_type
          AND d.actor_id IS NOT DISTINCT FROM (CASE WHEN NEW.actor_type = 'system' THEN NULL ELSE NEW.actor_subject_id END)
          AND d.decided_at = NEW.occurred_at AND d.reason_codes = ARRAY[NEW.reason_code]
          AND d.policy_id = 'merchant-acceptance-point-lifecycle' AND d.policy_version = '1'
          AND ((NEW.to_status = 'active' AND d.type = 'eligibility' AND d.outcome = 'approved')
            OR (NEW.to_status = 'suspended' AND d.type = 'restriction' AND d.outcome = 'restricted')
            OR (NEW.to_status = 'pending_readiness' AND d.type = 'restriction' AND d.outcome = 'unrestricted')
            OR (NEW.to_status = 'terminated' AND d.type = 'membership' AND d.outcome = 'approved'))
    ) THEN
        RAISE EXCEPTION 'point lifecycle requires the exact governing Decision'
            USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_acceptance_point_lifecycle';
    END IF;
    IF NEW.to_status IN ('active', 'pending_readiness') AND EXISTS (
        SELECT 1 FROM bnpl.merchant_acceptance_points p
        WHERE p.id = NEW.acceptance_point_id AND bnpl.merchant_point_channel_held(p.external_merchant_id, p.external_sales_channel_id)
    ) THEN
        RAISE EXCEPTION 'administrative channel suspension prevents Point activation or resume'
            USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_acceptance_point_lifecycle';
    END IF;
    IF NEW.to_status <> 'active' OR NEW.activation_evidence IS NULL THEN
        RETURN NEW;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM bnpl.merchant_acceptance_points p
        WHERE p.id = NEW.acceptance_point_id
          AND COALESCE((NEW.activation_evidence->>'channel_suspension_generation')::bigint,0)
            = bnpl.merchant_point_channel_generation(p.external_merchant_id,p.external_sales_channel_id)
    ) THEN
        RAISE EXCEPTION 'point activation requires the current channel suspension generation'
            USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_acceptance_point_lifecycle';
    END IF;
    IF jsonb_typeof(NEW.activation_evidence->'plans') IS DISTINCT FROM 'array'
        OR jsonb_array_length(NEW.activation_evidence->'plans') = 0 THEN
        RAISE EXCEPTION 'point activation requires a nonempty plan bundle'
            USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_acceptance_point_lifecycle';
    END IF;
    IF EXISTS (
        SELECT 1 FROM jsonb_array_elements(NEW.activation_evidence->'plans') item
        GROUP BY item->>'plan_id' HAVING count(*) > 1 OR item->>'plan_id' IS NULL
    ) THEN
        RAISE EXCEPTION 'point activation requires independent unique plan proofs'
            USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_acceptance_point_lifecycle';
    END IF;
    -- An independent sibling approval is not authority to sell until its own Annex is effective.
    FOR plan_proof IN SELECT value FROM jsonb_array_elements(NEW.activation_evidence->'plans') LOOP
        proof := NEW.activation_evidence || jsonb_build_object(
            'annex', plan_proof->'annex',
            'annex_consent_command_id', plan_proof->'annex_consent_command_id',
            'plan_version_id', plan_proof->'plan_version_id',
            'approval_revision', plan_proof->'approval_revision',
            'commission_policy', plan_proof->'commission_policy',
            'settlement_policy', plan_proof->'settlement_policy'
        );
        IF NOT COALESCE(
            jsonb_typeof(proof->'merchant_reference_version') = 'number'
            AND proof->>'merchant_reference_version' ~ '^[1-9][0-9]{0,18}$'
            AND (proof->>'merchant_observed_at')::timestamptz > TIMESTAMPTZ '0001-01-01 00:00:00+00'
            AND (proof->>'merchant_observed_at')::timestamptz <= NEW.occurred_at + INTERVAL '1 microsecond'
            AND proof #>> '{settlement_destination,ID}' ~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
            AND proof #>> '{settlement_destination,ID}' <> '00000000-0000-0000-0000-000000000000'
            AND jsonb_typeof(proof #> '{settlement_destination,Version}') = 'number'
            AND proof #>> '{settlement_destination,Version}' ~ '^[1-9][0-9]{0,18}$'
            AND (proof #>> '{settlement_destination,ObservedAt}')::timestamptz > TIMESTAMPTZ '0001-01-01 00:00:00+00'
            AND (proof #>> '{settlement_destination,ObservedAt}')::timestamptz <= NEW.occurred_at + INTERVAL '1 microsecond',
            false
        ) OR NOT EXISTS (
            SELECT 1
            FROM bnpl.merchant_acceptance_points point
            JOIN bnpl.merchant_profiles profile ON profile.id = point.merchant_profile_id
            JOIN bnpl.merchant_onboarding_consents mc ON mc.command_id::text = proof->>'master_consent_command_id'
            JOIN bnpl.merchant_onboarding_consents ac ON ac.command_id::text = proof->>'annex_consent_command_id'
            JOIN bnpl.agreements master ON master.id = mc.agreement_id
            JOIN bnpl.agreements annex ON annex.id = ac.agreement_id
            JOIN bnpl.financing_plan_versions version ON version.id::text = proof->>'plan_version_id'
            JOIN bnpl.financing_plans plan ON plan.id = version.plan_id AND plan.current_version = version.version
            JOIN LATERAL (
                SELECT h.revision, h.status
                FROM bnpl.merchant_point_eligibility_history h
                WHERE h.acceptance_point_id = point.id AND h.merchant_profile_id = profile.id
                  AND h.financing_plan_id = plan.id AND h.financing_plan_version_id = version.id AND h.channel = 'payment_link'
                ORDER BY h.revision DESC LIMIT 1
            ) approval ON true
            WHERE point.id = NEW.acceptance_point_id AND point.merchant_profile_id = NEW.merchant_profile_id
              AND profile.status IN ('pending_review', 'active')
              AND (proof->>'merchant_reference_version')::numeric >= profile.aggregate_version
              AND point.external_merchant_id::text = proof #>> '{channel,ExternalMerchantID}'
              AND point.external_sales_channel_id = proof #>> '{channel,ID}'
              AND point.sales_channel_kind = proof #>> '{channel,Kind}'
              AND point.destination_revision = proof #>> '{channel,DestinationRevision}'
              AND proof #>> '{channel,Status}' = 'active' AND proof #>> '{channel,ReferenceVersion}' <> ''
              AND (proof #>> '{channel,ObservedAt}')::timestamptz >= point.observed_at
              AND (proof #>> '{channel,ObservedAt}')::timestamptz <= NEW.occurred_at + INTERVAL '1 microsecond'
              AND master.id::text = proof #>> '{master,ID}' AND annex.id::text = proof #>> '{annex,ID}'
              AND master.agreement_type = 'merchant_master' AND annex.agreement_type = 'acceptance_point_commercial_annex'
              AND master.merchant_profile_id = profile.id AND annex.merchant_profile_id = profile.id
              AND master.acceptance_point_id IS NULL AND annex.acceptance_point_id = point.id
              AND annex.master_agreement_id = master.id AND annex.party_snapshot = master.party_snapshot
              AND mc.merchant_profile_id = profile.id AND ac.merchant_profile_id = profile.id
              AND mc.actor_subject_id = ac.actor_subject_id
              AND mc.template_id = master.template_id AND mc.template_version = master.template_version
              AND mc.document_sha256 = master.document_sha256
              AND ac.template_id = annex.template_id AND ac.template_version = annex.template_version
              AND ac.document_sha256 = annex.document_sha256
              AND mc.template_id::text = proof #>> '{master,TemplateID}'
              AND to_jsonb(mc.template_version) = proof #> '{master,TemplateVersion}'
              AND mc.document_sha256 = proof #>> '{master,DocumentSHA256}'
              AND ac.template_id::text = proof #>> '{annex,TemplateID}'
              AND to_jsonb(ac.template_version) = proof #> '{annex,TemplateVersion}'
              AND ac.document_sha256 = proof #>> '{annex,DocumentSHA256}'
              AND mc.acknowledged_at <= NEW.occurred_at AND ac.acknowledged_at <= NEW.occurred_at
              AND master.status = 'active' AND annex.status = 'active'
              AND master.governing_since <= NEW.occurred_at AND annex.governing_since <= NEW.occurred_at
              AND master.superseded_at IS NULL AND annex.superseded_at IS NULL
              AND (master.valid_from IS NULL OR master.valid_from <= NEW.occurred_at)
              AND (annex.valid_from IS NULL OR annex.valid_from <= NEW.occurred_at)
              AND (master.valid_to IS NULL OR master.valid_to > NEW.occurred_at)
              AND (annex.valid_to IS NULL OR annex.valid_to > NEW.occurred_at)
              AND plan.id::text = plan_proof->>'plan_id' AND plan.status = 'active' AND version.published_at <= NEW.occurred_at
              AND approval.status = 'approved' AND to_jsonb(approval.revision) = proof->'approval_revision'
              AND approval.revision::text = annex.terms_snapshot->>'point_approval_revision'
              AND plan.id::text = annex.terms_snapshot #>> '{merchant_terms,0,plan_id}'
              AND version.id::text = annex.terms_snapshot #>> '{merchant_terms,0,plan_version_id}'
              AND annex.terms_snapshot #>> '{merchant_terms,0,purchase_channel}' = 'payment_link'
              AND annex.terms_snapshot #> '{merchant_terms,0,point_purchase_limits}' = plan_proof->'accepted_purchase_limits'
              AND jsonb_typeof(plan_proof->'current_purchase_limits') = 'object'
            FOR SHARE OF master, annex, plan
        ) OR EXISTS (
            SELECT 1
            FROM (VALUES ('merchant_commission', proof->'commission_policy'),
                         ('merchant_settlement', proof->'settlement_policy'),
                         ('merchant_provisioning', plan_proof #> '{current_purchase_limits,provisioning_policy}')) AS ref(family, policy)
            WHERE NOT EXISTS (
                SELECT 1 FROM bnpl.policy_assignments assignment
                JOIN bnpl.policy_versions version ON version.id = assignment.managed_version_id
                WHERE ((ref.family = 'merchant_provisioning' AND assignment.subject_type = 'global' AND assignment.subject_id = '*')
                    OR (ref.family <> 'merchant_provisioning' AND (
                        (assignment.subject_type = 'merchant_acceptance_point' AND assignment.subject_id = NEW.acceptance_point_id::text)
                        OR (assignment.subject_type = 'merchant_profile' AND assignment.subject_id = NEW.merchant_profile_id::text)
                        OR (assignment.subject_type = 'sales_channel_type' AND assignment.subject_id = proof #>> '{channel,Kind}')
                        OR (assignment.subject_type = 'global' AND assignment.subject_id = '*')
                    )))
                  AND assignment.policy_family = ref.family AND assignment.policy_id = ref.policy->>'id'
                  AND assignment.policy_version = ref.policy->>'version'
                  AND assignment.valid_from <= NEW.occurred_at
                  AND (assignment.valid_until IS NULL OR assignment.valid_until > NEW.occurred_at)
                  AND version.published_at <= NEW.occurred_at
                  AND (ref.family <> 'merchant_provisioning' OR (
                      plan_proof #>> '{current_purchase_limits,currency}' = 'IRR'
                      AND plan_proof #> '{current_purchase_limits,max_purchase_amount_minor}' = version.configuration->'max_amount_minor'
                      AND plan_proof #> '{current_purchase_limits,max_repayment_tenure_months}' = version.configuration->'max_tenure_months'
                      AND plan_proof #> '{current_purchase_limits,enable_installments}' = version.configuration->'enable_installments'
                      AND plan_proof #> '{current_purchase_limits,enable_monthly}' = version.configuration->'enable_monthly'
                  ))
            )
        ) THEN
            RAISE EXCEPTION 'point activation requires exact approved and accepted evidence'
                USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_acceptance_point_lifecycle';
        END IF;
    END LOOP;
    RETURN NEW;
END;
$body$;

CREATE TRIGGER guard_merchant_acceptance_point_lifecycle BEFORE INSERT OR UPDATE OR DELETE
ON merchant_acceptance_point_lifecycle FOR EACH ROW EXECUTE FUNCTION bnpl.guard_merchant_acceptance_point_lifecycle();

-- Multi-signer acceptances: one row per authorized signer on an agreement.
CREATE TABLE agreement_acceptances (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    agreement_id uuid NOT NULL REFERENCES agreements (id),
    signer_subject_id uuid NOT NULL,
    signing_authority_id uuid NOT NULL REFERENCES signing_authorities (id),
    document_sha256 text NOT NULL,
    template_version integer NOT NULL,
    accepted_at timestamptz NOT NULL DEFAULT now(),
    evidence jsonb NOT NULL DEFAULT '{}'::jsonb,
    CONSTRAINT uq_agreement_acceptances_signer UNIQUE (agreement_id, signer_subject_id),
    CONSTRAINT chk_agreement_acceptances_sha CHECK (document_sha256 ~ '^[0-9a-f]{64}$')
);

ALTER TABLE agreements ADD CONSTRAINT fk_agreements_published_version_identity
FOREIGN KEY (template_id, template_version) REFERENCES agreement_template_versions (template_id, version);

CREATE INDEX idx_agreement_acceptances_agreement ON agreement_acceptances (agreement_id);

-- The published template, issued legal material, and acceptance identity form
-- an immutable contract record. Lifecycle-only columns are governed separately.
CREATE OR REPLACE FUNCTION bnpl.guard_agreement_legal_record() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM bnpl.agreement_template_versions v
        JOIN bnpl.agreement_templates t ON t.id = v.template_id
        WHERE v.template_id = NEW.template_id AND v.version = NEW.template_version
          AND v.published_at IS NOT NULL AND t.agreement_type = NEW.agreement_type
    ) THEN
        RAISE EXCEPTION 'agreement requires a matching published template version' USING ERRCODE = '23514';
    END IF;

    IF NEW.agreement_type IN ('merchant_cooperation', 'merchant_master', 'acceptance_point_commercial_annex') THEN
        IF NEW.party_type <> 'merchant' OR NEW.guaranteed_limit_minor <> 0 THEN
            RAISE EXCEPTION 'invalid merchant agreement party or guarantee limit' USING ERRCODE = '23514';
        END IF;
    ELSIF NEW.party_type <> 'business_partner' OR NEW.guaranteed_limit_minor <= 0 THEN
        RAISE EXCEPTION 'invalid organizational guarantee party or limit' USING ERRCODE = '23514';
    END IF;

    IF (NEW.document_storage_key = '') <> (NEW.document_sha256 = '')
       OR (NEW.status IN ('pending_acceptance', 'active', 'suspended', 'expired')
           AND (NEW.document_storage_key = '' OR NEW.document_content_type <> 'application/pdf')) THEN
        RAISE EXCEPTION 'issued agreement requires exact PDF evidence' USING ERRCODE = '23514';
    END IF;

    IF TG_OP = 'INSERT' THEN
        IF NEW.status NOT IN ('draft', 'pending_acceptance') THEN
            RAISE EXCEPTION 'agreement must start before activation' USING ERRCODE = '23514';
        END IF;

        IF NEW.agreement_type = 'acceptance_point_commercial_annex'
           AND (NEW.status <> 'draft' OR NEW.document_storage_key <> '') THEN
            RAISE EXCEPTION 'point Annex must start as a draft without a document' USING ERRCODE = '23514';
        END IF;

        -- An optional Annex scheduling origin must identify the exact sealed application and Point.
        IF NEW.onboarding_origin_draft_id IS NOT NULL AND NOT EXISTS (
            SELECT 1 FROM bnpl.merchant_onboarding_drafts d
            JOIN bnpl.merchant_profiles p ON p.external_merchant_id = d.external_merchant_id
            JOIN bnpl.merchant_acceptance_points point ON point.merchant_profile_id = p.id
                AND point.external_merchant_id = p.external_merchant_id
            WHERE d.id = NEW.onboarding_origin_draft_id AND d.revision = NEW.onboarding_origin_draft_revision
              AND d.sealed_at IS NOT NULL AND p.id = NEW.merchant_profile_id AND point.id = NEW.acceptance_point_id
              AND d.selected_channel_id = point.external_sales_channel_id
              AND d.submission_snapshot #>> '{Channel,Kind}' = point.sales_channel_kind
              AND d.submission_snapshot #>> '{Channel,DestinationRevision}' = point.destination_revision
        ) THEN
            RAISE EXCEPTION 'Annex origin requires the exact sealed application and Point' USING ERRCODE = '23514';
        END IF;

        IF NEW.agreement_type = 'merchant_master' AND NEW.generation_command_id IS NOT NULL THEN
            IF NEW.status <> 'draft' OR NEW.document_storage_key <> '' OR NEW.document_sha256 <> '' THEN
                RAISE EXCEPTION 'master agreement must start as a reservation without a document' USING ERRCODE = '23514';
            END IF;

            -- A sealed draft is immutable, including its selected revision.
            IF NOT EXISTS (
                SELECT 1 FROM bnpl.merchant_onboarding_drafts d
                JOIN bnpl.merchant_profiles p ON p.external_merchant_id = d.external_merchant_id
                WHERE p.id = NEW.merchant_profile_id AND d.sealed_at IS NOT NULL
                  AND d.id::text = NEW.terms_snapshot ->> 'onboarding_draft_id'
                  AND d.revision::text = NEW.terms_snapshot ->> 'onboarding_draft_revision'
                  AND p.external_merchant_id::text = NEW.party_snapshot #>> '{counterparty,merchant_legal,external_merchant_id}'
            ) THEN
                RAISE EXCEPTION 'master reservation requires the exact sealed merchant onboarding draft' USING ERRCODE = '23514';
            END IF;
        END IF;

        RETURN NEW;
    END IF;

    IF (to_jsonb(NEW) -> 'generation_command_id') IS DISTINCT FROM (to_jsonb(OLD) -> 'generation_command_id')
       OR (to_jsonb(NEW) -> 'generation_fingerprint') IS DISTINCT FROM (to_jsonb(OLD) -> 'generation_fingerprint') THEN
        RAISE EXCEPTION 'agreement generation identity is immutable' USING ERRCODE = '23514';
    END IF;

    IF OLD.status <> 'draft' OR OLD.document_storage_key <> ''
       OR OLD.agreement_type = 'acceptance_point_commercial_annex'
       OR (to_jsonb(OLD) ->> 'generation_command_id') IS NOT NULL THEN
        IF (to_jsonb(NEW) - ARRAY['status', 'updated_at', 'last_decision_id', 'governing_since', 'superseded_at',
                                  'document_storage_key', 'document_sha256', 'document_content_type', 'master_agreement_type'])
           IS DISTINCT FROM
           (to_jsonb(OLD) - ARRAY['status', 'updated_at', 'last_decision_id', 'governing_since', 'superseded_at',
                                  'document_storage_key', 'document_sha256', 'document_content_type', 'master_agreement_type']) THEN
            RAISE EXCEPTION 'issued agreement legal material is immutable' USING ERRCODE = '23514';
        END IF;
    END IF;

    IF OLD.document_storage_key <> ''
       AND (NEW.document_storage_key, NEW.document_sha256, NEW.document_content_type)
            IS DISTINCT FROM (OLD.document_storage_key, OLD.document_sha256, OLD.document_content_type) THEN
        RAISE EXCEPTION 'issued agreement PDF reference is immutable' USING ERRCODE = '23514';
    END IF;

    IF NEW.agreement_type = 'acceptance_point_commercial_annex'
       AND (NEW.document_storage_key IS DISTINCT FROM OLD.document_storage_key OR NEW.status = 'pending_acceptance'
            OR (NEW.status = 'active' AND OLD.status = 'pending_acceptance')) THEN
        IF jsonb_typeof(NEW.terms_snapshot->'merchant_terms') IS DISTINCT FROM 'array'
           OR jsonb_array_length(NEW.terms_snapshot->'merchant_terms') <> 1
           OR NEW.terms_snapshot #>> '{merchant_terms,0,purchase_channel}' IS DISTINCT FROM 'payment_link'
           OR NOT EXISTS (
                SELECT 1 FROM bnpl.agreements m
                WHERE m.id = NEW.master_agreement_id AND m.merchant_profile_id = NEW.merchant_profile_id
                  AND m.agreement_type = 'merchant_master' AND m.status = 'active' AND m.governing_since <= NEW.updated_at
                  AND m.superseded_at IS NULL AND (m.valid_from IS NULL OR m.valid_from <= NEW.updated_at)
                  AND (m.valid_to IS NULL OR m.valid_to > NEW.updated_at)
                  AND NEW.party_snapshot = m.party_snapshot
           )
           OR (SELECT COALESCE(e.to_status, p.status)
                FROM bnpl.merchant_acceptance_points p
                LEFT JOIN LATERAL (
                    SELECT x.to_status FROM bnpl.merchant_acceptance_point_lifecycle x
                    WHERE x.acceptance_point_id = p.id ORDER BY x.revision DESC LIMIT 1
                ) e ON true
                WHERE p.id = NEW.acceptance_point_id AND p.merchant_profile_id = NEW.merchant_profile_id
           ) IN ('pending_readiness', 'active') IS NOT TRUE
           OR NOT EXISTS (
                SELECT 1 FROM bnpl.financing_plans p
                JOIN bnpl.financing_plan_versions v ON v.plan_id = p.id AND v.version = p.current_version
                JOIN LATERAL (
                    SELECT h.revision, h.status FROM bnpl.merchant_point_eligibility_history h
                    WHERE h.acceptance_point_id = NEW.acceptance_point_id AND h.merchant_profile_id = NEW.merchant_profile_id
                      AND h.financing_plan_id = p.id AND h.financing_plan_version_id = v.id AND h.channel = 'payment_link'
                    ORDER BY h.revision DESC LIMIT 1
                ) grant_history ON true
                WHERE p.id::text = NEW.terms_snapshot #>> '{merchant_terms,0,plan_id}'
                  AND v.id::text = NEW.terms_snapshot #>> '{merchant_terms,0,plan_version_id}'
                  AND p.status = 'active' AND v.published_at <= NEW.updated_at
                  AND grant_history.status = 'approved'
                  AND grant_history.revision::text = NEW.terms_snapshot->>'point_approval_revision'
           ) THEN
            RAISE EXCEPTION 'point Annex issuance requires current exact Master and point eligibility'
                USING ERRCODE = '23514', CONSTRAINT = 'point_annex_issuance_evidence';
        END IF;
    END IF;

    IF OLD.status <> NEW.status AND NOT (
        (OLD.status = 'draft' AND NEW.status IN ('pending_acceptance', 'terminated')) OR
        (OLD.status = 'pending_acceptance' AND NEW.status IN ('active', 'terminated')) OR
        (OLD.status = 'active' AND NEW.status IN ('suspended', 'expired', 'terminated', 'superseded')) OR
        (OLD.status = 'suspended' AND NEW.status IN ('active', 'expired', 'terminated', 'superseded'))
    ) THEN
        RAISE EXCEPTION 'invalid agreement lifecycle transition' USING ERRCODE = '23514';
    END IF;

    IF OLD.status <> NEW.status AND NEW.status = 'active' THEN
        IF NEW.agreement_type IN ('merchant_master', 'acceptance_point_commercial_annex') THEN
            IF NOT EXISTS (
                SELECT 1 FROM bnpl.merchant_onboarding_consents c
                JOIN bnpl.decisions d ON d.id = NEW.last_decision_id
                WHERE c.agreement_id = NEW.id AND c.merchant_profile_id = NEW.merchant_profile_id
                  AND c.template_id = NEW.template_id AND c.template_version = NEW.template_version
                  AND c.document_sha256 = NEW.document_sha256 AND c.acknowledged_at <= NEW.updated_at
                  AND c.actor_subject_id::text = NEW.party_snapshot #>> '{counterparty,merchant_legal,subject_id}'
                  AND d.target_type = 'agreement' AND d.target_id = NEW.id AND d.type = 'eligibility'
                  AND d.outcome = 'approved'
                  AND (
                    (d.actor_type = 'admin' AND d.actor_id <> c.actor_subject_id)
                    OR (
                        NEW.agreement_type = 'merchant_master' AND NEW.generation_command_id IS NOT NULL
                        AND d.actor_type = 'system' AND d.actor_id IS NOT NULL
                        AND d.policy_id = 'agreement' AND d.policy_version = 'v1'
                        AND EXISTS (
                            SELECT 1 FROM bnpl.admin_command_receipts ar
                            WHERE ar.command_id = d.id
                              AND ar.operation = 'agreement.merchant_master.auto_policy_authorization.v1'
                              AND ar.result ->> 'agreement_id' = NEW.id::text
                              AND ar.result ->> 'merchant_profile_id' = NEW.merchant_profile_id::text
                              AND ar.result ->> 'decision_id' = d.id::text
                              AND ar.result ->> 'consent_command_id' = c.command_id::text
                              AND ar.result ->> 'generation_command_id' = NEW.generation_command_id::text
                              AND ar.result ->> 'template_id' = NEW.template_id::text
                              AND ar.result ->> 'template_version' = NEW.template_version::text
                              AND ar.result ->> 'document_sha256' = NEW.document_sha256
                              AND ar.result ->> 'actor_subject_id' = d.actor_id::text
                              AND ar.result ->> 'merchant_version' ~ '^[1-9][0-9]*$'
                              AND COALESCE(ar.result ->> 'tenant_id', '') <> ''
                              AND COALESCE(ar.result ->> 'context_id', '') <> ''
                              AND d.idempotency_key = 'agreement:agreement.merchant_master.auto_activate.v1:'
                                || NEW.id::text || ':' || (ar.result ->> 'activation_command_id')
                        )
                    )
                    OR (
                        NEW.agreement_type = 'acceptance_point_commercial_annex'
                        AND d.actor_type = 'system' AND d.actor_id IS NOT NULL
                        AND d.policy_id = 'agreement' AND d.policy_version = 'v1'
                        AND EXISTS (
                            SELECT 1 FROM bnpl.admin_command_receipts ar
                            JOIN bnpl.admin_command_receipts r
                              ON r.command_id = CASE
                                WHEN ar.result ->> 'reservation_receipt_id' ~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
                                THEN (ar.result ->> 'reservation_receipt_id')::uuid
                                ELSE NULL
                              END
                             AND r.operation = 'agreement.point_annex.auto_reservation_evidence.v1'
                             AND r.result = ar.result -> 'reservation'
                            WHERE ar.command_id = d.id
                              AND ar.operation = 'agreement.point_annex.auto_policy_authorization.v1'
                              AND r.result ->> 'agreement_id' = NEW.id::text
                              AND r.result #>> '{scope,MerchantProfileID}' = NEW.merchant_profile_id::text
                              AND r.result #>> '{scope,AcceptancePointID}' = NEW.acceptance_point_id::text
                              AND r.result #>> '{scope,PlanID}' = NEW.terms_snapshot #>> '{merchant_terms,0,plan_id}'
                              AND r.result #>> '{scope,PlanVersionID}' = NEW.terms_snapshot #>> '{merchant_terms,0,plan_version_id}'
                              AND r.result ->> 'approval_revision' = NEW.terms_snapshot ->> 'point_approval_revision'
                              AND r.result ->> 'master_id' = NEW.master_agreement_id::text
                              AND r.result ->> 'template_id' = NEW.template_id::text
                              AND r.result ->> 'template_version' = NEW.template_version::text
                              AND r.result ->> 'creator' = NEW.created_by::text
                              AND ar.result ->> 'decision_id' = d.id::text
                              AND ar.result ->> 'consent_command_id' = c.command_id::text
                              AND ar.result ->> 'document_sha256' = NEW.document_sha256
                              AND ar.result ->> 'actor_subject_id' = d.actor_id::text
                              AND ar.result ->> 'merchant_version' ~ '^[1-9][0-9]*$'
                              AND COALESCE(ar.result ->> 'tenant_id', '') <> ''
                              AND COALESCE(ar.result ->> 'context_id', '') <> ''
                              AND d.idempotency_key = 'agreement:agreement.point_annex.auto_activate.v1:'
                                || NEW.id::text || ':' || (ar.result ->> 'activation_command_id')
                        )
                    )
                  )
                  AND d.decided_at = NEW.updated_at AND 'AGREEMENT_ACTIVATED' = ANY(d.reason_codes)
            ) THEN
                RAISE EXCEPTION 'V1 activation requires verified consent and an independent decision' USING ERRCODE = '23514';
            END IF;
        ELSIF (
            SELECT count(*) FROM bnpl.agreement_acceptances a
            WHERE a.agreement_id = NEW.id AND a.document_sha256 = NEW.document_sha256
              AND a.template_version = NEW.template_version
        ) < NEW.required_acceptance_count THEN
            RAISE EXCEPTION 'agreement activation requires all acceptances' USING ERRCODE = '23514';
        END IF;
    END IF;

    RETURN NEW;
END;
$body$;

CREATE TRIGGER guard_agreement_legal_record BEFORE INSERT OR UPDATE ON agreements
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_agreement_legal_record();

CREATE OR REPLACE FUNCTION bnpl.guard_agreement_acceptance_insert() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
DECLARE
    issued bnpl.agreements%ROWTYPE;
    authority bnpl.signing_authorities%ROWTYPE;
BEGIN
    -- Same row order as the service: governing party/Agreement, then Authority.
    SELECT * INTO issued FROM bnpl.agreements WHERE id = NEW.agreement_id FOR UPDATE;
    IF NOT FOUND OR issued.status <> 'pending_acceptance'
      OR issued.document_storage_key = '' OR issued.document_sha256 <> NEW.document_sha256
      OR issued.template_version <> NEW.template_version THEN
        RAISE EXCEPTION 'acceptance must identify an issued agreement and exact document' USING ERRCODE = '23514';
    END IF;

    IF issued.agreement_type IN ('merchant_master', 'acceptance_point_commercial_annex') THEN
        RAISE EXCEPTION 'V1 agreements cannot use legacy signature acceptance' USING ERRCODE = '23514';
    END IF;

    SELECT * INTO authority FROM bnpl.signing_authorities WHERE id = NEW.signing_authority_id FOR UPDATE;
    IF NOT FOUND OR authority.subject_id <> NEW.signer_subject_id OR authority.party_type <> issued.party_type
      OR authority.party_id <> COALESCE(issued.merchant_profile_id, issued.business_partner_id)
      OR authority.status <> 'approved' OR NEW.accepted_at < authority.valid_from
      OR (authority.valid_to IS NOT NULL AND NEW.accepted_at >= authority.valid_to) THEN
        RAISE EXCEPTION 'acceptance requires authority for the exact signer and party' USING ERRCODE = '23514';
    END IF;

    IF authority.scope ->> 'version' IS DISTINCT FROM '1'
       OR authority.scope ->> 'agreement_type' IS DISTINCT FROM issued.agreement_type
       OR authority.reviewed_at IS NULL OR authority.reviewed_at > NEW.accepted_at THEN
        RAISE EXCEPTION 'acceptance requires a verified authority scope' USING ERRCODE = '23514';
    END IF;

    IF (authority.scope ? 'minimum_signers' AND
        (authority.scope ->> 'minimum_signers')::integer > issued.required_acceptance_count)
       OR (issued.agreement_type = 'organizational_credit_guarantee' AND (
         authority.scope ->> 'currency' IS DISTINCT FROM issued.guaranteed_limit_currency
         OR (authority.scope ? 'max_amount_minor' AND
             (authority.scope ->> 'max_amount_minor')::numeric < issued.guaranteed_limit_minor)
       )) THEN
        RAISE EXCEPTION 'acceptance exceeds the verified authority scope' USING ERRCODE = '23514';
    END IF;

    RETURN NEW;
END;
$body$;

CREATE TRIGGER guard_agreement_acceptance_insert BEFORE INSERT ON agreement_acceptances
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_agreement_acceptance_insert();


-- -----------------------------------------------------------------------------
-- Merchant Outlets
-- -----------------------------------------------------------------------------
-- Merchant selling points that may be physical, virtual, or both (presence model).
-- Financing is inherited from merchant_profiles; outlets do not carry financial overrides.
-- BNPL status is independent from Merchant Service commercial/operational status.
CREATE TABLE IF NOT EXISTS merchant_outlets (
    -- Unique outlet identifier assigned by the database.
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Internal parent merchant profile FK.
    merchant_profile_id uuid NOT NULL,
    -- Parent merchant identity (external natural key).
    external_merchant_id uuid NOT NULL,
    -- External Merchant Service outlet identity.
    external_outlet_id uuid NOT NULL UNIQUE,
    -- Merchant-owned display name projection for panel/ops (from Reference).
    display_name text NOT NULL DEFAULT '',
    -- Current lifecycle state of the outlet's BNPL participation (BNPL-owned).
    status text NOT NULL,
    -- Merchant-owned commercial/operational status projected from Reference.
    commercial_status text NOT NULL DEFAULT '',
    -- Sales-surface capabilities: PHYSICAL and/or VIRTUAL (jsonb string array).
    presences jsonb NOT NULL DEFAULT '[]'::jsonb,
    -- Merchant-owned projection; never use this as a positive admission decision.
    order_preparation_only boolean NOT NULL DEFAULT false,
    -- Regulatory jurisdiction governing this outlet's BNPL activity.
    jurisdiction text NOT NULL,
    -- Merchant Reference aggregate_version last applied to this projection (0 = unset).
    aggregate_version bigint NOT NULL DEFAULT 0,
    -- Creation and update timestamps.
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT fk_merchant_outlets_merchant_profile FOREIGN KEY (merchant_profile_id, external_merchant_id)
    REFERENCES merchant_profiles (id, external_merchant_id),
    CONSTRAINT uq_merchant_outlets_merchant_external UNIQUE (merchant_profile_id, external_outlet_id),
    -- Composite parent keys: child tables reference (outlet, merchant) pairs so
    -- an outlet can never be combined with a merchant that does not own it.
    CONSTRAINT uq_merchant_outlets_id_merchant_profile UNIQUE (id, merchant_profile_id),
    CONSTRAINT uq_merchant_outlets_id_external_merchant UNIQUE (id, external_merchant_id),
    CONSTRAINT uq_merchant_outlets_id_external_outlet UNIQUE (id, external_outlet_id),
    CONSTRAINT chk_merchant_outlets_status CHECK (
        status IN ('pending_review', 'active', 'deactivated', 'suspended', 'terminated')
    ),
    CONSTRAINT chk_merchant_outlets_commercial_status CHECK (
        commercial_status IN ('', 'ACTIVE', 'INACTIVE', 'SUSPENDED', 'CLOSED')
    ),
    CONSTRAINT chk_merchant_outlets_jurisdiction CHECK (jurisdiction IN ('IR')),
    CONSTRAINT chk_merchant_outlets_aggregate_version CHECK (aggregate_version >= 0),
    CONSTRAINT chk_merchant_outlets_presences CHECK (
        jsonb_typeof(presences) = 'array'
        AND jsonb_array_length(presences) >= 1
        AND presences <@ '["PHYSICAL", "VIRTUAL"]'::jsonb
    )
);

-- Lookup of outlets by parent merchant.
CREATE INDEX IF NOT EXISTS idx_merchant_outlets_merchant_id ON merchant_outlets (external_merchant_id);

CREATE INDEX IF NOT EXISTS idx_merchant_outlets_merchant_profile_id ON merchant_outlets (merchant_profile_id);

COMMENT ON COLUMN merchant_outlets.presences IS 'Outlet sales-surface capabilities: PHYSICAL and/or VIRTUAL. Not an exclusive type.';

-- -----------------------------------------------------------------------------
-- Merchant POS Terminals
-- -----------------------------------------------------------------------------
-- Maps external POS/GPS device identities to outlets with PHYSICAL presence.
CREATE TABLE IF NOT EXISTS merchant_pos_terminals (
    -- Internal mapping identifier assigned by the database.
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Outlet that owns this POS/GPS device mapping.
    merchant_outlet_id uuid NOT NULL REFERENCES merchant_outlets (id),
    -- External POS/GPS terminal identity supplied by physical checkout clients.
    -- Merchant ownership is derived exclusively through merchant_outlet_id; this
    -- table carries no merchant column that could disagree with the outlet.
    external_pos_gps_id uuid NOT NULL UNIQUE,
    -- Disabled mappings cannot be used to resolve a checkout source.
    enabled boolean NOT NULL DEFAULT TRUE,
    -- Creation and update timestamps.
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- Supports listing or managing all POS devices owned by one outlet.
CREATE INDEX IF NOT EXISTS idx_merchant_pos_terminals_outlet_id ON merchant_pos_terminals (merchant_outlet_id);

-- -----------------------------------------------------------------------------
-- Credit Accounts
-- -----------------------------------------------------------------------------
-- One operational BNPL credit account exists per legal person/currency/credit_kind.
-- Pay-in-four and pay-next-month capacity never share a row. Each stores
-- current governed capacity plus committed outstanding principal exposure.
-- It is not a cash balance or financial ledger; Financial Core remains the
-- authority for payment and money-movement facts.
CREATE TABLE IF NOT EXISTS credit_accounts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- The immutable account that originally obtained this credit; retained for
    -- audit and the credit-limit Decision. Other enrolled accounts share it.
    customer_id uuid NOT NULL REFERENCES customer_profiles (id),
    credit_owner_id uuid NOT NULL REFERENCES credit_owners (id),
    currency text NOT NULL,
    -- Independently governed financing product for this capacity/exposure row.
    -- Pay-in-four and pay-next-month never share one account balance.
    credit_kind text NOT NULL DEFAULT 'pay_in_installments',
    credit_scope text NOT NULL,
    scope_generation bigint NOT NULL CHECK (scope_generation > 0),
    membership_id uuid NULL,
    limit_amount_minor bigint NOT NULL DEFAULT 0,
    exposure_amount_minor bigint NOT NULL DEFAULT 0,
    status text NOT NULL,
    -- Decision that established the current limit state. Historical changes
    -- are retained in credit_transactions rather than versioned limit rows.
    last_limit_decision_id uuid NULL REFERENCES decisions (id),
    effective_from timestamptz NOT NULL,
    expires_at timestamptz NULL,
    revoked_at timestamptz NULL,
    version bigint NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT uq_credit_accounts_owner_gen_currency_kind UNIQUE (
        credit_owner_id, scope_generation, currency, credit_kind
    ),
    CONSTRAINT fk_credit_accounts_membership_owner FOREIGN KEY (membership_id, credit_owner_id)
    REFERENCES business_partner_memberships (id, credit_owner_id),
    CONSTRAINT chk_credit_accounts_scope_identity CHECK (
        (credit_scope = 'personal' AND membership_id IS NULL)
        OR (credit_scope = 'organizational' AND membership_id IS NOT NULL)
    ),
    CONSTRAINT uq_credit_accounts_id_owner UNIQUE (id, credit_owner_id),
    CONSTRAINT uq_credit_accounts_id_owner_currency UNIQUE (id, credit_owner_id, currency),
    CONSTRAINT fk_credit_accounts_origin_owner FOREIGN KEY (
        customer_id, credit_owner_id
    ) REFERENCES customer_profiles (id, credit_owner_id),
    CONSTRAINT fk_credit_accounts_credit_kind FOREIGN KEY (credit_kind) REFERENCES credit_kinds (code),
    CONSTRAINT chk_credit_accounts_status CHECK (status IN ('active', 'expired', 'revoked')),
    CONSTRAINT chk_credit_accounts_amounts CHECK (limit_amount_minor >= 0 AND exposure_amount_minor >= 0),
    CONSTRAINT chk_credit_accounts_currency CHECK (currency IN ('IRR', 'EUR', 'USD')),
    CONSTRAINT chk_credit_accounts_version CHECK (version > 0)
);

CREATE INDEX IF NOT EXISTS idx_credit_accounts_last_limit_decision_id ON credit_accounts (last_limit_decision_id)
WHERE
last_limit_decision_id IS NOT NULL;

-- Match inherited sponsorship and currency without scanning unrelated owners
-- or trusting the owner's mutable current membership pointer.
CREATE INDEX IF NOT EXISTS idx_credit_accounts_guarantee_membership_currency
ON credit_accounts (membership_id, currency)
WHERE credit_scope = 'organizational';

-- Credit account creator cannot spoof a different legal-person owner.
CREATE OR REPLACE FUNCTION bnpl.set_credit_account_owner() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
DECLARE
    actual_owner uuid;
    owner_scope text;
    owner_generation bigint;
    owner_membership uuid;
    membership_status text;
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF OLD.credit_owner_id IS DISTINCT FROM NEW.credit_owner_id OR OLD.customer_id IS DISTINCT FROM NEW.customer_id THEN
            RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'credit_account_owner_immutable', MESSAGE = 'Credit account owner and origin are immutable';
        END IF;
        IF OLD.scope_generation IS DISTINCT FROM NEW.scope_generation OR OLD.credit_scope IS DISTINCT FROM NEW.credit_scope
            OR OLD.membership_id IS DISTINCT FROM NEW.membership_id OR OLD.credit_kind IS DISTINCT FROM NEW.credit_kind
            OR OLD.currency IS DISTINCT FROM NEW.currency THEN
            RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'credit_account_scope_immutable',
                MESSAGE = 'Credit account period, product and currency are immutable';
        END IF;
        IF NEW.status='active' AND (OLD.status IS DISTINCT FROM NEW.status
            OR OLD.last_limit_decision_id IS DISTINCT FROM NEW.last_limit_decision_id
            OR OLD.limit_amount_minor IS DISTINCT FROM NEW.limit_amount_minor
            OR OLD.effective_from IS DISTINCT FROM NEW.effective_from OR OLD.expires_at IS DISTINCT FROM NEW.expires_at)
            AND NOT EXISTS (SELECT 1 FROM credit_owners WHERE id=NEW.credit_owner_id
                AND scope_generation=NEW.scope_generation) THEN
            RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'credit_account_historical_limit',
                MESSAGE = 'Historical credit account cannot grant a new limit';
        END IF;
        RETURN NEW;
    END IF;
    SELECT credit_owner_id INTO STRICT actual_owner FROM customer_profiles WHERE id = NEW.customer_id;
    IF NEW.credit_owner_id IS NOT NULL AND NEW.credit_owner_id <> actual_owner THEN
        RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'credit_account_owner_mismatch', MESSAGE = 'Credit account origin has another legal-person owner';
    END IF;
    SELECT COALESCE(credit_scope,'personal'), scope_generation, open_membership_id
    INTO STRICT owner_scope, owner_generation, owner_membership FROM credit_owners
    WHERE id=actual_owner FOR UPDATE;
    IF (NEW.credit_scope IS NOT NULL AND NEW.credit_scope <> owner_scope)
       OR (NEW.scope_generation IS NOT NULL AND NEW.scope_generation <> owner_generation)
       OR (NEW.membership_id IS NOT NULL AND (owner_scope <> 'organizational'
            OR NEW.membership_id IS DISTINCT FROM owner_membership)) THEN
        RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'credit_account_scope_mismatch',
            MESSAGE = 'Credit account must belong to the current credit generation';
    END IF;
    IF owner_scope = 'organizational' THEN
        SELECT status INTO membership_status FROM business_partner_memberships
            WHERE id=owner_membership AND credit_owner_id=actual_owner;
        IF membership_status IS DISTINCT FROM 'active' THEN
            RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'credit_account_membership_not_active',
                MESSAGE = 'New organizational credit requires active membership';
        END IF;
    ELSIF owner_membership IS NOT NULL THEN
        RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'credit_account_membership_pending',
            MESSAGE = 'New personal credit requires no open membership';
    END IF;
    NEW.credit_owner_id := actual_owner;
    NEW.credit_scope := owner_scope;
    NEW.scope_generation := owner_generation;
    NEW.membership_id := CASE WHEN owner_scope='organizational' THEN owner_membership END;
    RETURN NEW;
END
$body$;

CREATE TRIGGER credit_accounts_enforce_owner
BEFORE INSERT OR UPDATE ON credit_accounts FOR EACH ROW
EXECUTE FUNCTION bnpl.set_credit_account_owner();

-- -----------------------------------------------------------------------------
-- Customer-credit enrollments (per-account permission to use person capacity)
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS customer_credit_enrollments (
    customer_id uuid NOT NULL,
    credit_account_id uuid NOT NULL,
    credit_owner_id uuid NOT NULL,
    enrolled_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (customer_id, credit_account_id),
    CONSTRAINT fk_enrollments_customer_owner FOREIGN KEY (customer_id, credit_owner_id) REFERENCES customer_profiles (
        id, credit_owner_id
    ),
    CONSTRAINT fk_enrollments_credit_owner FOREIGN KEY (
        credit_account_id, credit_owner_id
    ) REFERENCES credit_accounts (id, credit_owner_id)
);
CREATE INDEX IF NOT EXISTS idx_customer_credit_enrollments_account ON customer_credit_enrollments (credit_account_id);

-- The origin account receives enrollment atomically with first credit grant.
CREATE OR REPLACE FUNCTION bnpl.enroll_origin_credit_account() RETURNS trigger
LANGUAGE plpgsql SET search_path = bnpl, pg_temp AS $enroll_origin$
BEGIN
    INSERT INTO customer_credit_enrollments (customer_id, credit_account_id, credit_owner_id, enrolled_at)
    VALUES (NEW.customer_id, NEW.id, NEW.credit_owner_id, NEW.created_at);
    RETURN NEW;
END
$enroll_origin$;
CREATE TRIGGER credit_accounts_enroll_origin
AFTER INSERT ON credit_accounts FOR EACH ROW
EXECUTE FUNCTION bnpl.enroll_origin_credit_account();

-- Enrollment identity is immutable, even for the database owner.
CREATE OR REPLACE FUNCTION bnpl.guard_credit_enrollment() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF EXISTS (
            SELECT 1 FROM credit_accounts ca JOIN credit_owners co ON co.id=ca.credit_owner_id
            WHERE ca.id=NEW.credit_account_id AND ca.credit_owner_id=NEW.credit_owner_id
              AND ca.scope_generation<>co.scope_generation
        ) THEN
            RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'credit_enrollment_current_scope',
                MESSAGE = 'New enrollment requires the current credit generation';
        END IF;
        RETURN NEW;
    END IF;
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'credit_enrollment_immutable', MESSAGE = 'Credit enrollment cannot be deleted';
    END IF;
    IF OLD.customer_id IS DISTINCT FROM NEW.customer_id
       OR OLD.credit_account_id IS DISTINCT FROM NEW.credit_account_id
       OR OLD.credit_owner_id IS DISTINCT FROM NEW.credit_owner_id THEN
        RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'credit_enrollment_immutable', MESSAGE = 'Credit enrollment owner cannot be changed';
    END IF;
    RETURN NEW;
END
$body$;
CREATE TRIGGER customer_credit_enrollments_immutable
BEFORE INSERT OR UPDATE OR DELETE ON customer_credit_enrollments FOR EACH ROW
EXECUTE FUNCTION bnpl.guard_credit_enrollment();

-- -----------------------------------------------------------------------------
-- Credit Transactions
-- -----------------------------------------------------------------------------
-- Immutable business journal of BNPL credit-capacity changes. This is not a
-- payment or accounting ledger. amount_minor is the absolute value for limit_set
-- and a positive delta for all other types. Idempotency is tied to the causal business fact,
-- not to an arbitrary retry token.
CREATE TABLE IF NOT EXISTS credit_transactions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    credit_account_id uuid NOT NULL REFERENCES credit_accounts (id),
    type text NOT NULL,
    amount_minor bigint NOT NULL,
    currency text NOT NULL,
    reason_code text NOT NULL,
    reference_type text NOT NULL,
    reference_id uuid NOT NULL,
    occurred_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT uq_credit_transactions_business_fact UNIQUE (credit_account_id, type, reference_type, reference_id),
    CONSTRAINT chk_credit_transactions_type CHECK (
        type IN ('limit_set', 'limit_increased', 'limit_decreased', 'exposure_increased', 'exposure_decreased')
    ),
    CONSTRAINT chk_credit_transactions_amount CHECK (amount_minor > 0),
    CONSTRAINT chk_credit_transactions_currency CHECK (currency IN ('IRR', 'EUR', 'USD')),
    CONSTRAINT chk_credit_transactions_reason CHECK (
        reason_code IN ('credit_assessment', 'contract_activated', 'installment_paid', 'contract_canceled')
    ),
    CONSTRAINT chk_credit_transactions_reference_type CHECK (reference_type IN ('decision', 'contract', 'installment'))
);

CREATE INDEX IF NOT EXISTS idx_credit_transactions_account_occurred ON credit_transactions (
    credit_account_id, occurred_at DESC, id DESC
);

-- -----------------------------------------------------------------------------
-- Contracts
-- -----------------------------------------------------------------------------
-- Checkout BNPL contracts enter payment_pending before becoming active.
-- payment_pending waits either for the customer's initial payment (a
-- PaymentAttempt exists) or for Financial Core merchant funding / economic
-- recognition (no PaymentAttempt). No credit exposure is consumed until active.
CREATE TABLE IF NOT EXISTS contracts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Stable public logical checkout payment identity, distinct from every attempt.
    -- Computed from the contract; zero-down contracts never expose a payment.
    checkout_payment_id uuid GENERATED ALWAYS AS (
        overlay(
            overlay(
                substr(
                    encode(sha256(('bnpl:checkout:payment:v1:' || id::text)::bytea), 'hex'), 1, 32
                ) placing '8' FROM 13 FOR 1
            ) placing '8' FROM 17 FOR 1
        )::uuid
    ) STORED UNIQUE,
    decision_id uuid NOT NULL REFERENCES decisions (id),
    checkout_key text NOT NULL,
    customer_id uuid NOT NULL REFERENCES customer_profiles (id),
    -- Credit account whose capacity this contract consumes. A payment_pending
    -- contract acts as the durable single-in-flight payment gate; no credit
    -- amount is reserved while it is pending.
    credit_account_id uuid NOT NULL REFERENCES credit_accounts (id),
    credit_owner_id uuid NOT NULL REFERENCES credit_owners (id),
    merchant_profile_id uuid NOT NULL REFERENCES merchant_profiles (id),
    merchant_outlet_id uuid NULL,
    -- Trusted sales channel frozen from the checkout decision allocation.
    purchase_channel text NOT NULL,
    -- Credit product of the consumed credit account, frozen at creation.
    credit_kind text NOT NULL REFERENCES credit_kinds (code),
    -- Published Financing Plan version whose terms this contract was sold under.
    financing_plan_version_id uuid NOT NULL REFERENCES financing_plan_versions (id),
    -- Stable plan code snapshot used as the financing_plan_code policy fact.
    financing_plan_code text NOT NULL,
    -- merchant_cooperation Agreement frozen from the checkout decision allocation.
    agreement_id uuid NOT NULL REFERENCES agreements (id),
    -- Legal sponsor instrument at origination; never reassigned by replacement.
    guarantee_agreement_id uuid REFERENCES agreements (id),
    agreement_template_id uuid NOT NULL REFERENCES agreement_templates (id),
    agreement_template_version integer NOT NULL,
    currency text NOT NULL,
    requested_amount_minor bigint NOT NULL,
    approved_financed_amount_minor bigint NOT NULL,
    upfront_amount_minor bigint NOT NULL DEFAULT 0,
    installment_count integer NOT NULL,
    payable_now_amount_minor bigint NOT NULL,
    remaining_principal_amount_minor bigint NOT NULL,
    status text NOT NULL,
    payment_reference text NULL,
    payment_id uuid NULL,
    financial_invoice_id text NULL,
    financial_merchant_entitlement_id uuid NULL,
    financial_receivable_id text NULL,
    financial_collection_obligation_id text NULL,
    financial_payment_intent_id text NULL,
    financial_payment_attempt_id text NULL,
    successful_financial_payment_attempt_id text NULL,
    financial_payment_session_id text NULL,
    financial_payment_link text NULL,
    financial_payment_expires_at timestamptz NULL,
    financial_payment_reused_idempotent_result boolean NOT NULL DEFAULT FALSE,
    expires_at timestamptz NOT NULL,
    activated_at timestamptz NULL,
    completed_at timestamptz NULL,
    canceled_at timestamptz NULL,
    -- Customer-initiated cancellation metadata (active → canceling).
    -- Financial Core remains authoritative for canceling → canceled.
    cancellation_idempotency_key text NULL,
    cancellation_reason text NULL,
    cancellation_request_fingerprint text NULL,
    cancellation_requested_at timestamptz NULL,
    cancellation_financial_core_idempotency_key text NULL,
    cancellation_tenant_id uuid NULL,
    cancellation_context_id uuid NULL,
    cancellation_financial_core_accepted_at timestamptz NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT chk_contracts_amounts CHECK (
        requested_amount_minor >= 0
        AND approved_financed_amount_minor >= 0
        AND upfront_amount_minor >= 0
        AND payable_now_amount_minor >= 0
        AND remaining_principal_amount_minor >= 0
    ),
    CONSTRAINT chk_contracts_installment_count CHECK (installment_count > 0),
    CONSTRAINT chk_contracts_status CHECK (
        status IN ('payment_pending', 'active', 'canceling', 'completed', 'canceled', 'expired', 'defaulted')
    ),
    CONSTRAINT chk_contracts_activated_at CHECK (status <> 'active' OR activated_at IS NOT NULL),
    CONSTRAINT chk_contracts_completed_at CHECK (status <> 'completed' OR completed_at IS NOT NULL),
    CONSTRAINT chk_contracts_canceled_at CHECK (status <> 'canceled' OR canceled_at IS NOT NULL),
    CONSTRAINT chk_contracts_cancellation_metadata CHECK (
        status <> 'canceling'
        OR (
            cancellation_idempotency_key IS NOT NULL
            AND char_length(cancellation_idempotency_key) BETWEEN 1 AND 256
            AND cancellation_reason IS NOT NULL
            AND cancellation_reason IN ('customer_requested', 'merchant_verification_timeout')
            AND cancellation_request_fingerprint IS NOT NULL
            AND char_length(cancellation_request_fingerprint) BETWEEN 1 AND 128
            AND cancellation_requested_at IS NOT NULL
            AND cancellation_financial_core_idempotency_key IS NOT NULL
            AND char_length(cancellation_financial_core_idempotency_key) BETWEEN 1 AND 256
            AND (
                (
                    cancellation_reason = 'customer_requested'
                    AND cancellation_tenant_id IS NOT NULL
                    AND cancellation_context_id IS NOT NULL
                )
                OR (
                    cancellation_reason = 'merchant_verification_timeout'
                    AND cancellation_tenant_id IS NULL
                    AND cancellation_context_id IS NULL
                )
            )
        )
    ),
    CONSTRAINT chk_contracts_payment_session_metadata CHECK (
        financial_payment_link IS NULL
        OR (
            financial_invoice_id IS NOT NULL
            AND financial_payment_intent_id IS NOT NULL
            AND financial_payment_session_id IS NOT NULL
            AND financial_payment_expires_at IS NOT NULL
        )
    ),
    CONSTRAINT chk_contracts_integration_text_lengths CHECK (
        char_length(checkout_key) BETWEEN 1 AND 256
        AND (financial_invoice_id IS NULL OR char_length(financial_invoice_id) BETWEEN 1 AND 256)
        AND (financial_payment_intent_id IS NULL OR char_length(financial_payment_intent_id) BETWEEN 1 AND 256)
        AND (financial_payment_attempt_id IS NULL OR char_length(financial_payment_attempt_id) BETWEEN 1 AND 256)
        AND (
            successful_financial_payment_attempt_id IS NULL
            OR char_length(successful_financial_payment_attempt_id) BETWEEN 1 AND 256
        )
        AND (financial_payment_session_id IS NULL OR char_length(financial_payment_session_id) BETWEEN 1 AND 256)
        AND (financial_payment_link IS NULL OR char_length(financial_payment_link) BETWEEN 1 AND 2048)
    ),
    CONSTRAINT chk_contracts_currency CHECK (currency IN ('IRR', 'EUR', 'USD')),
    CONSTRAINT chk_contracts_purchase_channel CHECK (purchase_channel IN ('online', 'pos', 'payment_link')),
    CONSTRAINT chk_contracts_financing_plan_code CHECK (financing_plan_code ~ '^[a-z][a-z0-9_]{0,63}$'),
    CONSTRAINT chk_contracts_agreement_template_version CHECK (agreement_template_version > 0),
    CONSTRAINT uq_contracts_id_customer UNIQUE (id, customer_id),
    CONSTRAINT fk_contracts_agreement_template_version FOREIGN KEY (
        agreement_template_id, agreement_template_version
    ) REFERENCES agreement_template_versions (template_id, version),
    CONSTRAINT fk_contracts_customer_owner FOREIGN KEY (customer_id, credit_owner_id) REFERENCES customer_profiles (
        id, credit_owner_id
    ),
    CONSTRAINT fk_contracts_account_owner_currency FOREIGN KEY (
        credit_account_id, credit_owner_id, currency
    ) REFERENCES credit_accounts (id, credit_owner_id, currency),
    CONSTRAINT fk_contracts_enrollment FOREIGN KEY (
        customer_id, credit_account_id
    ) REFERENCES customer_credit_enrollments (customer_id, credit_account_id),
    CONSTRAINT fk_contracts_outlet_merchant FOREIGN KEY (
        merchant_outlet_id, merchant_profile_id
    ) REFERENCES merchant_outlets (id, merchant_profile_id)
);

CREATE OR REPLACE FUNCTION bnpl.set_contract_credit_owner() RETURNS trigger
LANGUAGE plpgsql SET search_path = bnpl, pg_temp AS $set_contract_owner$
DECLARE actual_owner uuid;
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF OLD.customer_id IS DISTINCT FROM NEW.customer_id
            OR OLD.credit_account_id IS DISTINCT FROM NEW.credit_account_id
            OR OLD.credit_owner_id IS DISTINCT FROM NEW.credit_owner_id THEN
            RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'contract_credit_owner_immutable', MESSAGE = 'Contract account ownership is immutable';
        END IF;
        RETURN NEW;
    END IF;
    SELECT credit_owner_id INTO STRICT actual_owner FROM customer_profiles WHERE id = NEW.customer_id;
    IF NEW.credit_owner_id IS NOT NULL AND NEW.credit_owner_id <> actual_owner THEN
        RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'contract_credit_owner_mismatch', MESSAGE = 'Contract owner does not match customer';
    END IF;
    NEW.credit_owner_id := actual_owner;
    RETURN NEW;
END
$set_contract_owner$;
CREATE TRIGGER contracts_enforce_credit_owner
BEFORE INSERT OR UPDATE ON contracts FOR EACH ROW
EXECUTE FUNCTION bnpl.set_contract_credit_owner();

CREATE UNIQUE INDEX IF NOT EXISTS idx_contracts_decision_id ON contracts (decision_id);

CREATE INDEX IF NOT EXISTS idx_contracts_customer_status ON contracts (customer_id, status);

-- At most one checkout for the same credit account may be in a pre-activation
-- state at a time. This is a concurrency gate, not a monetary reservation:
-- credit_accounts.exposure_amount_minor is unchanged until local activation.
CREATE UNIQUE INDEX IF NOT EXISTS idx_contracts_one_pre_activation_per_credit_account ON contracts (credit_account_id)
WHERE
status = 'payment_pending';

CREATE UNIQUE INDEX IF NOT EXISTS idx_contracts_one_pre_activation_per_credit_owner ON contracts (credit_owner_id)
WHERE status = 'payment_pending';

COMMENT ON COLUMN contracts.status IS 'Contract lifecycle status. payment_pending is the single pre-activation state: waiting for Financial Core initial-payment success or merchant-funding success (a PaymentAttempt exists only for the former). No credit exposure is consumed until active.';

CREATE INDEX IF NOT EXISTS idx_contracts_customer_active_created_id ON contracts (customer_id, created_at DESC, id DESC)
WHERE
status IN ('active', 'canceling');

-- Merchant Sales uses immutable creation order and durable activation evidence
-- without restricting the current debt status.
CREATE INDEX IF NOT EXISTS idx_contracts_activated_merchant_sales_created
ON contracts (merchant_profile_id, created_at DESC, id DESC)
WHERE activated_at IS NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS idx_contracts_checkout_key ON contracts (checkout_key);

CREATE INDEX IF NOT EXISTS idx_contracts_status_expires_at ON contracts (status, expires_at);

-- -----------------------------------------------------------------------------
-- Installments
-- -----------------------------------------------------------------------------
-- Per-installment offer rows for checkout decisions. Offered installments
-- become contract installments after successful first payment and activation.
CREATE TABLE IF NOT EXISTS installments (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    decision_id uuid NOT NULL REFERENCES decisions (id),
    contract_id uuid NULL REFERENCES contracts (id),
    customer_id uuid NOT NULL REFERENCES customer_profiles (id),
    merchant_profile_id uuid NOT NULL REFERENCES merchant_profiles (id),
    merchant_outlet_id uuid NULL,
    installment_order integer NOT NULL,
    currency text NOT NULL,
    principal_amount_minor bigint NOT NULL,
    upfront_amount_minor bigint NOT NULL DEFAULT 0,
    base_fee_amount_minor bigint NOT NULL DEFAULT 0,
    total_amount_minor bigint NOT NULL,
    due_at timestamptz NOT NULL,
    grace_period_days integer NOT NULL DEFAULT 0,
    -- Immutable Collections Business Rule governing this obligation (assigned at create).
    collections_policy_id text NOT NULL,
    collections_policy_version text NOT NULL,
    collections_default_after_days integer NOT NULL,
    status text NOT NULL,
    paid_amount_minor bigint NOT NULL DEFAULT 0,
    paid_at timestamptz NULL,
    -- Optimistic serialization fence for monetary child mutations.
    financial_revision bigint NOT NULL DEFAULT 0 CHECK (financial_revision >= 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT chk_installments_order CHECK (installment_order > 0),
    CONSTRAINT chk_installments_amounts CHECK (
        principal_amount_minor > 0
        AND upfront_amount_minor >= 0
        AND base_fee_amount_minor >= 0
        AND total_amount_minor > 0
        AND paid_amount_minor >= 0
    ),
    CONSTRAINT chk_installments_grace_period_days CHECK (grace_period_days >= 0),
    CONSTRAINT chk_installments_collections_policy CHECK (
        char_length(collections_policy_id) BETWEEN 1 AND 128
        AND char_length(collections_policy_version) BETWEEN 1 AND 64
        AND collections_default_after_days >= 0
    ),
    CONSTRAINT chk_installments_status CHECK (
        status IN ('offered', 'scheduled', 'due', 'paid', 'overdue', 'canceled', 'expired')
    ),
    CONSTRAINT chk_installments_contract_required_after_offer CHECK (
        status IN ('offered', 'expired', 'canceled') OR contract_id IS NOT NULL
    ),
    CONSTRAINT chk_installments_currency CHECK (currency IN ('IRR', 'EUR', 'USD')),
    -- Composite keys must exist before default_episode_triggers reference them.
    -- Contract-less provisional offer installments remain allowed (NULL contract_id).
    CONSTRAINT uq_installments_id_customer UNIQUE (id, customer_id),
    CONSTRAINT fk_installments_contract_customer FOREIGN KEY (contract_id, customer_id) REFERENCES contracts (
        id, customer_id
    ),
    CONSTRAINT fk_installments_outlet_merchant FOREIGN KEY (
        merchant_outlet_id, merchant_profile_id
    ) REFERENCES merchant_outlets (id, merchant_profile_id)
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_installments_decision_order ON installments (decision_id, installment_order);

CREATE INDEX IF NOT EXISTS idx_installments_contract_id ON installments (contract_id);

CREATE INDEX IF NOT EXISTS idx_installments_customer_status_due_at ON installments (customer_id, status, due_at);

CREATE INDEX IF NOT EXISTS idx_installments_status_due_at ON installments (status, due_at);

CREATE INDEX IF NOT EXISTS idx_installments_offered_decision_id ON installments (decision_id)
WHERE
status = 'offered';

-- -----------------------------------------------------------------------------
-- Installment Charges
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS installment_charges (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    installment_id uuid NOT NULL REFERENCES installments (id),
    charge_type text NOT NULL,
    charge_status text NOT NULL,
    amount_minor bigint NOT NULL,
    currency text NOT NULL,
    payer_type text NOT NULL,
    recipient_type text NOT NULL,
    policy_id text NOT NULL,
    policy_version text NOT NULL,
    assessed_at timestamptz NOT NULL,
    due_at timestamptz NULL,
    paid_at timestamptz NULL,
    metadata jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT chk_installment_charges_amount CHECK (amount_minor >= 0),
    CONSTRAINT chk_installment_charges_status CHECK (
        charge_status IN ('offered', 'applied', 'paid', 'waived', 'canceled')
    ),
    CONSTRAINT chk_installment_charges_currency CHECK (currency IN ('IRR', 'EUR', 'USD')),
    CONSTRAINT chk_installment_charges_text_lengths CHECK (
        char_length(charge_type) BETWEEN 1 AND 128
        AND char_length(payer_type) BETWEEN 1 AND 128
        AND char_length(recipient_type) BETWEEN 1 AND 128
        AND char_length(policy_id) BETWEEN 1 AND 128
        AND char_length(policy_version) BETWEEN 1 AND 64
    )
);

CREATE INDEX IF NOT EXISTS idx_installment_charges_installment_id ON installment_charges (installment_id);

CREATE INDEX IF NOT EXISTS idx_installment_charges_type_status ON installment_charges (charge_type, charge_status);

CREATE INDEX IF NOT EXISTS idx_installment_charges_offered_installment_id ON installment_charges (installment_id)
WHERE
charge_status = 'offered';

-- One late_fee charge per installment per overdue business date (due_at stores
-- midnight of that business day). Canceled rows do not consume the slot.
CREATE UNIQUE INDEX IF NOT EXISTS uq_installment_charges_late_fee_business_date
ON installment_charges (installment_id, due_at)
WHERE
charge_type = 'late_fee'
AND due_at IS NOT NULL
AND charge_status <> 'canceled';

-- -----------------------------------------------------------------------------
-- Payment Attempts
-- -----------------------------------------------------------------------------
-- Local BNPL repayment orchestration records for installment payments.
--
-- Financial Core remains authoritative for monetary truth and provider attempts.
CREATE TABLE IF NOT EXISTS payment_attempts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    contract_id uuid NOT NULL REFERENCES contracts (id),
    installment_id uuid NOT NULL REFERENCES installments (id),
    amount_minor bigint NOT NULL,
    currency text NOT NULL,
    purpose text NOT NULL DEFAULT 'installment_repayment',
    tenant_id text NULL,
    context_id text NULL,
    provider_code text NULL,
    success_return_url text NULL,
    failure_return_url text NULL,
    cancel_return_url text NULL,
    state text NOT NULL,
    channel text NOT NULL,
    idempotency_key text NOT NULL,
    -- Self-describing request fingerprint in algorithm:digest form (for example sha256:<64-hex>).
    request_fingerprint text NOT NULL CHECK (request_fingerprint ~ '^sha256:[0-9a-f]{64}$'),
    retry_of_attempt_id uuid NULL REFERENCES payment_attempts (id),
    -- Customer-action lineage is distinct from financial outcome resolution.
    closed_by_sep_admission_command_id uuid NULL REFERENCES financial_command_executions (command_id),
    replacement_sep_admission_command_id uuid NULL REFERENCES financial_command_executions (command_id),
    -- The primary committed accounting receipt belongs to its actual technical attempt.
    financial_accounting_receipt_id uuid NULL,
    financial_accounted_at timestamptz NULL,
    financial_positive_observed_at timestamptz NULL,
    financial_collection_obligation_id text NULL,
    financial_payment_intent_id text NULL,
    financial_payment_attempt_id text NULL,
    financial_payment_session_id text NULL,
    payment_url text NULL,
    financial_payment_expires_at timestamptz NULL,
    failure_code text NULL,
    -- Counts CreateCheckoutPayment sync attempts for this PaymentAttempt /
    -- idempotency key while state=created. Budget is enforced in application
    -- code (max 3). Not a Financial Core reconciliation counter.
    financial_session_create_attempt_count integer NOT NULL DEFAULT 0,
    -- Exact pre-dispatch checkout Create body, independently from FC results.
    financial_session_create_request jsonb NULL CHECK (
        financial_session_create_request IS NULL OR jsonb_typeof(financial_session_create_request) = 'object'
    ),
    -- Short lease covering an in-flight CreateCheckoutPayment call. Stale-created
    -- cleanup must not take the row while this timestamp is still in the future.
    -- Lease expiry is not proof that Financial Core did not execute the call.
    financial_session_create_lease_until timestamptz NULL,
    -- Owner of the in-flight CreateCheckoutPayment reservation. Cleared when
    -- session metadata is stored. A stale token must not discard verified
    -- Financial Core evidence for the same immutable operation.
    financial_session_create_lease_token uuid NULL,
    reconciliation_reason text NULL,
    reconciliation_attempt_count integer NOT NULL DEFAULT 0,
    reconciliation_requested_at timestamptz NULL,
    next_reconciliation_at timestamptz NULL,
    reconciliation_resolved_at timestamptz NULL,
    last_reconciliation_error text NULL,
    manual_review_required_at timestamptz NULL,
    submitted_at timestamptz NULL,
    financial_paid_at timestamptz NULL,
    -- Authoritative payment outcome state, resolved by Financial Core.
    financial_outcome_resolved boolean NOT NULL DEFAULT FALSE,
    -- Records the transaction that created the immutable payment snapshot.
    snapshot_xid xid8 NOT NULL DEFAULT pg_current_xact_id(),
    applied_at timestamptz NULL,
    failed_at timestamptz NULL,
    canceled_at timestamptz NULL,
    -- Local CreateCheckoutPayment window closed. Not an authoritative FC outcome.
    expired_at timestamptz NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT chk_payment_attempts_amount CHECK (amount_minor > 0),
    CONSTRAINT chk_payment_attempts_purpose CHECK (purpose IN ('checkout_first_installment', 'installment_repayment')),
    -- Checkout payments no longer require caller-supplied Financial Scope.
    -- tenant_id/context_id columns are preserved for legacy rows but may be NULL
    -- for new JWT-independent checkout attempts under Financial Core v2.
    CONSTRAINT chk_payment_attempts_checkout_context CHECK (
        purpose <> 'checkout_first_installment'
        OR (success_return_url IS NOT NULL AND failure_return_url IS NOT NULL AND cancel_return_url IS NOT NULL)
    ),
    CONSTRAINT chk_payment_attempts_state CHECK (
        state IN (
            'created',
            'submitted',
            'succeeded',
            'failed',
            'canceled',
            'reconciliation_required',
            'manual_review_required',
            'expired'
        )
    ),
    CONSTRAINT chk_payment_attempts_channel CHECK (channel IN ('gateway', 'bank_transfer', 'wallet')),
    CONSTRAINT chk_payment_attempts_financial_session_create_attempt_count CHECK (
        financial_session_create_attempt_count >= 0
    ),
    CONSTRAINT chk_payment_attempts_reconciliation_attempt_count CHECK (reconciliation_attempt_count >= 0),
    CONSTRAINT chk_payment_attempts_reconciliation_required_metadata CHECK (
        state <> 'reconciliation_required'
        OR (reconciliation_reason IS NOT NULL AND reconciliation_requested_at IS NOT NULL)
    ),
    CONSTRAINT chk_payment_attempts_reconciliation_resolved_metadata CHECK (
        reconciliation_resolved_at IS NULL OR state IN ('submitted', 'succeeded', 'failed', 'canceled')
    ),
    CONSTRAINT chk_payment_attempts_manual_review_metadata CHECK (
        state <> 'manual_review_required'
        OR (
            manual_review_required_at IS NOT NULL
            AND last_reconciliation_error IS NOT NULL
            AND next_reconciliation_at IS NULL
        )
    ),
    CONSTRAINT chk_payment_attempts_state_metadata CHECK (
        (state <> 'submitted' OR submitted_at IS NOT NULL)
        AND (state <> 'succeeded' OR (financial_paid_at IS NOT NULL AND applied_at IS NOT NULL))
        AND (state <> 'failed' OR (failed_at IS NOT NULL AND failure_code IS NOT NULL))
        AND (state <> 'canceled' OR canceled_at IS NOT NULL)
        AND (state <> 'expired' OR expired_at IS NOT NULL)
    ),
    CONSTRAINT chk_payment_attempts_text_lengths CHECK (
        char_length(idempotency_key) BETWEEN 1 AND 256
        AND char_length(request_fingerprint) = 71
        AND (tenant_id IS NULL OR char_length(tenant_id) BETWEEN 1 AND 128)
        AND (context_id IS NULL OR char_length(context_id) BETWEEN 1 AND 256)
        AND (provider_code IS NULL OR char_length(provider_code) BETWEEN 1 AND 128)
        AND (success_return_url IS NULL OR char_length(success_return_url) BETWEEN 1 AND 2048)
        AND (failure_return_url IS NULL OR char_length(failure_return_url) BETWEEN 1 AND 2048)
        AND (cancel_return_url IS NULL OR char_length(cancel_return_url) BETWEEN 1 AND 2048)
        AND (financial_payment_intent_id IS NULL OR char_length(financial_payment_intent_id) BETWEEN 1 AND 256)
        AND (financial_payment_attempt_id IS NULL OR char_length(financial_payment_attempt_id) BETWEEN 1 AND 256)
        AND (financial_payment_session_id IS NULL OR char_length(financial_payment_session_id) BETWEEN 1 AND 256)
        AND (payment_url IS NULL OR char_length(payment_url) BETWEEN 1 AND 2048)
        AND (failure_code IS NULL OR char_length(failure_code) BETWEEN 1 AND 256)
        AND (last_reconciliation_error IS NULL OR char_length(last_reconciliation_error) BETWEEN 1 AND 4096)
    ),
    CONSTRAINT chk_payment_attempts_currency CHECK (currency IN ('IRR', 'EUR', 'USD')),
    CONSTRAINT chk_payment_attempts_retry_owner CHECK (
        retry_of_attempt_id IS NULL OR (retry_of_attempt_id <> id AND purpose = 'checkout_first_installment')
    ),
    CONSTRAINT uq_payment_attempts_installment_idempotency_key UNIQUE (installment_id, idempotency_key),
    CONSTRAINT uq_payment_attempts_retry_of UNIQUE (retry_of_attempt_id),
    CONSTRAINT uq_payment_attempts_closed_sep_admission UNIQUE (closed_by_sep_admission_command_id),
    CONSTRAINT uq_payment_attempts_replacement_sep_admission UNIQUE (replacement_sep_admission_command_id),
    CONSTRAINT uq_payment_attempts_accounting_receipt UNIQUE (financial_accounting_receipt_id),
    CONSTRAINT chk_payment_attempts_positive_observation CHECK (
        financial_positive_observed_at IS NULL
        OR (purpose = 'checkout_first_installment' AND financial_payment_intent_id IS NOT NULL)
    ),
    CONSTRAINT chk_payment_attempts_accounting_receipt CHECK (
        (financial_accounting_receipt_id IS NULL AND financial_accounted_at IS NULL)
        OR (
            financial_accounting_receipt_id IS NOT NULL
            AND financial_accounting_receipt_id <> '00000000-0000-0000-0000-000000000000'::uuid
            AND financial_accounted_at IS NOT NULL
            AND purpose = 'checkout_first_installment'
            AND financial_payment_intent_id IS NOT NULL
            AND financial_payment_attempt_id IS NOT NULL
            AND financial_collection_obligation_id IS NOT NULL
            AND financial_paid_at IS NOT NULL
            AND financial_paid_at = financial_accounted_at
        )
    ),
    CONSTRAINT chk_payment_attempts_sep_lineage CHECK (
        (closed_by_sep_admission_command_id IS NULL OR purpose = 'checkout_first_installment')
        AND (replacement_sep_admission_command_id IS NULL OR retry_of_attempt_id IS NOT NULL)
        AND (
            closed_by_sep_admission_command_id IS NULL OR replacement_sep_admission_command_id IS NULL
            OR closed_by_sep_admission_command_id <> replacement_sep_admission_command_id
        )
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_payment_attempts_financial_payment_intent_id ON payment_attempts (
    financial_payment_intent_id
)
WHERE
financial_payment_intent_id IS NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS uq_payment_attempts_financial_payment_attempt_id ON payment_attempts (
    financial_payment_attempt_id
)
WHERE
financial_payment_attempt_id IS NOT NULL;

-- Even an unapplied accounting receipt fences additional economic effects.
CREATE UNIQUE INDEX IF NOT EXISTS uq_payment_attempts_accounted_installment ON payment_attempts (installment_id)
WHERE
financial_accounting_receipt_id IS NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS uq_payment_attempts_succeeded_installment ON payment_attempts (installment_id)
WHERE
state = 'succeeded';

-- Active customer payment for one installment. Locally canceled session-creation
-- retry exhaustion and abandoned session-creation expiration are deliberately
-- excluded so a new PaymentAttempt (new idempotency key) may proceed.
CREATE UNIQUE INDEX IF NOT EXISTS uq_payment_attempts_active_installment ON payment_attempts (installment_id)
WHERE
closed_by_sep_admission_command_id IS NULL
AND (
    state IN ('created', 'submitted', 'reconciliation_required', 'manual_review_required')
    OR (
        state = 'expired'
        AND NOT financial_outcome_resolved
        AND NOT (
            purpose = 'installment_repayment'
            AND submitted_at IS NULL
            AND (payment_url IS NULL OR btrim(payment_url) = '')
            AND (financial_payment_session_id IS NULL OR btrim(financial_payment_session_id) = '')
        )
    )
);

CREATE INDEX IF NOT EXISTS idx_payment_attempts_session_creation_expiration ON payment_attempts (created_at ASC, id ASC)
WHERE
purpose = 'installment_repayment'
AND state IN ('created', 'reconciliation_required')
AND NOT financial_outcome_resolved;

CREATE INDEX IF NOT EXISTS idx_payment_attempts_contract_id ON payment_attempts (contract_id);

CREATE INDEX IF NOT EXISTS idx_payment_attempts_installment_id ON payment_attempts (installment_id);

CREATE INDEX IF NOT EXISTS idx_payment_attempts_state ON payment_attempts (state);

CREATE INDEX IF NOT EXISTS idx_payment_attempts_reconciliation_due ON payment_attempts (
    next_reconciliation_at ASC, created_at ASC
)
WHERE
state IN ('created', 'submitted', 'reconciliation_required');

CREATE INDEX IF NOT EXISTS idx_payment_attempts_submitted_expires_at ON payment_attempts (financial_payment_expires_at)
WHERE
state = 'submitted';

-- Optional local payment orchestration pointer on contracts. Declared after
-- payment_attempts because contracts are created earlier in the baseline.
ALTER TABLE contracts
ADD CONSTRAINT fk_contracts_payment_id FOREIGN KEY (payment_id) REFERENCES payment_attempts (id);

-- -----------------------------------------------------------------------------
-- Payment Attempt Payers (BusinessPartner repayment attribution)
-- -----------------------------------------------------------------------------
-- The debtor of a payment attempt is always the contract customer. When a
-- BusinessPartner funds the repayment instead, exactly one immutable row
-- records the paying organization, the historical membership that tied the
-- contract to it, and the operator (Actor) who started the payment. Self-paid
-- attempts carry no row. The row is attribution only: it is never evidence of
-- payment and never alters the immutable payment snapshot.
CREATE TABLE IF NOT EXISTS payment_attempt_payers (
    payment_attempt_id uuid PRIMARY KEY REFERENCES payment_attempts (id),
    payer_type text NOT NULL,
    business_partner_id uuid NOT NULL REFERENCES business_partners (id),
    membership_id uuid NOT NULL REFERENCES business_partner_memberships (id),
    -- Authenticated operator subject; never a payer and never a customer id.
    actor_subject_id uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT chk_payment_attempt_payers_type CHECK (payer_type = 'business_partner')
);

CREATE INDEX IF NOT EXISTS idx_payment_attempt_payers_partner ON payment_attempt_payers (
    business_partner_id, created_at, payment_attempt_id
);

-- -----------------------------------------------------------------------------
-- Payment Attempt Items
-- -----------------------------------------------------------------------------
-- Snapshotted payable obligation items captured when a repayment attempt starts.
CREATE TABLE IF NOT EXISTS payment_attempt_items (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    payment_attempt_id uuid NOT NULL REFERENCES payment_attempts (id),
    item_type text NOT NULL,
    source_id uuid NOT NULL,
    amount_minor bigint NOT NULL,
    effect text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT chk_payment_attempt_items_amount CHECK (amount_minor > 0),
    CONSTRAINT chk_payment_attempt_items_item_type CHECK (item_type IN ('principal', 'upfront', 'charge')),
    CONSTRAINT chk_payment_attempt_items_effect CHECK (effect IN ('debit', 'credit'))
);

CREATE INDEX IF NOT EXISTS idx_payment_attempt_items_payment_attempt_id ON payment_attempt_items (payment_attempt_id);

CREATE UNIQUE INDEX IF NOT EXISTS uq_payment_attempt_items_source ON payment_attempt_items (
    payment_attempt_id, item_type, source_id
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_payment_attempt_items_principal ON payment_attempt_items (payment_attempt_id)
WHERE
item_type = 'principal';

-- -----------------------------------------------------------------------------
-- Checkout Decision Allocations
-- -----------------------------------------------------------------------------
-- Persisted material financial result of a checkout decision inquiry.
CREATE TABLE IF NOT EXISTS checkout_decision_allocations (
    decision_id uuid PRIMARY KEY REFERENCES decisions (id),
    checkout_key text NOT NULL,
    customer_id uuid NOT NULL REFERENCES customer_profiles (id),
    merchant_profile_id uuid NOT NULL REFERENCES merchant_profiles (id),
    merchant_outlet_id uuid NULL,
    -- Trusted sales channel resolved when the Decision was created.
    purchase_channel text NOT NULL,
    -- External POS/GPS or online-store identity used to resolve the merchant selling point.
    purchase_source_id uuid NOT NULL,
    -- Optional merchant-owned order reference for online purchases.
    merchant_order_id text NULL,
    requested_amount_minor bigint NOT NULL,
    approved_financed_amount_minor bigint NOT NULL,
    upfront_amount_minor bigint NOT NULL DEFAULT 0,
    available_credit_minor bigint NOT NULL DEFAULT 0,
    currency text NOT NULL,
    installment_count integer NOT NULL,
    -- Credit product the decision was evaluated for.
    credit_kind text NOT NULL REFERENCES credit_kinds (code),
    -- Financing Plan frozen for this decision: first ACTIVE, merchant-approved,
    -- channel-eligible candidate from the policy's ordered financing_plan_codes.
    financing_plan_id uuid NOT NULL REFERENCES financing_plans (id),
    -- Exact published plan version whose terms the offer was built from.
    financing_plan_version_id uuid NOT NULL REFERENCES financing_plan_versions (id),
    -- Stable plan code snapshot; never re-derived from installment_count.
    financing_plan_code text NOT NULL,
    -- Plan version term snapshot: whether the first installment is due at purchase.
    initial_payment_required boolean NOT NULL,
    -- merchant_cooperation Agreement frozen at offer creation for Confirm revalidation.
    agreement_id uuid NOT NULL REFERENCES agreements (id),
    -- Legal sponsor instrument at origination; never reassigned by replacement.
    guarantee_agreement_id uuid REFERENCES agreements (id),
    -- Template evidence frozen from the Agreement at offer time.
    agreement_template_id uuid NOT NULL REFERENCES agreement_templates (id),
    agreement_template_version integer NOT NULL,
    -- Checkout Business Rule (build-time catalog) that governed this decision.
    business_rule_id text NOT NULL,
    business_rule_version text NOT NULL,
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT chk_checkout_decision_allocations_amounts CHECK (
        requested_amount_minor >= 0
        AND approved_financed_amount_minor >= 0
        AND upfront_amount_minor >= 0
        AND available_credit_minor >= 0
    ),
    CONSTRAINT chk_checkout_decision_allocations_installment_count CHECK (installment_count > 0),
    CONSTRAINT chk_checkout_decision_allocations_purchase_channel CHECK (
        purchase_channel IN ('online', 'pos', 'payment_link')
    ),
    CONSTRAINT chk_checkout_decision_allocations_financing_plan_code CHECK (
        financing_plan_code ~ '^[a-z][a-z0-9_]{0,63}$'
    ),
    CONSTRAINT chk_checkout_decision_allocations_merchant_order_id CHECK (
        merchant_order_id IS NULL OR char_length(merchant_order_id) BETWEEN 1 AND 256
    ),
    CONSTRAINT chk_checkout_decision_allocations_currency CHECK (currency IN ('IRR', 'EUR', 'USD')),
    CONSTRAINT chk_checkout_decision_allocations_checkout_key CHECK (char_length(checkout_key) BETWEEN 1 AND 256),
    CONSTRAINT chk_checkout_decision_allocations_business_rule CHECK (
        char_length(business_rule_id) BETWEEN 1 AND 128 AND char_length(business_rule_version) BETWEEN 1 AND 64
    ),
    CONSTRAINT chk_checkout_decision_allocations_agreement_template_version CHECK (agreement_template_version > 0),
    CONSTRAINT fk_checkout_decision_allocations_outlet_merchant FOREIGN KEY (
        merchant_outlet_id, merchant_profile_id
    ) REFERENCES merchant_outlets (id, merchant_profile_id),
    CONSTRAINT fk_checkout_decision_allocations_plan_version FOREIGN KEY (
        financing_plan_version_id, financing_plan_id
    ) REFERENCES financing_plan_versions (id, plan_id),
    CONSTRAINT fk_checkout_decision_allocations_agreement_template_version FOREIGN KEY (
        agreement_template_id, agreement_template_version
    ) REFERENCES agreement_template_versions (template_id, version)
);

CREATE INDEX IF NOT EXISTS idx_checkout_decision_allocations_customer_id ON checkout_decision_allocations (customer_id);

CREATE UNIQUE INDEX IF NOT EXISTS idx_checkout_decision_allocations_checkout_key ON checkout_decision_allocations (
    checkout_key
);

CREATE INDEX IF NOT EXISTS idx_checkout_decision_allocations_expires_at ON checkout_decision_allocations (expires_at);

-- Sponsor attribution is immutable and must be bound to the signed,
-- current document (not an unrelated same-currency agreement).
CREATE OR REPLACE FUNCTION bnpl.guard_contract_guarantee_evidence() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
DECLARE
    scope text;
    sponsor uuid;
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF NEW.guarantee_agreement_id IS DISTINCT FROM OLD.guarantee_agreement_id
        THEN RAISE EXCEPTION 'immutable originating guarantee evidence' USING ERRCODE = '23514'; END IF;
        RETURN NEW;
    END IF;
    IF TG_TABLE_NAME = 'contracts' THEN
        SELECT a.credit_scope, m.business_partner_id INTO scope, sponsor
        FROM bnpl.credit_accounts a LEFT JOIN bnpl.business_partner_memberships m ON m.id = a.membership_id
        WHERE a.id = NEW.credit_account_id;
        IF scope = 'organizational' AND NOT EXISTS (
            SELECT 1 FROM bnpl.checkout_decision_allocations d WHERE d.decision_id = NEW.decision_id
                AND d.customer_id = NEW.customer_id AND d.currency = NEW.currency
                AND d.guarantee_agreement_id = NEW.guarantee_agreement_id
        ) THEN RAISE EXCEPTION 'contract guarantee differs from frozen allocation' USING ERRCODE = '23514'; END IF;
    ELSE
        SELECT COALESCE(o.credit_scope, 'personal'), m.business_partner_id INTO scope, sponsor
        FROM bnpl.customer_profiles p JOIN bnpl.credit_owners o ON o.id = p.credit_owner_id
        LEFT JOIN bnpl.business_partner_memberships m ON m.id = o.open_membership_id
        WHERE p.id = NEW.customer_id;
    END IF;
    IF scope = 'organizational' THEN
        IF NOT EXISTS (
            SELECT 1 FROM bnpl.agreements a WHERE a.id = NEW.guarantee_agreement_id
                AND a.business_partner_id = sponsor AND a.agreement_type = 'organizational_credit_guarantee'
                AND a.guaranteed_limit_currency = NEW.currency AND a.status = 'active'
                AND a.superseded_at IS NULL AND a.governing_since <= NEW.created_at
                AND (a.valid_from IS NULL OR a.valid_from <= NEW.created_at)
                AND (a.valid_to IS NULL OR a.valid_to > NEW.created_at)
        ) THEN RAISE EXCEPTION 'organizational credit requires current sponsor instrument' USING ERRCODE = '23514'; END IF;
    ELSIF NEW.guarantee_agreement_id IS NOT NULL THEN
        RAISE EXCEPTION 'personal credit cannot name a sponsor instrument' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$body$;

CREATE TRIGGER guard_contract_guarantee_evidence BEFORE INSERT OR UPDATE ON contracts
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_contract_guarantee_evidence();

CREATE TRIGGER guard_checkout_guarantee_evidence BEFORE INSERT OR UPDATE ON checkout_decision_allocations
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_contract_guarantee_evidence();

CREATE INDEX idx_contracts_guarantee_evidence ON contracts (
    guarantee_agreement_id
) WHERE guarantee_agreement_id IS NOT NULL;
CREATE INDEX idx_checkout_allocations_guarantee_evidence ON checkout_decision_allocations (
    guarantee_agreement_id
) WHERE guarantee_agreement_id IS NOT NULL;

-- -----------------------------------------------------------------------------
-- Merchant Return Destinations
-- -----------------------------------------------------------------------------
-- Return URLs registered for an outlet during onboarding or configuration.
--
-- Checkout requests select a destination by symbolic name only. BNPL never
-- accepts an arbitrary return URL from a checkout request, which is what keeps
-- the hosted handoff free of open-redirect exposure. Destinations are
-- outlet-scoped; Partner mutations apply only to the authenticated outlet.
CREATE TABLE IF NOT EXISTS merchant_return_destinations (
    -- Internal destination identifier assigned by the database.
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Outlet that owns this destination.
    merchant_outlet_id uuid NOT NULL,
    -- Merchant identity denormalized for lookups; fk_merchant_return_destinations_outlet_merchant
    -- guarantees it is the owning merchant of merchant_outlet_id.
    external_merchant_id uuid NOT NULL,
    -- Symbolic name merchants reference per checkout.
    destination_name text NOT NULL,
    -- Absolute URL the browser is sent to when checkout finishes.
    return_url text NOT NULL,
    -- Disabled destinations cannot be selected by a new checkout.
    enabled boolean NOT NULL DEFAULT TRUE,
    -- Creation and update timestamps.
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT chk_merchant_return_destinations_text_lengths CHECK (
        char_length(destination_name) BETWEEN 1 AND 64 AND char_length(return_url) BETWEEN 1 AND 2048
    ),
    -- Lowercase kebab-case: letters, digits, single hyphens; no leading/trailing hyphen.
    CONSTRAINT chk_merchant_return_destinations_destination_name_format CHECK (
        destination_name ~ '^[a-z0-9]+(-[a-z0-9]+)*$'
    ),
    -- Application policy may further require HTTPS in production; DB allows http
    -- so development localhost fixtures remain valid.
    CONSTRAINT chk_merchant_return_destinations_return_url_scheme CHECK (return_url ~ '^https?://'),
    CONSTRAINT fk_merchant_return_destinations_outlet_merchant FOREIGN KEY (
        merchant_outlet_id, external_merchant_id
    ) REFERENCES merchant_outlets (id, external_merchant_id)
);

-- One destination name per outlet; checkout resolves the URL by this key.
CREATE UNIQUE INDEX IF NOT EXISTS uq_merchant_return_destinations_name ON merchant_return_destinations (
    merchant_outlet_id, destination_name
);

CREATE INDEX IF NOT EXISTS idx_merchant_return_destinations_outlet_id ON merchant_return_destinations (
    merchant_outlet_id
);

-- -----------------------------------------------------------------------------
-- Checkout Sessions
-- -----------------------------------------------------------------------------
-- Merchant integration boundary for one BNPL checkout.
--
-- Merchants and browsers address a session by the unguessable public_token
-- (cs_<64 hex>). id is internal-only. External partner sessions carry an
-- encrypted customer phone and prove possession via OTP on the hosted page;
-- internal sessions are created already bound to a resolved customer.
--
-- status describes the checkout conversation, not payment authority:
--   open        customer may continue checkout
--   confirming  a confirm request is preparing the contract / payment
--   processing  an external payment outcome is pending; never canceled or
--               expired by merchant/sweeper because the outcome is ambiguous
--   completed / canceled / expired / unavailable are terminal
-- A failed Financial Core payment attempt does not fail the session; a
-- retryable failure returns processing back to open.
CREATE TABLE IF NOT EXISTS checkout_sessions (
    -- Internal checkout session primary key; never exposed to merchants or browsers.
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Unguessable public checkout handle (cs_<64 hex>); the only identifier
    -- shared with merchants and browsers.
    public_token text NOT NULL,
    -- Create path: external_partner (phone OTP on hosted page) or internal
    -- (pre-bound resolved customer).
    origin text NOT NULL,
    -- Owning merchant BNPL profile.
    merchant_profile_id uuid NOT NULL,
    -- Outlet resolved at Partner Create (from outlet_id or POS mapping).
    merchant_outlet_id uuid NULL,
    merchant_acceptance_point_id uuid NULL,
    -- Trusted sales channel. Partner Create derives it from the authenticated
    -- merchant_terminals.channel (online | pos); payment_link is set only by
    -- payment-link issuance. Never taken from the request body.
    purchase_channel text NOT NULL,
    -- Authenticated partner terminal that created the session. NULL for
    -- payment_link and internal sessions; required for pos.
    merchant_terminal_id uuid NULL,
    -- Payment-link version that created this session. NULL for partner
    -- terminal creates; set for purchase_channel=payment_link.
    merchant_payment_link_id uuid NULL,
    -- Merchant-supplied key that makes the create request idempotent.
    idempotency_key text NOT NULL,
    -- Merchant-owned business order reference. Not unique across all sessions:
    -- terminal sessions for the same order may coexist with one active session.
    merchant_order_id text NOT NULL,
    -- Optional merchant correlation handle; never used to resolve a customer identity.
    customer_reference text NOT NULL DEFAULT '',
    point_purchase_description text NOT NULL DEFAULT '' CHECK (
        char_length(point_purchase_description) <= 512 AND point_purchase_description !~ '[[:cntrl:]]'
    ),
    -- Envelope-encrypted canonical E.164 customer phone for OTP verification.
    customer_phone_ciphertext text NULL,
    -- Identifier of the key that encrypted customer_phone_ciphertext.
    customer_phone_key_id text NULL,
    -- Internal customer profile primary key, set once BNPL trusts the identity.
    customer_id uuid NULL,
    -- Symbolic name of the pre-registered return destination.
    return_destination text NOT NULL,
    -- Absolute return URL resolved from return_destination at creation time.
    return_url text NOT NULL,
    -- Opaque merchant correlation value echoed back on browser return.
    merchant_state text NOT NULL DEFAULT '',
    -- Checkout amount requested by the merchant, in minor currency units.
    requested_amount_minor bigint NOT NULL,
    -- Currency of requested_amount_minor.
    currency text NOT NULL,
    -- Current checkout session lifecycle state.
    status text NOT NULL,
    -- Durable confirmation attempt identity; set when entering confirming and
    -- cleared on safe confirming → open reopen.
    confirmation_attempt_id uuid NULL,
    -- Personalized checkout Decision created for the bound customer.
    decision_id uuid NULL,
    -- BNPL contract created from the accepted offer.
    contract_id uuid NULL,
    -- When the handoff stops being usable.
    expires_at timestamptz NOT NULL,
    -- When BNPL recorded durable Financial Core success and entered verify_pending.
    verification_pending_at timestamptz NULL,
    -- Exclusive merchant Verify deadline computed once from verification policy.
    verification_deadline_at timestamptz NULL,
    -- Compile-time verification policy version that computed the deadline.
    verification_policy_version text NULL,
    -- How a completed checkout became terminal: merchant_verified | automatic.
    completion_method text NULL,
    -- When Partner Verify completed the checkout (merchant_verified only).
    merchant_verified_at timestamptz NULL,
    -- Authenticated partner terminal that performed Verify (merchant_verified only).
    merchant_verified_terminal_id uuid NULL,
    -- When the merchant missed the verify deadline (cancellation_pending).
    cancellation_pending_at timestamptz NULL,
    -- Local cancellation worker scheduling; not FC dispatch authority.
    cancellation_retry_at timestamptz NULL,
    cancellation_retry_generation bigint NOT NULL DEFAULT 0 CHECK (cancellation_retry_generation >= 0),
    cancellation_retry_reason text NULL CHECK (cancellation_retry_reason IN (
        'pending_outcome', 'ineligible', 'integrity_review', 'local_conflict', 'infrastructure'
    )),
    -- Always set when status is completed. Never means FC success alone.
    completed_at timestamptz NULL,
    -- When the checkout was canceled; set exactly when status is 'canceled'.
    canceled_at timestamptz NULL,
    -- Creation and update timestamps.
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    -- Who canceled the checkout when status becomes canceled.
    cancellation_reason text NULL,
    -- Merchant-communicated credit kind preference. Advisory only: it may
    -- pre-highlight an option but never selects, evaluates, or prices a kind.
    preferred_credit_kind text NULL,
    -- Customer-selected credit kind; NULL until the customer chooses on the
    -- hosted page. Replaceable on open sessions without contract/confirmation
    -- ownership via ReplaceSelectedCreditKindAndInvalidateEvaluation (clears
    -- decision_id and bumps evaluation_generation on genuine replacement).
    -- No Decision or Offer exists before this is set.
    selected_credit_kind text NULL,
    -- Exact buyer choice; never inherited from the public link.
    selected_point_plan_id uuid NULL,
    selected_point_plan_version_id uuid NULL,
    -- Increments when a new Decision evaluation is required (e.g. expired offer).
    evaluation_generation integer NOT NULL DEFAULT 1,
    CONSTRAINT fk_checkout_sessions_merchant_profile FOREIGN KEY (merchant_profile_id) REFERENCES merchant_profiles (
        id
    ),
    CONSTRAINT fk_checkout_sessions_outlet_merchant FOREIGN KEY (
        merchant_outlet_id, merchant_profile_id
    ) REFERENCES merchant_outlets (id, merchant_profile_id),
    CONSTRAINT fk_checkout_sessions_customer FOREIGN KEY (customer_id) REFERENCES customer_profiles (id),
    CONSTRAINT fk_checkout_sessions_decision FOREIGN KEY (decision_id) REFERENCES decisions (id),
    CONSTRAINT fk_checkout_sessions_contract FOREIGN KEY (contract_id) REFERENCES contracts (id),
    CONSTRAINT uq_checkout_sessions_public_token UNIQUE (public_token),
    CONSTRAINT chk_checkout_sessions_public_token_format CHECK (public_token ~ '^cs_[0-9a-f]{64}$'),
    CONSTRAINT chk_checkout_sessions_origin CHECK (origin IN ('external_partner', 'internal')),
    CONSTRAINT chk_checkout_sessions_internal_customer CHECK (origin <> 'internal' OR customer_id IS NOT NULL),
    CONSTRAINT chk_checkout_sessions_purchase_channel CHECK (purchase_channel IN ('online', 'pos', 'payment_link')),
    CONSTRAINT chk_checkout_sessions_pos_terminal CHECK (purchase_channel <> 'pos' OR merchant_terminal_id IS NOT NULL),
    CONSTRAINT chk_checkout_sessions_payment_link_fk CHECK (
        (
            purchase_channel = 'payment_link'
            AND merchant_payment_link_id IS NOT NULL
            AND merchant_terminal_id IS NULL
            AND origin = 'internal'
        )
        OR (purchase_channel <> 'payment_link' AND merchant_payment_link_id IS NULL)
    ),
    CONSTRAINT chk_checkout_sessions_exact_source CHECK (
        (merchant_outlet_id IS NOT NULL AND merchant_acceptance_point_id IS NULL)
        OR (
            merchant_outlet_id IS NULL
            AND merchant_acceptance_point_id IS NOT NULL
            AND purchase_channel = 'payment_link'
        )
    ),
    -- Point previews are never public purchases. Published Point checkouts
    -- persist their real lifecycle; immutable Point confirmation supplies authority.
    CONSTRAINT chk_checkout_sessions_point_no_payment CHECK (
        merchant_acceptance_point_id IS NULL
        OR (
            confirmation_attempt_id IS NULL
            AND (contract_id IS NULL OR decision_id IS NOT NULL)
            AND (
                (
                    idempotency_key LIKE 'point-publication-preparation:%'
                    AND status IN ('open', 'processing', 'completed', 'canceled', 'expired')
                )
                OR (idempotency_key NOT LIKE 'point-publication-preparation:%' AND status = 'unavailable')
            )
        )
    ),
    CONSTRAINT chk_checkout_sessions_customer_phone_pair CHECK (
        (customer_phone_ciphertext IS NULL) = (customer_phone_key_id IS NULL)
    ),
    CONSTRAINT chk_checkout_sessions_customer_phone_lengths CHECK (
        (customer_phone_ciphertext IS NULL OR char_length(customer_phone_ciphertext) BETWEEN 1 AND 1024)
        AND (customer_phone_key_id IS NULL OR char_length(customer_phone_key_id) BETWEEN 1 AND 128)
    ),
    CONSTRAINT chk_checkout_sessions_status CHECK (
        status IN (
            'open',
            'confirming',
            'processing',
            'verify_pending',
            'completed',
            'cancellation_pending',
            'canceled',
            'expired',
            'unavailable'
        )
    ),
    CONSTRAINT chk_checkout_sessions_confirming_attempt CHECK (
        status <> 'confirming' OR confirmation_attempt_id IS NOT NULL
    ),
    CONSTRAINT chk_checkout_sessions_currency CHECK (currency IN ('IRR', 'EUR', 'USD')),
    CONSTRAINT chk_checkout_sessions_requested_amount_minor CHECK (requested_amount_minor > 0),
    CONSTRAINT chk_checkout_sessions_text_lengths CHECK (
        char_length(idempotency_key) BETWEEN 1 AND 256
        AND char_length(merchant_order_id) BETWEEN 1 AND 256
        AND char_length(customer_reference) <= 256
        AND char_length(return_destination) BETWEEN 1 AND 64
        AND char_length(return_url) BETWEEN 1 AND 2048
        AND char_length(merchant_state) <= 256
    ),
    CONSTRAINT chk_checkout_sessions_return_destination_format CHECK (return_destination ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
    CONSTRAINT chk_checkout_sessions_cancellation_reason CHECK (
        cancellation_reason IS NULL
        OR cancellation_reason IN (
            'customer_canceled', 'merchant_canceled', 'technical_failure', 'merchant_verification_timeout'
        )
    ),
    CONSTRAINT fk_checkout_sessions_preferred_credit_kind FOREIGN KEY (preferred_credit_kind) REFERENCES credit_kinds (
        code
    ),
    CONSTRAINT fk_checkout_sessions_selected_credit_kind FOREIGN KEY (selected_credit_kind) REFERENCES credit_kinds (
        code
    ),
    CONSTRAINT fk_checkout_sessions_selected_point_plan FOREIGN KEY (
        selected_point_plan_version_id, selected_point_plan_id
    )
    REFERENCES financing_plan_versions (id, plan_id),
    CONSTRAINT chk_checkout_sessions_selected_point_plan CHECK (
        (selected_point_plan_id IS NULL AND selected_point_plan_version_id IS NULL)
        OR (
            selected_point_plan_id IS NOT NULL AND selected_point_plan_version_id IS NOT NULL
            AND merchant_acceptance_point_id IS NOT NULL AND purchase_channel = 'payment_link' AND origin = 'internal'
        )
    ),
    CONSTRAINT chk_checkout_sessions_point_description CHECK (
        point_purchase_description = '' OR merchant_acceptance_point_id IS NOT NULL
    ),
    CONSTRAINT chk_checkout_sessions_point_decision_selection CHECK (
        merchant_acceptance_point_id IS NULL OR ((decision_id IS NULL) = (selected_point_plan_version_id IS NULL))
    ),
    CONSTRAINT chk_checkout_sessions_evaluation_generation CHECK (evaluation_generation >= 1),
    CONSTRAINT chk_checkout_sessions_contract_link CHECK (
        (status NOT IN ('processing', 'verify_pending', 'completed', 'cancellation_pending') OR contract_id IS NOT NULL)
        AND (status <> 'unavailable' OR contract_id IS NULL OR merchant_acceptance_point_id IS NOT NULL)
    ),
    CONSTRAINT chk_checkout_sessions_verification_window CHECK (
        (
            status IN ('verify_pending', 'cancellation_pending')
            OR (status = 'completed' AND completion_method = 'merchant_verified')
            OR (status = 'canceled' AND cancellation_reason = 'merchant_verification_timeout')
        )
        AND verification_pending_at IS NOT NULL
        AND verification_deadline_at IS NOT NULL
        AND verification_deadline_at > verification_pending_at
        AND verification_policy_version IS NOT NULL
        AND char_length(verification_policy_version) BETWEEN 1 AND 64
        OR (
            status NOT IN ('verify_pending', 'cancellation_pending')
            AND NOT (status = 'completed' AND completion_method = 'merchant_verified')
            AND NOT (status = 'canceled' AND cancellation_reason = 'merchant_verification_timeout')
            AND verification_pending_at IS NULL
            AND verification_deadline_at IS NULL
            AND verification_policy_version IS NULL
        )
    ),
    CONSTRAINT chk_checkout_sessions_completion_method CHECK (
        completion_method IS NULL OR completion_method IN ('merchant_verified', 'automatic')
    ),
    CONSTRAINT chk_checkout_sessions_completed CHECK (
        (
            status = 'completed'
            AND completed_at IS NOT NULL
            AND completion_method IS NOT NULL
            AND cancellation_pending_at IS NULL
            AND (
                (
                    completion_method = 'merchant_verified'
                    AND merchant_verified_at IS NOT NULL
                    AND completed_at = merchant_verified_at
                    AND merchant_verified_terminal_id IS NOT NULL
                )
                OR (
                    completion_method = 'automatic'
                    AND merchant_verified_at IS NULL
                    AND merchant_verified_terminal_id IS NULL
                )
            )
        )
        OR (
            status <> 'completed'
            AND completed_at IS NULL
            AND completion_method IS NULL
            AND merchant_verified_at IS NULL
            AND merchant_verified_terminal_id IS NULL
        )
    ),
    CONSTRAINT chk_checkout_sessions_cancellation_pending CHECK (
        (
            (
                status = 'cancellation_pending'
                OR (status = 'canceled' AND cancellation_reason = 'merchant_verification_timeout')
            )
            AND cancellation_pending_at IS NOT NULL
        )
        OR (
            status <> 'cancellation_pending'
            AND NOT (status = 'canceled' AND cancellation_reason = 'merchant_verification_timeout')
            AND cancellation_pending_at IS NULL
        )
    ),
    CONSTRAINT chk_checkout_sessions_cancellation_retry CHECK (
        (
            status = 'cancellation_pending'
            AND (cancellation_retry_at IS NULL) = (cancellation_retry_generation = 0)
            AND (cancellation_retry_reason IS NULL OR cancellation_retry_generation > 0)
        )
        OR (
            status <> 'cancellation_pending'
            AND cancellation_retry_at IS NULL
            AND cancellation_retry_reason IS NULL
        )
    ),
    CONSTRAINT chk_checkout_sessions_canceled CHECK (
        (
            status = 'canceled'
            AND canceled_at IS NOT NULL
            AND cancellation_reason IS NOT NULL
            AND canceled_at >= created_at
        )
        OR (status <> 'canceled' AND canceled_at IS NULL AND cancellation_reason IS NULL)
    )
);

COMMENT ON COLUMN checkout_sessions.id IS 'Internal checkout session primary key; never exposed to merchants or browsers.';

COMMENT ON COLUMN checkout_sessions.public_token IS 'Unguessable public checkout handle (cs_<64 hex>); the only identifier shared with merchants and browsers.';

COMMENT ON COLUMN checkout_sessions.origin IS 'Create path: external_partner (phone OTP on hosted page) or internal (pre-bound resolved customer).';

COMMENT ON COLUMN checkout_sessions.purchase_channel IS 'Trusted sales channel (online, pos, payment_link). Partner Create derives it from the authenticated merchant terminal; never from the request body.';

COMMENT ON COLUMN checkout_sessions.merchant_terminal_id IS 'Partner terminal that created the session. NULL for payment_link and internal sessions; required for pos.';

COMMENT ON COLUMN checkout_sessions.merchant_payment_link_id IS 'Payment-link version that created the session. Required when purchase_channel=payment_link; NULL otherwise.';

COMMENT ON COLUMN checkout_sessions.preferred_credit_kind IS 'Advisory merchant credit kind preference. Never selects, evaluates, or prices a kind.';

COMMENT ON COLUMN checkout_sessions.selected_credit_kind IS 'Customer-selected credit kind. NULL until the customer chooses; no Decision or Offer exists before selection.';

COMMENT ON COLUMN checkout_sessions.customer_reference IS 'Optional merchant correlation handle; never used to resolve a customer identity.';

COMMENT ON COLUMN checkout_sessions.customer_phone_ciphertext IS 'Envelope-encrypted canonical E.164 customer phone supplied by the merchant for OTP verification.';

COMMENT ON COLUMN checkout_sessions.customer_phone_key_id IS 'Identifier of the key that encrypted customer_phone_ciphertext.';

-- The create idempotency key is scoped per merchant.
CREATE UNIQUE INDEX IF NOT EXISTS uq_checkout_sessions_idempotency_key ON checkout_sessions (
    merchant_profile_id, idempotency_key
);

-- At most one active session per merchant order, including post-FC verification
-- and cancellation-pending windows. Canceled, expired, unavailable, and
-- completed attempts may be followed by application-layer rules for
-- a new attempt; verified success is refused at the application layer.
CREATE UNIQUE INDEX IF NOT EXISTS uq_checkout_sessions_active_merchant_order ON checkout_sessions (
    merchant_profile_id, merchant_order_id
)
WHERE
status IN ('open', 'confirming', 'processing', 'verify_pending', 'cancellation_pending');

-- Supports the merchant verification timeout worker.
CREATE INDEX IF NOT EXISTS idx_checkout_sessions_verify_pending_deadline ON checkout_sessions (
    verification_deadline_at ASC, id ASC
)
WHERE
status = 'verify_pending';

-- Local cancellation processing claims due rows in persisted schedule order.
CREATE INDEX IF NOT EXISTS idx_checkout_sessions_cancellation_retry_due ON checkout_sessions (
    COALESCE(cancellation_retry_at, cancellation_pending_at), id
)
WHERE status = 'cancellation_pending';

-- Supports resolving the most recent session for a merchant order.
CREATE INDEX IF NOT EXISTS idx_checkout_sessions_merchant_order_created ON checkout_sessions (
    merchant_profile_id, merchant_order_id, created_at DESC, id DESC
);

-- Supports merchant-scoped listing and status dashboards.
CREATE INDEX IF NOT EXISTS idx_checkout_sessions_merchant_status_created ON checkout_sessions (
    merchant_profile_id, status, created_at DESC, id DESC
);

-- Supports resolving the customer's own hosted checkouts.
CREATE INDEX IF NOT EXISTS idx_checkout_sessions_customer_status ON checkout_sessions (customer_id, status)
WHERE
customer_id IS NOT NULL;

-- Supports expiring open handoffs whose lifetime elapsed.
CREATE INDEX IF NOT EXISTS idx_checkout_sessions_open_expires_at ON checkout_sessions (expires_at)
WHERE
status = 'open';

-- Supports resolving a checkout from its Decision or Contract.
CREATE INDEX IF NOT EXISTS idx_checkout_sessions_decision_id ON checkout_sessions (decision_id)
WHERE
decision_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_checkout_sessions_contract_id ON checkout_sessions (contract_id)
WHERE
contract_id IS NOT NULL;

-- -----------------------------------------------------------------------------
-- One unresolved financial checkout per legal person across accounts and kinds.
-- -----------------------------------------------------------------------------
-- Opening, evaluating and selecting an offer do not reserve credit. A claim
-- begins with financial admission; historical claims survive safe termination.
CREATE TABLE IF NOT EXISTS credit_owner_checkout_claims (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    credit_owner_id uuid NOT NULL REFERENCES credit_owners (id),
    checkout_session_id uuid NOT NULL REFERENCES checkout_sessions (id),
    acquired_at timestamptz NOT NULL DEFAULT now(),
    released_at timestamptz NULL,
    CONSTRAINT chk_checkout_claim_release_chronology CHECK (released_at IS NULL OR released_at >= acquired_at)
);

CREATE UNIQUE INDEX uq_checkout_claim_active_owner
ON credit_owner_checkout_claims (credit_owner_id) WHERE released_at IS NULL;

-- A safely reopened unlinked checkout may acquire a fresh historical claim.
CREATE UNIQUE INDEX uq_checkout_claim_active_session
ON credit_owner_checkout_claims (checkout_session_id) WHERE released_at IS NULL;

CREATE OR REPLACE FUNCTION bnpl.guard_checkout_claim_history() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.released_at IS NOT NULL OR NOT EXISTS (
            SELECT 1 FROM bnpl.checkout_sessions cs
            JOIN bnpl.customer_profiles cp ON cp.id = cs.customer_id
            LEFT JOIN bnpl.contracts c ON c.id = cs.contract_id
            WHERE cs.id = NEW.checkout_session_id AND cp.credit_owner_id = NEW.credit_owner_id
              AND (cs.status IN ('confirming', 'processing') OR (cs.status = 'open' AND c.status = 'payment_pending'))
              AND (c.id IS NULL OR c.status = 'payment_pending')
        ) THEN
            RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'checkout_claim_requires_admission', MESSAGE = 'Checkout claim requires financial admission for its Credit Owner';
        END IF;
        RETURN NEW;
    END IF;
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'checkout_claim_history_immutable', MESSAGE = 'Checkout claim evidence cannot be deleted';
    END IF;
    IF OLD.id IS DISTINCT FROM NEW.id
       OR OLD.credit_owner_id IS DISTINCT FROM NEW.credit_owner_id
       OR OLD.checkout_session_id IS DISTINCT FROM NEW.checkout_session_id
       OR OLD.acquired_at IS DISTINCT FROM NEW.acquired_at
       OR OLD.released_at IS NOT NULL
       OR NEW.released_at IS NULL
       OR NOT EXISTS (
           SELECT 1 FROM bnpl.checkout_sessions cs
           LEFT JOIN bnpl.contracts c ON c.id = cs.contract_id
           WHERE cs.id = NEW.checkout_session_id AND (
               -- A safe unlinked reopen invalidates the old confirmation attempt.
               (c.id IS NULL AND (cs.status IN ('canceled', 'expired', 'unavailable')
                   OR (cs.status = 'open' AND cs.confirmation_attempt_id IS NULL)))
               OR (cs.status IN ('canceled', 'expired') AND c.status IN ('canceled', 'expired')
                   AND c.activated_at IS NULL AND c.financial_merchant_entitlement_id IS NULL
                   AND c.financial_receivable_id IS NULL AND c.successful_financial_payment_attempt_id IS NULL
                   AND (c.financial_payment_intent_id IS NULL OR EXISTS (SELECT 1 FROM bnpl.payment_attempts pa
                       WHERE pa.contract_id=c.id AND pa.financial_payment_intent_id=c.financial_payment_intent_id
                           AND pa.financial_outcome_resolved AND pa.state IN ('failed','canceled')))
                   AND NOT EXISTS (SELECT 1 FROM bnpl.payment_attempts pa WHERE pa.contract_id=c.id
                       AND (pa.state NOT IN ('failed', 'canceled') OR NOT pa.financial_outcome_resolved
                           OR pa.financial_positive_observed_at IS NOT NULL OR pa.financial_paid_at IS NOT NULL OR pa.applied_at IS NOT NULL)))
               OR (c.status IN ('active', 'defaulted', 'completed', 'canceling')
                   AND c.credit_owner_id = NEW.credit_owner_id AND c.activated_at IS NOT NULL
                   AND c.financial_merchant_entitlement_id IS NOT NULL
                   AND (c.remaining_principal_amount_minor = 0 OR EXISTS (
                       SELECT 1 FROM bnpl.credit_transactions ct
                       WHERE ct.credit_account_id=c.credit_account_id AND ct.type='exposure_increased'
                         AND ct.reason_code='contract_activated' AND ct.reference_type='contract'
                         AND ct.reference_id=c.id AND ct.amount_minor >= c.remaining_principal_amount_minor)))
           )
       ) THEN
        RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'checkout_claim_release_before_terminal', MESSAGE = 'Checkout claim requires safe termination or committed financial exposure';
    END IF;
    RETURN NEW;
END
$body$;

CREATE TRIGGER credit_owner_checkout_claims_immutable
BEFORE INSERT OR UPDATE OR DELETE ON credit_owner_checkout_claims FOR EACH ROW
EXECUTE FUNCTION bnpl.guard_checkout_claim_history();

-- The session transition and the person-wide uniqueness check commit together.
-- Keep the claim during an open linked retry; only the exact Session releases it.
CREATE OR REPLACE FUNCTION bnpl.maintain_credit_owner_checkout_claim() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
DECLARE owner_id uuid;
DECLARE holder_id uuid;
BEGIN
    IF TG_OP = 'UPDATE' AND OLD.customer_id IS NOT NULL AND NEW.customer_id IS DISTINCT FROM OLD.customer_id THEN
        RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'checkout_bound_customer_immutable', MESSAGE = 'Bound checkout customer is immutable';
    END IF;
    IF NEW.customer_id IS NULL THEN
        RETURN NEW;
    END IF;

    -- Opening, binding, offer evaluation and ordinary metadata updates never
    -- touch the claims index. Only actual financial lifecycle changes do.
    IF NEW.status='open' AND NEW.contract_id IS NULL AND NEW.confirmation_attempt_id IS NULL THEN
        IF TG_OP='INSERT' THEN
            RETURN NEW;
        END IF;
        IF OLD.status='open' AND OLD.contract_id IS NULL AND OLD.confirmation_attempt_id IS NULL THEN
            RETURN NEW;
        END IF;
    END IF;
    IF TG_OP='UPDATE' AND OLD.status=NEW.status AND OLD.contract_id IS NOT DISTINCT FROM NEW.contract_id
       AND OLD.customer_id IS NOT DISTINCT FROM NEW.customer_id
       AND OLD.confirmation_attempt_id IS NOT DISTINCT FROM NEW.confirmation_attempt_id THEN
        RETURN NEW;
    END IF;

    IF NEW.status IN ('completed', 'verify_pending', 'cancellation_pending') AND NOT EXISTS (
        SELECT 1 FROM bnpl.contracts c WHERE c.id=NEW.contract_id AND c.financial_merchant_entitlement_id IS NOT NULL
    ) THEN
        RETURN NEW;
    END IF;
    IF NEW.status IN ('completed', 'canceled', 'expired', 'unavailable', 'verify_pending', 'cancellation_pending')
       OR (NEW.status = 'open' AND NEW.contract_id IS NULL AND NEW.confirmation_attempt_id IS NULL) THEN
        UPDATE bnpl.credit_owner_checkout_claims
        SET released_at = greatest(clock_timestamp(), acquired_at)
        WHERE checkout_session_id = NEW.id AND released_at IS NULL;
        RETURN NEW;
    END IF;

    IF (NEW.status NOT IN ('confirming', 'processing') AND NOT (NEW.status = 'open' AND NEW.contract_id IS NOT NULL))
       OR (NEW.contract_id IS NOT NULL AND NOT EXISTS (
           SELECT 1 FROM bnpl.contracts c WHERE c.id=NEW.contract_id AND c.status='payment_pending')) THEN
        RETURN NEW;
    END IF;

    SELECT credit_owner_id INTO STRICT owner_id FROM bnpl.customer_profiles WHERE id = NEW.customer_id;
    INSERT INTO bnpl.credit_owner_checkout_claims (credit_owner_id, checkout_session_id, acquired_at)
    VALUES (owner_id, NEW.id, clock_timestamp())
    ON CONFLICT DO NOTHING;

    SELECT checkout_session_id INTO holder_id
    FROM bnpl.credit_owner_checkout_claims
    WHERE credit_owner_id = owner_id AND released_at IS NULL;
    IF holder_id IS DISTINCT FROM NEW.id THEN
        RAISE EXCEPTION USING ERRCODE = '23505', CONSTRAINT = 'credit_owner_checkout_in_progress', MESSAGE = 'A credit purchase is already in progress for this person';
    END IF;
    RETURN NEW;
END
$body$;

CREATE TRIGGER checkout_sessions_person_claim
AFTER INSERT OR UPDATE ON checkout_sessions FOR EACH ROW
EXECUTE FUNCTION bnpl.maintain_credit_owner_checkout_claim();

-- Activation may precede the hosted status projection. Release at the same
-- transaction commit, after entitlement and exposure have both been persisted.
CREATE FUNCTION bnpl.release_checkout_claim_after_activation() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF NEW.status = 'active' AND NEW.financial_merchant_entitlement_id IS NOT NULL
       AND (OLD.status IS DISTINCT FROM NEW.status
            OR OLD.financial_merchant_entitlement_id IS DISTINCT FROM NEW.financial_merchant_entitlement_id) THEN
        UPDATE bnpl.credit_owner_checkout_claims coc
        SET released_at = greatest(clock_timestamp(), coc.acquired_at)
        FROM bnpl.checkout_sessions cs
        WHERE cs.contract_id=NEW.id AND coc.checkout_session_id=cs.id
          AND coc.credit_owner_id=NEW.credit_owner_id AND coc.released_at IS NULL;
    END IF;
    RETURN NEW;
END
$body$;

CREATE CONSTRAINT TRIGGER release_checkout_claim_after_activation
AFTER UPDATE ON contracts DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION bnpl.release_checkout_claim_after_activation();

-- -----------------------------------------------------------------------------
-- OTP challenges
-- -----------------------------------------------------------------------------
-- Durable one-time-code state for reusable OTP purposes. One row per
-- (purpose, subject_key). Plaintext codes are never stored; only a keyed
-- verifier of domain-separated material is persisted.
--
-- purpose = hosted_checkout_confirm → subject_key is the public checkout token.
CREATE TABLE IF NOT EXISTS otp_challenges (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    purpose text NOT NULL,
    subject_key text NOT NULL,
    context_version text NOT NULL DEFAULT '',
    issue_id text NULL,
    verifier text NULL,
    expires_at timestamptz NULL,
    next_issue_at timestamptz NULL,
    notification_accepted_at timestamptz NULL,
    verified_at timestamptz NULL,
    attempt_count integer NOT NULL DEFAULT 0,
    notification_request_id text NULL,
    send_count integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT uq_otp_challenges_purpose_subject UNIQUE (purpose, subject_key),
    CONSTRAINT chk_otp_challenges_purpose CHECK (purpose IN ('hosted_checkout_confirm')),
    CONSTRAINT chk_otp_challenges_subject_key_length CHECK (char_length(subject_key) BETWEEN 1 AND 256),
    CONSTRAINT chk_otp_challenges_context_version_length CHECK (char_length(context_version) <= 128),
    CONSTRAINT chk_otp_challenges_attempt_count CHECK (attempt_count >= 0),
    CONSTRAINT chk_otp_challenges_issued CHECK (
        (verifier IS NULL) = (expires_at IS NULL)
        AND (verifier IS NULL) = (issue_id IS NULL)
        AND (verifier IS NULL OR next_issue_at IS NOT NULL)
    ),
    CONSTRAINT chk_otp_challenges_issue_id_format CHECK (issue_id IS NULL OR issue_id ~ '^oi_[0-9a-f]{32}$'),
    CONSTRAINT chk_otp_challenges_lengths CHECK (
        (verifier IS NULL OR char_length(verifier) BETWEEN 1 AND 256)
        AND (notification_request_id IS NULL OR char_length(notification_request_id) BETWEEN 1 AND 1024)
    ),
    CONSTRAINT chk_otp_challenges_send_count CHECK (send_count >= 0)
);

COMMENT ON TABLE otp_challenges IS 'Reusable OTP challenge state (one row per purpose/subject). Plaintext codes are never stored.';

COMMENT ON COLUMN otp_challenges.subject_key IS 'Opaque application subject identity for the purpose (e.g. public checkout token).';

COMMENT ON COLUMN otp_challenges.context_version IS 'Opaque application binding (e.g. evaluation generation text). Empty until first issue.';

COMMENT ON COLUMN otp_challenges.issue_id IS 'Opaque identity of the currently issued OTP (oi_<32 hex>); notification CAS is scoped to it.';

COMMENT ON COLUMN otp_challenges.verifier IS 'Keyed hash of the currently issued OTP; the plaintext code is never stored.';

COMMENT ON COLUMN otp_challenges.next_issue_at IS 'Earliest instant another OTP may be issued; set to the original issuance expiry and preserved across successful verification.';

-- -----------------------------------------------------------------------------
-- OTP rate limits
-- -----------------------------------------------------------------------------
-- Cross-subject OTP send budgets shared by all BNPL replicas. One durable
-- counter row per (scope, scope_key) uses a resettable fixed window so replicas
-- share the same budget without an in-memory map and without unbounded history.
--
-- scope = phone    → scope_key is a keyed HMAC fingerprint of the E.164 phone
--                    (never the raw phone; domain-separated material).
-- scope = merchant → scope_key is the merchant_profiles.id UUID text.
--
-- There is deliberately no IP- or device-based scope.
CREATE TABLE IF NOT EXISTS otp_rate_limits (
    scope text NOT NULL,
    scope_key text NOT NULL,
    window_started_at timestamptz NOT NULL,
    send_count integer NOT NULL DEFAULT 0,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (scope, scope_key),
    CONSTRAINT chk_otp_rate_limits_scope CHECK (scope IN ('phone', 'merchant')),
    CONSTRAINT chk_otp_rate_limits_scope_key_length CHECK (char_length(scope_key) BETWEEN 1 AND 256),
    CONSTRAINT chk_otp_rate_limits_send_count CHECK (send_count >= 0)
);

COMMENT ON TABLE otp_rate_limits IS 'Cross-subject OTP send budgets (phone fingerprint and merchant). Fixed-window counters shared by all BNPL replicas; no IP scope.';

COMMENT ON COLUMN otp_rate_limits.scope_key IS 'Opaque bucket key: keyed phone fingerprint or merchant profile UUID text. Never a raw phone number.';

-- -----------------------------------------------------------------------------
-- Merchant Terminals
-- -----------------------------------------------------------------------------
-- Persistent partner integration identity belonging to an Outlet. One effective
-- terminal per outlet. Used by runtime /api/v1/partner/** authentication
-- (X-Terminal-Id + X-API-Key). Terminal lifecycle APIs
-- (provision/rotate/retire/get) are Merchant Admin Panel operations and do NOT
-- use partner API-key authentication.
CREATE TABLE IF NOT EXISTS merchant_terminals (
    -- Internal primary key; never presented to partners.
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Owning outlet (merchant_outlets.id).
    merchant_outlet_id uuid NOT NULL,
    -- Merchant Service identity (merchant_profiles.external_merchant_id);
    -- fk_merchant_terminals_outlet_merchant guarantees it owns merchant_outlet_id.
    external_merchant_id uuid NOT NULL,
    -- Public numeric terminal identifier. Immutable once issued, random,
    -- NOT a secret, and never rotated with the API key. Presented as
    -- X-Terminal-Id on partner runtime requests.
    terminal_id bigint NOT NULL,
    -- Trusted PurchaseChannel for Partner Create (online | pos). Set at
    -- provisioning by the Merchant Admin Panel; payment_link is never a
    -- terminal channel.
    channel text NOT NULL,
    -- Whether the terminal may authenticate partner requests
    -- (active | suspended | revoked). Suspend/revoke APIs are deferred;
    -- status still gates authentication.
    status text NOT NULL,
    -- Row lifecycle timestamps.
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT uq_merchant_terminals_outlet_id UNIQUE (merchant_outlet_id),
    CONSTRAINT uq_merchant_terminals_terminal_id UNIQUE (terminal_id),
    -- Composite parent key: checkout_sessions reference (terminal, outlet) so a
    -- session can never name a terminal of another outlet.
    CONSTRAINT uq_merchant_terminals_id_outlet UNIQUE (id, merchant_outlet_id),
    CONSTRAINT chk_merchant_terminals_terminal_id CHECK (terminal_id > 0),
    CONSTRAINT chk_merchant_terminals_channel CHECK (channel IN ('online', 'pos')),
    CONSTRAINT chk_merchant_terminals_status CHECK (status IN ('active', 'suspended', 'revoked')),
    CONSTRAINT fk_merchant_terminals_outlet_merchant FOREIGN KEY (
        merchant_outlet_id, external_merchant_id
    ) REFERENCES merchant_outlets (id, external_merchant_id)
);

COMMENT ON TABLE merchant_terminals IS 'Persistent partner integration identity for an outlet; one terminal per outlet.';

COMMENT ON COLUMN merchant_terminals.terminal_id IS 'Public immutable non-secret terminal identifier used as X-Terminal-Id; never rotated with API keys.';

COMMENT ON COLUMN merchant_terminals.channel IS 'Trusted PurchaseChannel for Partner Create (online or pos). payment_link is never a terminal channel.';

-- checkout_sessions is declared before merchant_terminals, so its terminal FK is attached here.
ALTER TABLE checkout_sessions
ADD CONSTRAINT fk_checkout_sessions_merchant_terminal FOREIGN KEY (
    merchant_terminal_id, merchant_outlet_id
) REFERENCES merchant_terminals (id, merchant_outlet_id);

COMMENT ON COLUMN merchant_terminals.status IS 'Lifecycle gate for partner authentication (active, suspended, revoked).';

COMMENT ON COLUMN merchant_terminals.merchant_outlet_id IS 'Outlet that owns this partner terminal; uniqueness enforces one effective terminal per outlet.';

-- -----------------------------------------------------------------------------
-- Merchant Terminal Credentials
-- -----------------------------------------------------------------------------
-- Credential lifecycle/history for a Merchant Terminal. Stores an irreversible
-- verifier of the API key only; plaintext API keys must never appear here.
CREATE TABLE IF NOT EXISTS merchant_terminal_credentials (
    -- Unique credential identifier assigned by the database.
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Terminal this credential authenticates.
    merchant_terminal_id uuid NOT NULL REFERENCES merchant_terminals (id),
    -- Monotonic credential generation within the terminal (starts at 1).
    version bigint NOT NULL,
    -- Irreversible verifier of the API key (self-describing peppered HMAC).
    -- Format: hmac-sha256:<pepper_key_id>:<hex_digest>. Never plaintext.
    api_key_hash text NOT NULL,
    -- Lifecycle: active | retiring | retired | revoked.
    status text NOT NULL,
    -- When the credential was created and became usable.
    created_at timestamptz NOT NULL DEFAULT now(),
    activated_at timestamptz NOT NULL,
    -- Deadline until which a RETIRING credential may still authenticate.
    -- Required when status = retiring; NULL for active.
    retire_at timestamptz,
    -- When the credential became permanently unusable (retired).
    retired_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT uq_merchant_terminal_credentials_version UNIQUE (merchant_terminal_id, version),
    CONSTRAINT chk_merchant_terminal_credentials_version CHECK (version > 0),
    CONSTRAINT chk_merchant_terminal_credentials_status CHECK (status IN ('active', 'retiring', 'retired', 'revoked')),
    CONSTRAINT chk_merchant_terminal_credentials_retiring CHECK (status <> 'retiring' OR retire_at IS NOT NULL),
    CONSTRAINT chk_merchant_terminal_credentials_retired CHECK (status <> 'retired' OR retired_at IS NOT NULL),
    CONSTRAINT chk_merchant_terminal_credentials_active CHECK (
        status <> 'active' OR (retire_at IS NULL AND retired_at IS NULL)
    )
);

COMMENT ON TABLE merchant_terminal_credentials IS 'Versioned API-key verifier history for a merchant terminal; plaintext keys are never stored.';

COMMENT ON COLUMN merchant_terminal_credentials.api_key_hash IS 'Irreversible peppered HMAC verifier (hmac-sha256:<pepper_key_id>:<digest>); never plaintext.';

COMMENT ON COLUMN merchant_terminal_credentials.version IS 'Monotonically increasing credential generation within the terminal.';

COMMENT ON COLUMN merchant_terminal_credentials.status IS 'active | retiring | retired | revoked credential lifecycle state.';

COMMENT ON COLUMN merchant_terminal_credentials.retire_at IS 'Deadline until which a retiring credential may still authenticate.';

COMMENT ON COLUMN merchant_terminal_credentials.retired_at IS 'Time the credential became permanently unusable.';

-- Supports auth lookup of acceptable credentials for a terminal.
CREATE INDEX IF NOT EXISTS idx_merchant_terminal_credentials_terminal_status ON merchant_terminal_credentials (
    merchant_terminal_id, status
);

-- At most one active credential per terminal.
CREATE UNIQUE INDEX IF NOT EXISTS uq_merchant_terminal_credentials_active ON merchant_terminal_credentials (
    merchant_terminal_id
)
WHERE
status = 'active';

-- At most one retiring credential per terminal (defense-in-depth with use case).
CREATE UNIQUE INDEX IF NOT EXISTS uq_merchant_terminal_credentials_retiring ON merchant_terminal_credentials (
    merchant_terminal_id
)
WHERE
status = 'retiring';

-- -----------------------------------------------------------------------------
-- Merchant Terminal Issuance Deliveries
-- -----------------------------------------------------------------------------
-- Temporary recoverable delivery record used ONLY to safely replay the same
-- API key after an idempotent Provision/Rotate HTTP response is lost.
-- This table is NOT an authentication source of truth. Ciphertext is temporary;
-- after the replay window the secret material is scrubbed (tombstone) while
-- idempotency history remains so the same Idempotency-Key cannot mint a new
-- credential.
CREATE TABLE IF NOT EXISTS merchant_terminal_issuance_deliveries (
    -- Unique delivery identifier assigned by the database.
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Terminal the issuance belongs to.
    merchant_terminal_id uuid NOT NULL REFERENCES merchant_terminals (id),
    -- Credential created by the issuance.
    credential_id uuid NOT NULL REFERENCES merchant_terminal_credentials (id),
    -- Caller-supplied idempotency key scoped to the terminal (namespaced by
    -- operation prefix in application code).
    idempotency_key text NOT NULL,
    -- Canonical request fingerprint of the provisioning/rotation semantics.
    -- Same key + different fingerprint => idempotency conflict.
    request_fingerprint text NOT NULL,
    -- Encrypted API key held only for the replay window. NULL after purge.
    api_key_ciphertext text,
    -- Encryption key id that produced api_key_ciphertext. NULL after purge.
    api_key_encryption_key_id text,
    -- Deadline after which the ciphertext must never be replayed (even if
    -- still physically present before the cleanup worker runs).
    expires_at timestamptz NOT NULL,
    -- First time BNPL extracted the secret to build an issuance response.
    -- Does not prove the merchant received the HTTP response. Does not block
    -- further replays inside the window.
    consumed_at timestamptz,
    -- When secret-bearing columns were scrubbed. Non-NULL marks a tombstone.
    purged_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT uq_merchant_terminal_issuance_deliveries_idempotency UNIQUE (merchant_terminal_id, idempotency_key),
    -- Unpurged deliveries must carry ciphertext material; purged tombstones
    -- must have secret columns cleared and purged_at set.
    CONSTRAINT chk_merchant_terminal_issuance_deliveries_purge CHECK (
        (purged_at IS NULL AND api_key_ciphertext IS NOT NULL AND api_key_encryption_key_id IS NOT NULL)
        OR (purged_at IS NOT NULL AND api_key_ciphertext IS NULL AND api_key_encryption_key_id IS NULL)
    )
);

COMMENT ON TABLE merchant_terminal_issuance_deliveries IS 'Temporary encrypted API-key delivery for idempotent Provision/Rotate replay; not an auth source of truth.';

COMMENT ON COLUMN merchant_terminal_issuance_deliveries.idempotency_key IS 'Caller Idempotency-Key scoped to the terminal; retained on tombstones to block re-issuance.';

COMMENT ON COLUMN merchant_terminal_issuance_deliveries.request_fingerprint IS 'Canonical fingerprint of issuance request semantics; mismatch with same key is an idempotency conflict.';

COMMENT ON COLUMN merchant_terminal_issuance_deliveries.api_key_ciphertext IS 'Temporary encrypted API key for replay; scrubbed to NULL after expiry (tombstone).';

COMMENT ON COLUMN merchant_terminal_issuance_deliveries.api_key_encryption_key_id IS 'Secret-box key id for api_key_ciphertext; scrubbed with the ciphertext.';

COMMENT ON COLUMN merchant_terminal_issuance_deliveries.expires_at IS 'Replay deadline; expired deliveries must never return a secret even before physical scrub.';

COMMENT ON COLUMN merchant_terminal_issuance_deliveries.consumed_at IS 'First time the secret was used to build a response; does not block in-window replay.';

COMMENT ON COLUMN merchant_terminal_issuance_deliveries.purged_at IS 'When ciphertext was scrubbed; non-NULL row is an idempotency tombstone.';

-- Supports scrubbing expired, still-unpurged deliveries.
CREATE INDEX IF NOT EXISTS idx_merchant_terminal_issuance_deliveries_expires_unpurged ON merchant_terminal_issuance_deliveries (
    expires_at
)
WHERE
purged_at IS NULL;

-- -----------------------------------------------------------------------------
-- Merchant Terminal Permissions
-- -----------------------------------------------------------------------------
-- Server-side authorization grants for a partner terminal. The API key is only
-- an authentication secret: it does not encode permissions, and credential
-- rotation must not change these rows. Assignments are written by BNPL
-- (provision / future admin flows), never by partner request headers.
CREATE TABLE IF NOT EXISTS merchant_terminal_permissions (
    -- Unique assignment identifier.
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Terminal that receives the permission (not a credential version).
    merchant_terminal_id uuid NOT NULL REFERENCES merchant_terminals (id),
    -- Catalog wire permission code (for example bnpl:checkoutsessions:create:merchant).
    -- Unknown codes must not be treated as grants by application code.
    permission text NOT NULL,
    -- When the assignment was persisted.
    created_at timestamptz NOT NULL DEFAULT now(),
    -- NULL means active; re-granting after revocation preserves history.
    revoked_at timestamptz NULL,
    CONSTRAINT chk_merchant_terminal_permissions_permission CHECK (
        char_length(permission) BETWEEN 1 AND 128 AND permission ~ '^bnpl(:[a-z0-9]+)+$'
    )
);

COMMENT ON TABLE merchant_terminal_permissions IS 'Server-controlled partner terminal permission grants; independent of API-key credential versions.';

COMMENT ON COLUMN merchant_terminal_permissions.merchant_terminal_id IS 'Owning terminal; permissions survive credential rotation.';

COMMENT ON COLUMN merchant_terminal_permissions.permission IS 'BNPL catalog wire permission code assigned to the terminal.';

COMMENT ON COLUMN merchant_terminal_permissions.created_at IS 'When BNPL persisted this assignment.';

COMMENT ON COLUMN merchant_terminal_permissions.revoked_at IS 'Revocation evidence; NULL is active. Regrant creates a new assignment.';

CREATE UNIQUE INDEX uq_merchant_terminal_permissions_active ON merchant_terminal_permissions (
    merchant_terminal_id, permission
)
WHERE
revoked_at IS NULL;

-- Auth lookup of all grants for one terminal.
CREATE INDEX IF NOT EXISTS idx_merchant_terminal_permissions_terminal ON merchant_terminal_permissions (
    merchant_terminal_id
);

-- -----------------------------------------------------------------------------
-- Merchant Payment Links (self-referencing versions)
-- -----------------------------------------------------------------------------
-- Logical payment links are versioned in-place. root_link_id identifies the
-- chain; previous_link_id chains rotations. Exactly one active version per
-- root. public_token is high-entropy and globally unique; never log it.
CREATE TABLE IF NOT EXISTS merchant_payment_links (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    merchant_profile_id uuid NOT NULL,
    merchant_outlet_id uuid NULL,
    merchant_acceptance_point_id uuid NULL,
    -- Publication is explicit and immutable; prepared links carry no activation revision.
    point_activation_revision bigint NULL,
    point_activation_status text GENERATED ALWAYS AS ('active') STORED,
    external_merchant_id uuid NOT NULL,
    external_outlet_id uuid NULL,
    -- Trusted checkout channel stamped for sessions created from this link.
    purchase_channel text NOT NULL DEFAULT 'payment_link',
    -- High-entropy opaque public token. Unique globally. Never log.
    public_token text NOT NULL,
    root_link_id uuid NOT NULL,
    previous_link_id uuid NULL,
    version bigint NOT NULL,
    previous_version bigint GENERATED ALWAYS AS (version - 1) STORED,
    root_version bigint GENERATED ALWAYS AS (1) STORED,
    status text NOT NULL,
    valid_from timestamptz NOT NULL,
    valid_until timestamptz NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT uq_merchant_payment_links_public_token UNIQUE (public_token),
    CONSTRAINT uq_merchant_payment_links_root_version UNIQUE (root_link_id, version),
    CONSTRAINT uq_merchant_payment_links_version_identity UNIQUE (id, root_link_id, version),
    CONSTRAINT uq_merchant_payment_links_root_attribution UNIQUE (id, version, merchant_outlet_id),
    CONSTRAINT uq_payment_links_point_root UNIQUE (id, version, merchant_acceptance_point_id),
    CONSTRAINT uq_payment_links_point_checkout UNIQUE (id, merchant_profile_id, merchant_acceptance_point_id),
    CONSTRAINT uq_merchant_payment_links_checkout_attribution UNIQUE (id, merchant_profile_id, merchant_outlet_id),
    CONSTRAINT uq_merchant_payment_links_issuance_attribution UNIQUE (id, root_link_id, external_merchant_id),
    CONSTRAINT fk_merchant_payment_links_outlet_profile FOREIGN KEY (merchant_outlet_id, merchant_profile_id)
    REFERENCES merchant_outlets (id, merchant_profile_id),
    CONSTRAINT fk_merchant_payment_links_outlet_merchant FOREIGN KEY (merchant_outlet_id, external_merchant_id)
    REFERENCES merchant_outlets (id, external_merchant_id),
    CONSTRAINT fk_merchant_payment_links_outlet_external FOREIGN KEY (merchant_outlet_id, external_outlet_id)
    REFERENCES merchant_outlets (id, external_outlet_id),
    CONSTRAINT fk_merchant_payment_links_root FOREIGN KEY (root_link_id, root_version, merchant_outlet_id)
    REFERENCES merchant_payment_links (id, version, merchant_outlet_id),
    CONSTRAINT fk_payment_links_point_owner FOREIGN KEY (
        merchant_acceptance_point_id, merchant_profile_id, external_merchant_id
    )
    REFERENCES merchant_acceptance_points (id, merchant_profile_id, external_merchant_id),
    CONSTRAINT fk_payment_links_point_activation FOREIGN KEY
    (merchant_acceptance_point_id, point_activation_revision, point_activation_status)
    REFERENCES merchant_acceptance_point_lifecycle (acceptance_point_id, revision, to_status),
    CONSTRAINT fk_payment_links_point_root FOREIGN KEY (root_link_id, root_version, merchant_acceptance_point_id)
    REFERENCES merchant_payment_links (id, version, merchant_acceptance_point_id),
    CONSTRAINT fk_merchant_payment_links_previous FOREIGN KEY (previous_link_id, root_link_id, previous_version)
    REFERENCES merchant_payment_links (id, root_link_id, version),
    CONSTRAINT chk_payment_links_exact_source CHECK (
        (merchant_outlet_id IS NOT NULL AND external_outlet_id IS NOT NULL AND merchant_acceptance_point_id IS NULL)
        OR (merchant_outlet_id IS NULL AND external_outlet_id IS NULL AND merchant_acceptance_point_id IS NOT NULL)
    ),
    CONSTRAINT chk_payment_links_point_publication CHECK (
        point_activation_revision IS NULL
        OR (
            merchant_acceptance_point_id IS NOT NULL AND point_activation_revision > 0 AND version >= 1
        )
    ),
    CONSTRAINT chk_merchant_payment_links_version CHECK (version > 0),
    CONSTRAINT chk_merchant_payment_links_purchase_channel CHECK (purchase_channel = 'payment_link'),
    CONSTRAINT chk_merchant_payment_links_status CHECK (status IN ('active', 'retiring', 'expired', 'revoked')),
    CONSTRAINT chk_merchant_payment_links_public_token CHECK (
        char_length(public_token) BETWEEN 16 AND 128
    ),
    CONSTRAINT chk_merchant_payment_links_retiring CHECK (
        status <> 'retiring' OR valid_until IS NOT NULL
    ),
    CONSTRAINT chk_merchant_payment_links_active CHECK (
        status <> 'active' OR valid_until IS NULL
    ),
    CONSTRAINT chk_merchant_payment_links_chain CHECK (
        (version = 1 AND previous_link_id IS NULL AND root_link_id = id)
        OR (version > 1 AND previous_link_id IS NOT NULL)
    )
);

COMMENT ON TABLE merchant_payment_links IS 'Versioned merchant payment links; rotation history is self-referencing in the same table.';

COMMENT ON COLUMN merchant_payment_links.public_token IS 'High-entropy globally unique public token; never log.';

COMMENT ON COLUMN merchant_payment_links.root_link_id IS 'Logical link identity; version 1 points to itself.';

COMMENT ON COLUMN merchant_payment_links.previous_link_id IS 'Immediately superseded version in the rotation chain.';

COMMENT ON COLUMN merchant_payment_links.purchase_channel IS 'Trusted channel context for checkout sessions created from this link (always payment_link).';

COMMENT ON COLUMN merchant_payment_links.status IS 'active | retiring | expired | revoked payment-link lifecycle state.';

COMMENT ON COLUMN merchant_payment_links.valid_until IS 'Deadline until which a retiring version remains accepted.';

-- Terminal versions are immutable; a lifecycle write may not re-open them.
CREATE OR REPLACE FUNCTION bnpl.enforce_merchant_payment_link_lifecycle()
RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, bnpl
AS $body$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.merchant_acceptance_point_id IS NOT NULL THEN
            PERFORM 1 FROM bnpl.merchant_profiles WHERE id = NEW.merchant_profile_id FOR NO KEY UPDATE;
            IF EXISTS (
                SELECT 1 FROM bnpl.merchant_acceptance_points p
                WHERE p.id = NEW.merchant_acceptance_point_id
                  AND bnpl.merchant_point_channel_held(p.external_merchant_id, p.external_sales_channel_id)
            ) THEN
                RAISE EXCEPTION 'administrative channel suspension prevents Point link creation'
                    USING ERRCODE = '23514', CONSTRAINT = 'enforce_merchant_payment_link_lifecycle';
            END IF;
        END IF;
        IF NEW.point_activation_revision IS NOT NULL THEN
            -- Serialize with lifecycle and eligibility commands using the same profile fence.
            PERFORM 1 FROM bnpl.merchant_profiles WHERE id = NEW.merchant_profile_id FOR NO KEY UPDATE;
            IF NEW.status <> 'active' OR NOT EXISTS (
                SELECT 1
                FROM bnpl.merchant_acceptance_points point
                JOIN LATERAL (
                    SELECT e.revision, e.to_status, e.occurred_at, e.activation_evidence
                    FROM bnpl.merchant_acceptance_point_lifecycle e
                    WHERE e.acceptance_point_id = point.id AND e.merchant_profile_id = point.merchant_profile_id
                    ORDER BY e.revision DESC LIMIT 1
                ) latest ON latest.to_status = 'active' AND latest.revision = NEW.point_activation_revision
                WHERE point.id = NEW.merchant_acceptance_point_id
                    AND point.merchant_profile_id = NEW.merchant_profile_id
                    AND point.external_merchant_id = NEW.external_merchant_id
                    AND NEW.valid_from >= latest.occurred_at
                    AND EXISTS (
                        SELECT 1 FROM bnpl.point_live_plan_evidence(point.id, NEW.point_activation_revision, NEW.valid_from) plan
                    )
            ) THEN
                RAISE EXCEPTION 'point payment link requires the current active revision'
                    USING ERRCODE = '23514', CONSTRAINT = 'guard_point_payment_link_publication';
            END IF;

            IF NEW.version > 1 AND NOT EXISTS (
                SELECT 1 FROM bnpl.merchant_payment_links root
                WHERE root.id = NEW.root_link_id
                    AND root.merchant_acceptance_point_id = NEW.merchant_acceptance_point_id
                    AND root.point_activation_revision = NEW.point_activation_revision
            ) THEN
                RAISE EXCEPTION 'published link successor must keep the original point and activation revision'
                    USING ERRCODE = '23514', CONSTRAINT = 'guard_point_payment_link_publication';
            END IF;
        ELSIF NEW.merchant_acceptance_point_id IS NOT NULL AND NEW.version > 1 AND EXISTS (
            SELECT 1 FROM bnpl.merchant_payment_links root
            WHERE root.id = NEW.root_link_id AND root.point_activation_revision IS NOT NULL
        ) THEN
            RAISE EXCEPTION 'prepared link cannot extend a published root'
                USING ERRCODE = '23514', CONSTRAINT = 'guard_point_payment_link_publication';
        END IF;

        RETURN NEW;
    END IF;

    IF ROW (NEW.id, NEW.root_link_id, NEW.previous_link_id, NEW.version, NEW.merchant_profile_id,
        NEW.merchant_outlet_id, NEW.merchant_acceptance_point_id, NEW.point_activation_revision, NEW.external_merchant_id, NEW.external_outlet_id,
        NEW.purchase_channel, NEW.public_token, NEW.valid_from, NEW.created_at)
        IS DISTINCT FROM ROW (OLD.id, OLD.root_link_id, OLD.previous_link_id, OLD.version, OLD.merchant_profile_id,
        OLD.merchant_outlet_id, OLD.merchant_acceptance_point_id, OLD.point_activation_revision, OLD.external_merchant_id, OLD.external_outlet_id,
        OLD.purchase_channel, OLD.public_token, OLD.valid_from, OLD.created_at) THEN
        RAISE EXCEPTION 'payment link version identity is immutable' USING ERRCODE = '23514';
    END IF;

    IF (
        (OLD.status = 'active' AND NEW.status IN ('retiring', 'revoked'))
        OR (OLD.status = 'retiring' AND NEW.status IN ('expired', 'revoked') AND NEW.valid_until = OLD.valid_until)
    ) IS NOT TRUE THEN
        RAISE EXCEPTION 'payment link lifecycle transition is invalid' USING ERRCODE = '23514';
    END IF;

    RETURN NEW;
END;
$body$;

CREATE TRIGGER enforce_merchant_payment_link_lifecycle
BEFORE INSERT OR UPDATE ON merchant_payment_links
FOR EACH ROW
EXECUTE FUNCTION bnpl.enforce_merchant_payment_link_lifecycle();

-- At most one active version per logical root.
CREATE UNIQUE INDEX IF NOT EXISTS uq_merchant_payment_links_active_root ON merchant_payment_links (root_link_id)
WHERE
status = 'active';

-- At most one retiring version per logical root.
CREATE UNIQUE INDEX IF NOT EXISTS uq_merchant_payment_links_retiring_root ON merchant_payment_links (root_link_id)
WHERE
status = 'retiring';

CREATE INDEX IF NOT EXISTS idx_merchant_payment_links_merchant ON merchant_payment_links (external_merchant_id);

CREATE INDEX IF NOT EXISTS idx_merchant_payment_links_outlet ON merchant_payment_links (merchant_outlet_id);

CREATE INDEX IF NOT EXISTS idx_merchant_payment_links_root ON merchant_payment_links (root_link_id, version);

-- Supports ExpireDue: retiring versions whose grace window has elapsed.
CREATE INDEX IF NOT EXISTS idx_merchant_payment_links_retiring_due ON merchant_payment_links (valid_until)
WHERE
status = 'retiring';

-- checkout_sessions is declared before merchant_payment_links, so the FK is attached here.
ALTER TABLE checkout_sessions
ADD CONSTRAINT fk_checkout_sessions_merchant_payment_link
FOREIGN KEY (merchant_payment_link_id, merchant_profile_id, merchant_outlet_id)
REFERENCES merchant_payment_links (id, merchant_profile_id, merchant_outlet_id);

ALTER TABLE checkout_sessions
ADD CONSTRAINT fk_checkout_sessions_payment_link_point
FOREIGN KEY (merchant_payment_link_id, merchant_profile_id, merchant_acceptance_point_id)
REFERENCES merchant_payment_links (id, merchant_profile_id, merchant_acceptance_point_id);

-- Immutable attribution for a point-backed Decision. Consent rows carry the
-- exact accepted template revision and artifact digest, not merely an agreement type.
CREATE TABLE checkout_point_decision_sources (
    decision_id uuid PRIMARY KEY REFERENCES checkout_decision_allocations (decision_id),
    checkout_session_id uuid NOT NULL REFERENCES checkout_sessions (id),
    evaluation_generation integer NOT NULL CHECK (evaluation_generation >= 1),
    customer_id uuid NOT NULL REFERENCES customer_profiles (id),
    merchant_profile_id uuid NOT NULL REFERENCES merchant_profiles (id),
    acceptance_point_id uuid NOT NULL,
    payment_link_version_id uuid NOT NULL,
    financing_plan_version_id uuid NOT NULL REFERENCES financing_plan_versions (id),
    master_consent_command_id uuid NOT NULL REFERENCES merchant_onboarding_consents (command_id),
    annex_consent_command_id uuid NOT NULL REFERENCES merchant_onboarding_consents (command_id),
    CHECK (master_consent_command_id <> annex_consent_command_id),
    CONSTRAINT uq_checkout_point_decision_generation UNIQUE (checkout_session_id, evaluation_generation),
    CONSTRAINT uq_checkout_point_exact_decision UNIQUE (decision_id, checkout_session_id, evaluation_generation),
    CONSTRAINT uq_checkout_point_decision_plan UNIQUE (
        decision_id, checkout_session_id, evaluation_generation, financing_plan_version_id
    ),
    CONSTRAINT fk_checkout_point_decision_link
    FOREIGN KEY (payment_link_version_id, merchant_profile_id, acceptance_point_id)
    REFERENCES merchant_payment_links (id, merchant_profile_id, merchant_acceptance_point_id)
);

CREATE OR REPLACE FUNCTION bnpl.guard_checkout_point_decision_source() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF TG_OP <> 'INSERT' THEN
        RAISE EXCEPTION 'point decision attribution is immutable'
            USING ERRCODE = '23514', CONSTRAINT = 'guard_checkout_point_decision_source';
    END IF;

    -- Serialize binding with contract creation, without holding a mutable
    -- policy or external-service lock while looking at historical records.
    PERFORM id FROM bnpl.decisions WHERE id = NEW.decision_id FOR NO KEY UPDATE;
    IF EXISTS (SELECT 1 FROM bnpl.contracts WHERE decision_id = NEW.decision_id) OR NOT EXISTS (
        SELECT 1
        FROM bnpl.checkout_sessions s
        JOIN bnpl.checkout_decision_allocations a ON a.decision_id = NEW.decision_id
        JOIN bnpl.decisions d ON d.id = a.decision_id
        JOIN bnpl.merchant_onboarding_consents mc ON mc.command_id = NEW.master_consent_command_id
        JOIN bnpl.merchant_onboarding_consents ac ON ac.command_id = NEW.annex_consent_command_id
        JOIN bnpl.agreements m ON m.id = mc.agreement_id
        JOIN bnpl.agreements an ON an.id = ac.agreement_id
        WHERE s.id = NEW.checkout_session_id AND s.expires_at > clock_timestamp()
            AND s.evaluation_generation = NEW.evaluation_generation
            AND s.customer_id = NEW.customer_id AND a.customer_id = NEW.customer_id
            AND s.merchant_profile_id = NEW.merchant_profile_id AND a.merchant_profile_id = NEW.merchant_profile_id
            AND s.merchant_acceptance_point_id = NEW.acceptance_point_id AND s.merchant_outlet_id IS NULL
            AND s.merchant_payment_link_id = NEW.payment_link_version_id
            AND s.purchase_channel = 'payment_link' AND a.purchase_channel = 'payment_link'
            AND a.merchant_outlet_id IS NULL AND a.purchase_source_id = NEW.payment_link_version_id
            AND a.financing_plan_version_id = NEW.financing_plan_version_id
            AND a.requested_amount_minor = s.requested_amount_minor AND a.currency = s.currency
            AND d.type = 'contract_approval' AND d.target_type = 'checkout_key'
            AND d.outcome IN ('approved', 'conditional', 'denied')
            AND m.agreement_type = 'merchant_master' AND an.agreement_type = 'acceptance_point_commercial_annex'
            AND an.master_agreement_id = m.id AND an.acceptance_point_id = NEW.acceptance_point_id
            AND m.merchant_profile_id = NEW.merchant_profile_id AND an.merchant_profile_id = NEW.merchant_profile_id
            AND mc.merchant_profile_id = NEW.merchant_profile_id AND ac.merchant_profile_id = NEW.merchant_profile_id
            AND a.agreement_id = an.id AND a.agreement_template_id = ac.template_id
            AND a.agreement_template_version = ac.template_version
    ) THEN
        RAISE EXCEPTION 'point decision does not match the checkout, plan and accepted agreements'
            USING ERRCODE = '23514', CONSTRAINT = 'guard_checkout_point_decision_source';
    END IF;
    RETURN NEW;
END;
$body$;

CREATE TRIGGER guard_checkout_point_decision_source
BEFORE INSERT OR UPDATE OR DELETE ON checkout_point_decision_sources
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_checkout_point_decision_source();

ALTER TABLE contracts
ADD COLUMN point_checkout_session_id uuid REFERENCES checkout_sessions (id),
ADD CONSTRAINT uq_point_contract_checkout_decision UNIQUE (id, point_checkout_session_id, decision_id);

ALTER TABLE checkout_sessions
ADD COLUMN point_bound_decision_id uuid GENERATED ALWAYS AS (
    CASE
        WHEN merchant_acceptance_point_id IS NOT NULL THEN decision_id
    END
) STORED,
ADD COLUMN point_bound_contract_id uuid GENERATED ALWAYS AS (
    CASE
        WHEN merchant_acceptance_point_id IS NOT NULL THEN contract_id
    END
) STORED,
ADD CONSTRAINT fk_checkout_point_bound_decision FOREIGN KEY (
    point_bound_decision_id, id, evaluation_generation, selected_point_plan_version_id
)
REFERENCES checkout_point_decision_sources (
    decision_id, checkout_session_id, evaluation_generation, financing_plan_version_id
),
ADD CONSTRAINT fk_checkout_point_bound_contract FOREIGN KEY (point_bound_contract_id, id, decision_id)
REFERENCES contracts (id, point_checkout_session_id, decision_id);

-- Capture the exact FC payout destination atomically with the internal point
-- commitment; this is not availability evidence for a new purchase.
ALTER TABLE checkout_sessions
ADD COLUMN settlement_destination_id uuid,
ADD COLUMN settlement_destination_version bigint,
ADD COLUMN settlement_destination_observed_at timestamptz,
ADD CONSTRAINT chk_checkout_point_settlement_destination CHECK (
    CASE
        WHEN point_bound_contract_id IS NOT NULL
            THEN
                num_nonnulls(
                    settlement_destination_id, settlement_destination_version, settlement_destination_observed_at
                )
                = 3
                AND settlement_destination_id <> '00000000-0000-0000-0000-000000000000'::uuid
                AND settlement_destination_version > 0 AND isfinite(settlement_destination_observed_at)
        ELSE
            num_nonnulls(settlement_destination_id, settlement_destination_version, settlement_destination_observed_at)
            = 0
    END
);

CREATE FUNCTION bnpl.guard_checkout_point_settlement_destination() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF OLD.settlement_destination_id IS NOT NULL AND
        ROW(NEW.contract_id, NEW.settlement_destination_id, NEW.settlement_destination_version, NEW.settlement_destination_observed_at)
        IS DISTINCT FROM
        ROW(OLD.contract_id, OLD.settlement_destination_id, OLD.settlement_destination_version, OLD.settlement_destination_observed_at) THEN
        RAISE EXCEPTION 'point checkout settlement destination is immutable'
            USING ERRCODE = '23514', CONSTRAINT = 'guard_checkout_point_settlement_destination';
    END IF;
    RETURN NEW;
END;
$body$;

CREATE TRIGGER guard_checkout_point_settlement_destination
BEFORE UPDATE ON checkout_sessions
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_checkout_point_settlement_destination();

CREATE OR REPLACE FUNCTION bnpl.guard_contract_point_decision_source() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
DECLARE
    source bnpl.checkout_point_decision_sources%ROWTYPE;
    point_allocation boolean;
BEGIN
    IF TG_OP = 'UPDATE' AND OLD.point_checkout_session_id IS NULL AND NEW.point_checkout_session_id IS NULL
        AND OLD.decision_id = NEW.decision_id THEN
        RETURN NEW;
    END IF;

    SELECT EXISTS (
        SELECT 1 FROM bnpl.checkout_decision_allocations a
        JOIN bnpl.merchant_payment_links l ON l.id = a.purchase_source_id
        WHERE a.decision_id = NEW.decision_id AND a.purchase_channel = 'payment_link'
            AND l.merchant_acceptance_point_id IS NOT NULL
    ) INTO point_allocation;
    IF TG_OP = 'INSERT' AND point_allocation THEN
        PERFORM id FROM bnpl.decisions WHERE id = NEW.decision_id FOR NO KEY UPDATE;
    END IF;
    SELECT * INTO source FROM bnpl.checkout_point_decision_sources WHERE decision_id = NEW.decision_id;
    IF NOT FOUND AND NOT point_allocation AND NEW.point_checkout_session_id IS NULL
        AND (TG_OP <> 'UPDATE' OR OLD.point_checkout_session_id IS NULL) THEN
        RETURN NEW;
    END IF;

    IF source.decision_id IS NULL OR NEW.point_checkout_session_id IS DISTINCT FROM source.checkout_session_id
        OR NEW.customer_id IS DISTINCT FROM source.customer_id OR NEW.merchant_profile_id IS DISTINCT FROM source.merchant_profile_id
        OR NEW.financing_plan_version_id IS DISTINCT FROM source.financing_plan_version_id
        OR NEW.purchase_channel <> 'payment_link' OR NEW.merchant_outlet_id IS NOT NULL
        OR (TG_OP = 'UPDATE' AND ROW(NEW.decision_id, NEW.point_checkout_session_id)
            IS DISTINCT FROM ROW(OLD.decision_id, OLD.point_checkout_session_id))
        OR NOT EXISTS (
            SELECT 1 FROM bnpl.checkout_decision_allocations a
            JOIN bnpl.decisions d ON d.id = a.decision_id
            WHERE a.decision_id = source.decision_id AND a.checkout_key = NEW.checkout_key
              AND d.outcome IN ('approved', 'conditional') AND a.approved_financed_amount_minor > 0
              AND a.agreement_id = NEW.agreement_id AND a.agreement_template_id = NEW.agreement_template_id
              AND a.agreement_template_version = NEW.agreement_template_version AND a.credit_kind = NEW.credit_kind
              AND a.financing_plan_code = NEW.financing_plan_code AND a.currency = NEW.currency
              AND a.requested_amount_minor = NEW.requested_amount_minor
              AND a.approved_financed_amount_minor = NEW.approved_financed_amount_minor
              AND a.upfront_amount_minor = NEW.upfront_amount_minor AND a.installment_count = NEW.installment_count
              AND a.guarantee_agreement_id IS NOT DISTINCT FROM NEW.guarantee_agreement_id
        ) THEN
        RAISE EXCEPTION 'contract does not match its immutable point decision source'
            USING ERRCODE = '23514', CONSTRAINT = 'guard_contract_point_decision_source';
    END IF;
    RETURN NEW;
END;
$body$;

CREATE TRIGGER guard_contract_point_decision_source
BEFORE INSERT OR UPDATE ON contracts
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_contract_point_decision_source();

-- A durable, independent authorization to start one financial checkout.
-- Recording it does not change legacy confirmation attempts or dispatch work.
CREATE TABLE point_checkout_financial_confirmations (
    checkout_session_id uuid PRIMARY KEY REFERENCES checkout_sessions (id),
    customer_id uuid NOT NULL REFERENCES customer_profiles (id),
    evaluation_generation integer NOT NULL CHECK (evaluation_generation > 0),
    merchant_profile_id uuid NOT NULL REFERENCES merchant_profiles (id),
    acceptance_point_id uuid NOT NULL,
    payment_link_id uuid NOT NULL,
    buyer_subject_id uuid NOT NULL CHECK (buyer_subject_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    activation_revision bigint NOT NULL CHECK (activation_revision > 0),
    decision_id uuid NOT NULL,
    contract_id uuid NOT NULL UNIQUE,
    destination_id uuid NOT NULL CHECK (destination_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    destination_version bigint NOT NULL CHECK (destination_version > 0),
    destination_observed_at timestamptz NOT NULL CHECK (
        isfinite(destination_observed_at)
        AND destination_observed_at > TIMESTAMPTZ '0001-01-01 00:00:00+00'
    ),
    command_id uuid NOT NULL UNIQUE CHECK (command_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    claimed_at timestamptz NOT NULL CHECK (isfinite(claimed_at)),
    CONSTRAINT fk_point_financial_confirmation_decision FOREIGN KEY (
        decision_id, checkout_session_id, evaluation_generation
    )
    REFERENCES checkout_point_decision_sources (decision_id, checkout_session_id, evaluation_generation),
    CONSTRAINT fk_point_financial_confirmation_contract FOREIGN KEY (contract_id, checkout_session_id, decision_id)
    REFERENCES contracts (id, point_checkout_session_id, decision_id),
    CONSTRAINT fk_point_financial_confirmation_link FOREIGN KEY (
        payment_link_id, merchant_profile_id, acceptance_point_id
    )
    REFERENCES merchant_payment_links (id, merchant_profile_id, merchant_acceptance_point_id),
    CONSTRAINT fk_point_financial_confirmation_activation FOREIGN KEY (acceptance_point_id, activation_revision)
    REFERENCES merchant_acceptance_point_lifecycle (acceptance_point_id, revision)
);

CREATE FUNCTION bnpl.guard_point_checkout_financial_confirmation() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF TG_OP <> 'INSERT' THEN
        RAISE EXCEPTION 'point checkout financial confirmation is immutable'
            USING ERRCODE = '23514', CONSTRAINT = 'guard_point_checkout_financial_confirmation';
    END IF;

    -- Match the checkout writer's session -> merchant -> link lock order.
    -- The Merchant fence serializes activation, suspension and scoped revoke.
    PERFORM 1 FROM bnpl.checkout_sessions s WHERE s.id = NEW.checkout_session_id
        AND s.merchant_profile_id = NEW.merchant_profile_id AND s.customer_id = NEW.customer_id FOR NO KEY UPDATE;
    PERFORM 1 FROM bnpl.merchant_profiles p WHERE p.id = NEW.merchant_profile_id FOR NO KEY UPDATE;
    PERFORM 1 FROM bnpl.merchant_payment_links l WHERE l.id = NEW.payment_link_id
        AND l.merchant_profile_id = NEW.merchant_profile_id AND l.merchant_acceptance_point_id = NEW.acceptance_point_id FOR NO KEY UPDATE;
    PERFORM 1 FROM bnpl.contracts c WHERE c.id = NEW.contract_id
        AND c.point_checkout_session_id = NEW.checkout_session_id AND c.customer_id = NEW.customer_id FOR NO KEY UPDATE;
    NEW.claimed_at := clock_timestamp();

    IF NOT EXISTS (
        SELECT 1
        FROM bnpl.checkout_sessions s
        JOIN bnpl.customer_profiles buyer ON buyer.id = s.customer_id
        JOIN bnpl.merchant_payment_links l ON l.id = s.merchant_payment_link_id
        JOIN bnpl.checkout_point_decision_sources source ON source.decision_id = s.decision_id
        JOIN bnpl.checkout_decision_allocations allocation ON allocation.decision_id = source.decision_id
        JOIN bnpl.decisions d ON d.id = source.decision_id
        JOIN bnpl.contracts c ON c.id = s.contract_id
        JOIN LATERAL (
            SELECT e.revision, e.to_status, e.activation_evidence, e.occurred_at
            FROM bnpl.merchant_acceptance_point_lifecycle e
            WHERE e.acceptance_point_id = NEW.acceptance_point_id AND e.merchant_profile_id = NEW.merchant_profile_id
            ORDER BY e.revision DESC LIMIT 1
        ) latest ON latest.to_status = 'active' AND latest.revision = NEW.activation_revision
        WHERE s.id = NEW.checkout_session_id AND s.customer_id = NEW.customer_id
            AND s.evaluation_generation = NEW.evaluation_generation
            AND s.merchant_profile_id = NEW.merchant_profile_id AND s.merchant_acceptance_point_id = NEW.acceptance_point_id
            AND s.merchant_outlet_id IS NULL AND s.purchase_channel = 'payment_link' AND s.origin = 'internal'
            AND s.idempotency_key ~ '^point-publication-preparation:[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$'
            AND s.status = 'open' AND s.confirmation_attempt_id IS NULL
            AND s.expires_at > NEW.claimed_at
            AND s.decision_id = NEW.decision_id AND s.contract_id = NEW.contract_id
            AND s.settlement_destination_id = NEW.destination_id
            AND s.settlement_destination_version = NEW.destination_version
            AND s.settlement_destination_observed_at = NEW.destination_observed_at
            AND NEW.destination_observed_at <= NEW.claimed_at
            AND buyer.external_subject_id = NEW.buyer_subject_id AND buyer.status = 'active'
            AND l.id = NEW.payment_link_id AND l.point_activation_revision = NEW.activation_revision
            AND l.merchant_profile_id = NEW.merchant_profile_id AND l.merchant_acceptance_point_id = NEW.acceptance_point_id
            AND l.valid_from >= latest.occurred_at AND l.valid_from <= NEW.claimed_at
            AND (l.status = 'active' OR (l.status = 'retiring' AND l.valid_until > NEW.claimed_at))
            AND source.checkout_session_id = s.id AND source.evaluation_generation = s.evaluation_generation
            AND source.customer_id = buyer.id AND source.merchant_profile_id = s.merchant_profile_id
            AND source.acceptance_point_id = s.merchant_acceptance_point_id AND source.payment_link_version_id = l.id
            AND source.financing_plan_version_id = s.selected_point_plan_version_id
            AND NOT bnpl.point_plan_blocked(l.merchant_acceptance_point_id, s.selected_point_plan_id)
            AND EXISTS (
                SELECT 1 FROM bnpl.point_live_plan_evidence(l.merchant_acceptance_point_id, NEW.activation_revision, NEW.claimed_at) plan
                WHERE plan.plan_id = s.selected_point_plan_id AND plan.plan_version_id = s.selected_point_plan_version_id
                  AND plan.annex_consent_command_id = source.annex_consent_command_id
                  AND plan.master_consent_command_id = source.master_consent_command_id
            )
            AND source.master_consent_command_id::text = latest.activation_evidence->>'master_consent_command_id'
            AND NEW.destination_id::text = latest.activation_evidence #>> '{settlement_destination,ID}'
            AND NEW.destination_version::text = latest.activation_evidence #>> '{settlement_destination,Version}'
            AND allocation.expires_at > NEW.claimed_at AND allocation.approved_financed_amount_minor > 0
            AND d.type = 'contract_approval' AND d.target_type = 'checkout_key' AND d.outcome IN ('approved', 'conditional')
            AND (d.expires_at IS NULL OR d.expires_at > NEW.claimed_at)
            AND c.status = 'payment_pending' AND c.expires_at > NEW.claimed_at
            AND c.point_checkout_session_id = s.id AND c.customer_id = buyer.id
            AND c.merchant_profile_id = s.merchant_profile_id AND c.decision_id = source.decision_id
            AND c.financial_invoice_id IS NULL AND c.financial_merchant_entitlement_id IS NULL
            AND c.financial_payment_intent_id IS NULL
    ) THEN
        RAISE EXCEPTION 'point checkout financial confirmation requires the exact live published commitment'
            USING ERRCODE = '23514', CONSTRAINT = 'guard_point_checkout_financial_confirmation';
    END IF;

    -- Persist the start of financial processing with the exact immutable claim.
    UPDATE bnpl.checkout_sessions SET status='processing', updated_at=NEW.claimed_at
    WHERE id=NEW.checkout_session_id AND contract_id=NEW.contract_id AND status='open';
    IF NOT FOUND THEN
        RAISE EXCEPTION 'point checkout financial confirmation lost its session'
            USING ERRCODE = '23514', CONSTRAINT = 'guard_point_checkout_financial_confirmation';
    END IF;
    RETURN NEW;
END;
$body$;

CREATE TRIGGER guard_point_checkout_financial_confirmation
BEFORE INSERT OR UPDATE OR DELETE ON point_checkout_financial_confirmations
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_point_checkout_financial_confirmation();

CREATE INDEX IF NOT EXISTS idx_checkout_sessions_merchant_payment_link
ON checkout_sessions (merchant_payment_link_id)
WHERE
merchant_payment_link_id IS NOT NULL;

-- -----------------------------------------------------------------------------
-- Merchant Payment Link Issuance Deliveries
-- -----------------------------------------------------------------------------
-- Idempotency history for Create/Rotate. The public token lives on
-- merchant_payment_links; this table tracks caller keys and replay windows.
CREATE TABLE IF NOT EXISTS merchant_payment_link_issuance_deliveries (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Logical root for rotate/create-root scoping. For create, equals the new link id.
    root_link_id uuid NOT NULL REFERENCES merchant_payment_links (id),
    -- Version created by this issuance.
    link_id uuid NOT NULL REFERENCES merchant_payment_links (id),
    external_merchant_id uuid NOT NULL,
    idempotency_key text NOT NULL,
    request_fingerprint text NOT NULL,
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT uq_merchant_payment_link_issuance_deliveries_idempotency UNIQUE (root_link_id, idempotency_key),
    CONSTRAINT fk_payment_link_issuance_delivery_attribution
    FOREIGN KEY (link_id, root_link_id, external_merchant_id)
    REFERENCES merchant_payment_links (id, root_link_id, external_merchant_id),
    CONSTRAINT chk_merchant_payment_link_issuance_deliveries_key CHECK (
        char_length(idempotency_key) BETWEEN 1 AND 160
    )
);

COMMENT ON TABLE merchant_payment_link_issuance_deliveries IS 'Idempotency delivery for payment-link Create/Rotate; token material stays on merchant_payment_links.';

CREATE UNIQUE INDEX IF NOT EXISTS uq_merchant_payment_link_issuance_deliveries_create_key
ON merchant_payment_link_issuance_deliveries (external_merchant_id, idempotency_key)
WHERE idempotency_key LIKE 'create:%';

-- -----------------------------------------------------------------------------
-- Short Links (modular URL shortener; no BNPL domain FKs)
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS short_links (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Public opaque path segment (generated or configured static alias).
    code text NOT NULL,
    -- HTTPS destination browsers are redirected to.
    destination_url text NOT NULL,
    -- Optional absolute expiry instant. NULL means no expiry.
    expires_at timestamptz NULL,
    -- Set when the link is intentionally disabled.
    revoked_at timestamptz NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT short_links_code_unique UNIQUE (code),
    CONSTRAINT short_links_code_format CHECK (code ~ '^[A-Za-z0-9_-]{1,64}$'),
    CONSTRAINT short_links_destination_https CHECK (destination_url ~ '^https://')
);

COMMENT ON TABLE short_links IS 'Modular opaque URL shortener mappings; independent of BNPL domain entities.';

COMMENT ON COLUMN short_links.code IS 'Public path segment used by unauthenticated redirect handlers.';

COMMENT ON COLUMN short_links.destination_url IS 'HTTPS destination returned as Location on successful resolve.';

CREATE INDEX IF NOT EXISTS short_links_active_code_idx ON short_links (code)
WHERE
revoked_at IS NULL;

-- -----------------------------------------------------------------------------
-- Repayment Batches (Financial Core CollectionPayment orchestration)
-- -----------------------------------------------------------------------------
-- Immutable customer-accepted snapshot before any external FC call.
-- Status is BNPL orchestration only; FC remains monetary/accounting authority.
CREATE TABLE IF NOT EXISTS repayment_batches (
    id uuid PRIMARY KEY,
    customer_id uuid NOT NULL REFERENCES customer_profiles (id),
    external_customer_id uuid NOT NULL,
    idempotency_key text NOT NULL,
    snapshot jsonb NOT NULL,
    currency text NOT NULL,
    total_amount_minor bigint NOT NULL,
    status text NOT NULL DEFAULT 'created',
    financial_collection_payment_id text NULL,
    snapshot_revision bigint NOT NULL DEFAULT 0,
    last_aggregate_revision bigint NOT NULL DEFAULT 0,
    positive_evidence_observed boolean NOT NULL DEFAULT false,
    snapshot_fingerprint text NULL,
    snapshot_accepted_at timestamptz NULL,
    snapshot_expires_at timestamptz NULL,
    released_at timestamptz NULL,
    next_reconciliation_at timestamptz NULL,
    reconciliation_generation bigint NOT NULL DEFAULT 0 CHECK (reconciliation_generation >= 0),
    reconciliation_consecutive_failures bigint NOT NULL DEFAULT 0 CHECK (reconciliation_consecutive_failures >= 0),
    reconciliation_retry_reason text NULL,
    last_reason_code text NULL,
    -- The exact initial Create command is immutable from local admission.
    create_fingerprint text NOT NULL,
    create_request jsonb NOT NULL,
    release_evidence jsonb NULL,
    version bigint NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT uq_repayment_batches_customer_key UNIQUE (customer_id, idempotency_key),
    CONSTRAINT uq_repayment_batches_financial_id UNIQUE (financial_collection_payment_id),
    CONSTRAINT chk_repayment_batches_total CHECK (total_amount_minor > 0),
    CONSTRAINT chk_repayment_batches_revision CHECK (
        snapshot_revision >= 0 AND last_aggregate_revision >= 0 AND version > 0
    ),
    CONSTRAINT chk_repayment_batches_snapshot_binding CHECK (
        (
            financial_collection_payment_id IS NULL AND snapshot_revision = 0
            AND snapshot_fingerprint IS NULL AND snapshot_accepted_at IS NULL AND snapshot_expires_at IS NULL
        )
        OR (
            financial_collection_payment_id IS NOT NULL AND snapshot_revision > 0
            AND snapshot_fingerprint IS NOT NULL AND snapshot_fingerprint ~ '^[0-9a-f]{64}$'
            AND snapshot_accepted_at IS NOT NULL AND snapshot_expires_at IS NOT NULL
            AND snapshot_expires_at = snapshot_accepted_at + interval '10 minutes'
        )
    ),
    CONSTRAINT chk_repayment_batches_currency CHECK (currency IN ('IRR', 'EUR', 'USD')),
    CONSTRAINT chk_repayment_batches_status CHECK (status IN (
        'created', 'prepared', 'starting', 'requires_action', 'reconciling',
        'accounting_pending', 'posted', 'failed', 'expired', 'released', 'manual_review'
    )),
    CONSTRAINT chk_batch_create_command CHECK (
        create_fingerprint ~ '^sha256:[0-9a-f]{64}$' AND jsonb_typeof(create_request) = 'object'
    ),
    CONSTRAINT chk_batch_release_receipt CHECK (
        (status = 'released') = (released_at IS NOT NULL)
        AND (released_at IS NULL) = (release_evidence IS NULL)
        AND (release_evidence IS NULL OR jsonb_typeof(release_evidence) = 'object')
    )
);

-- The initial Create command and accepted FC snapshot identity are immutable. Aggregate/provider observations do not revise the debt.
CREATE FUNCTION bnpl.guard_repayment_batch_snapshot()
RETURNS TRIGGER
LANGUAGE plpgsql
SET search_path = pg_catalog, bnpl
AS $body$
BEGIN
    IF OLD.positive_evidence_observed AND NOT NEW.positive_evidence_observed THEN
        RAISE EXCEPTION USING ERRCODE = 'BN004', CONSTRAINT = 'repayment_batch_positive_evidence_immutable', MESSAGE = 'Positive financial evidence cannot be cleared';
    END IF;
    IF NEW.last_aggregate_revision < OLD.last_aggregate_revision THEN
        RAISE EXCEPTION USING ERRCODE = 'BN004', CONSTRAINT = 'repayment_batch_aggregate_monotonic', MESSAGE = 'Collection aggregate revision cannot decrease';
    END IF;
    IF OLD.financial_collection_payment_id IS NOT NULL AND (
        NEW.financial_collection_payment_id IS DISTINCT FROM OLD.financial_collection_payment_id
        OR NEW.snapshot_revision IS DISTINCT FROM OLD.snapshot_revision
        OR NEW.snapshot_fingerprint IS DISTINCT FROM OLD.snapshot_fingerprint
        OR NEW.snapshot_accepted_at IS DISTINCT FROM OLD.snapshot_accepted_at
        OR NEW.snapshot_expires_at IS DISTINCT FROM OLD.snapshot_expires_at
    ) THEN
        RAISE EXCEPTION
            USING ERRCODE = 'BN004', CONSTRAINT = 'repayment_batch_snapshot_immutable', MESSAGE = 'Accepted collection snapshot identity cannot change';
    END IF;
    IF NEW.create_fingerprint IS DISTINCT FROM OLD.create_fingerprint
        OR NEW.create_request IS DISTINCT FROM OLD.create_request THEN
        RAISE EXCEPTION USING ERRCODE = 'BN004', CONSTRAINT = 'repayment_batch_create_immutable', MESSAGE = 'Initial collection create identity cannot change';
    END IF;
    IF OLD.released_at IS NOT NULL AND (
        NEW.released_at IS DISTINCT FROM OLD.released_at
        OR NEW.release_evidence IS DISTINCT FROM OLD.release_evidence
    ) THEN
        RAISE EXCEPTION USING ERRCODE = 'BN004', CONSTRAINT = 'repayment_batch_release_immutable', MESSAGE = 'Collection release receipt cannot change';
    END IF;
    RETURN NEW;
END
$body$;

CREATE TRIGGER guard_repayment_batch_snapshot
BEFORE UPDATE ON repayment_batches
FOR EACH ROW
EXECUTE FUNCTION bnpl.guard_repayment_batch_snapshot();

CREATE INDEX IF NOT EXISTS idx_repayment_batches_reconcile_due
ON repayment_batches (next_reconciliation_at, id)
WHERE
status IN ('created', 'prepared', 'starting', 'requires_action', 'reconciling', 'accounting_pending');

-- Active installment reservation for a repayment batch. Claims are released
-- logically (released_at) so Runtime never needs DELETE. At most one active
-- claim may exist per installment.
CREATE TABLE IF NOT EXISTS repayment_batch_installment_claims (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    installment_id uuid NOT NULL REFERENCES installments (id),
    batch_id uuid NOT NULL REFERENCES repayment_batches (id),
    created_at timestamptz NOT NULL,
    released_at timestamptz NULL,
    CONSTRAINT chk_repayment_batch_claims_released CHECK (
        released_at IS NULL OR released_at >= created_at
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_repayment_batch_claims_active_installment
ON repayment_batch_installment_claims (installment_id)
WHERE
released_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_repayment_batch_claims_batch
ON repayment_batch_installment_claims (batch_id);

-- Immutable BNPL-side evidence that an FC CollectionPayment posting settled
-- specific installments. This is the batch counterpart to a succeeded
-- payment_attempts row; synthetic PaymentAttempts are intentionally not used.
CREATE TABLE IF NOT EXISTS repayment_batch_settlements (
    id uuid PRIMARY KEY,
    batch_id uuid NOT NULL REFERENCES repayment_batches (id),
    financial_collection_payment_id text NOT NULL,
    snapshot_revision bigint NOT NULL,
    currency text NOT NULL,
    total_amount_minor bigint NOT NULL,
    posted_at timestamptz NOT NULL,
    primary_receipt_id text NULL,
    posting_evidence jsonb NOT NULL,
    created_at timestamptz NOT NULL,
    CONSTRAINT uq_repayment_batch_settlements_receipt UNIQUE (primary_receipt_id),
    CONSTRAINT chk_repayment_batch_settlements_evidence CHECK (jsonb_typeof(posting_evidence) = 'object'),
    CONSTRAINT uq_repayment_batch_settlements_batch UNIQUE (batch_id),
    CONSTRAINT uq_repayment_batch_settlements_fc_id UNIQUE (financial_collection_payment_id),
    CONSTRAINT chk_repayment_batch_settlements_revision CHECK (snapshot_revision > 0),
    CONSTRAINT chk_repayment_batch_settlements_total CHECK (total_amount_minor > 0),
    CONSTRAINT chk_repayment_batch_settlements_currency CHECK (currency IN ('IRR', 'EUR', 'USD'))
);

-- One successful batch settlement may extinguish an installment exactly once.
CREATE TABLE IF NOT EXISTS repayment_batch_settlement_allocations (
    id uuid PRIMARY KEY,
    settlement_id uuid NOT NULL REFERENCES repayment_batch_settlements (id),
    installment_id uuid NOT NULL REFERENCES installments (id),
    amount_minor bigint NOT NULL,
    currency text NOT NULL,
    posting_reference text NOT NULL,
    created_at timestamptz NOT NULL,
    CONSTRAINT uq_batch_settlement_alloc_installment UNIQUE (installment_id),
    CONSTRAINT uq_batch_settlement_alloc_posting UNIQUE (posting_reference),
    CONSTRAINT chk_batch_settlement_alloc_amount CHECK (amount_minor > 0),
    CONSTRAINT chk_batch_settlement_alloc_currency CHECK (currency IN ('IRR', 'EUR', 'USD')),
    CONSTRAINT chk_batch_settlement_alloc_posting CHECK (char_length(posting_reference) BETWEEN 1 AND 256)
);

CREATE INDEX IF NOT EXISTS idx_batch_settlement_alloc_settlement
ON repayment_batch_settlement_allocations (settlement_id);

-- Immutable reversal observations are operational evidence, not changes to the
-- settled installments, recognized principal, original posting or exposure.
CREATE TABLE IF NOT EXISTS repayment_batch_reversal_observations (
    batch_id uuid NOT NULL REFERENCES repayment_batches (id),
    aggregate_revision bigint NOT NULL CHECK (aggregate_revision > 0),
    -- NULL denotes the aggregate observation itself, never a fabricated FC ID.
    reversal_id text NULL,
    identity_fingerprint text NULL CHECK (identity_fingerprint ~ '^[0-9a-f]{64}$'),
    evidence_fingerprint text NOT NULL CHECK (evidence_fingerprint ~ '^[0-9a-f]{64}$'),
    evidence jsonb NOT NULL CHECK (jsonb_typeof(evidence) = 'object'),
    created_at timestamptz NOT NULL,
    PRIMARY KEY (batch_id, aggregate_revision, evidence_fingerprint),
    CONSTRAINT chk_batch_reversal_observation_identity CHECK (
        (reversal_id IS NULL) = (identity_fingerprint IS NULL)
        AND (reversal_id IS NULL OR length(btrim(reversal_id)) > 0)
    )
);

CREATE INDEX IF NOT EXISTS idx_batch_reversal_observation_identity
ON repayment_batch_reversal_observations (batch_id, reversal_id)
WHERE
reversal_id IS NOT NULL;

-- -----------------------------------------------------------------------------
-- Merchant Commission, Settlement Plan, and Settlement Installments (Phase 4)
-- -----------------------------------------------------------------------------
-- Commission is an immutable commercial snapshot per activated contract:
-- the Policy-resolved rate and amount frozen at FC-confirmed recognition time.
-- Later Policy or agreement changes never rewrite the snapshot; refunds and
-- cancellations move status (assessed -> adjusted | canceled) and append
-- history in metadata. Money movement stays in Financial Core.
CREATE TABLE IF NOT EXISTS merchant_commissions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- One commission snapshot per contract.
    contract_id uuid NOT NULL REFERENCES contracts (id),
    merchant_profile_id uuid NOT NULL REFERENCES merchant_profiles (id),
    purchase_channel text NOT NULL,
    financing_plan_code text NOT NULL DEFAULT '',
    gross_purchase_amount_minor bigint NOT NULL,
    commission_rate_bps integer NOT NULL,
    commission_amount_minor bigint NOT NULL,
    currency text NOT NULL,
    policy_id text NOT NULL,
    policy_version text NOT NULL,
    -- Governing merchant agreement when one was effective; NULL otherwise.
    agreement_id uuid NULL REFERENCES agreements (id),
    status text NOT NULL,
    -- Authoritative activation instant that anchors the settlement schedule.
    activation_recognized_at timestamptz NOT NULL,
    metadata jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT uq_merchant_commissions_contract UNIQUE (contract_id),
    -- Lets the settlement plan prove it points at the commission of the same contract.
    CONSTRAINT uq_merchant_commissions_id_contract UNIQUE (id, contract_id),
    CONSTRAINT chk_merchant_commissions_channel CHECK (purchase_channel IN ('pos', 'online', 'payment_link')),
    CONSTRAINT chk_merchant_commissions_gross CHECK (gross_purchase_amount_minor > 0),
    CONSTRAINT chk_merchant_commissions_rate CHECK (commission_rate_bps BETWEEN 0 AND 10000),
    CONSTRAINT chk_merchant_commissions_amount CHECK (
        commission_amount_minor >= 0 AND commission_amount_minor <= gross_purchase_amount_minor
    ),
    CONSTRAINT chk_merchant_commissions_currency CHECK (currency IN ('IRR', 'EUR', 'USD')),
    CONSTRAINT chk_merchant_commissions_policy CHECK (
        char_length(policy_id) > 0 AND char_length(policy_version) > 0
    ),
    CONSTRAINT chk_merchant_commissions_status CHECK (status IN ('assessed', 'canceled', 'adjusted')),
    CONSTRAINT chk_merchant_commissions_metadata CHECK (jsonb_typeof(metadata) = 'object')
);

CREATE INDEX IF NOT EXISTS idx_merchant_commissions_merchant_created
ON merchant_commissions (merchant_profile_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_merchant_commissions_agreement
ON merchant_commissions (agreement_id)
WHERE
agreement_id IS NOT NULL;

-- Commission quote pinned before the first Financial Core merchant entitlement
-- call. Entitlement retries and the activation record replay this exact quote,
-- so a policy change or removal between attempts can never make BNPL send or
-- record a different merchant transaction fee than Financial Core recognized.
-- Insert-only; the first pin wins.
CREATE TABLE IF NOT EXISTS merchant_commission_quotes (
    contract_id uuid PRIMARY KEY REFERENCES contracts (id),
    merchant_profile_id uuid NOT NULL REFERENCES merchant_profiles (id),
    purchase_channel text NOT NULL,
    financing_plan_code text NOT NULL DEFAULT '',
    gross_purchase_amount_minor bigint NOT NULL,
    commission_rate_bps integer NOT NULL,
    commission_amount_minor bigint NOT NULL,
    used_default_rate boolean NOT NULL,
    currency text NOT NULL,
    commission_policy_id text NOT NULL,
    commission_policy_version text NOT NULL,
    settlement_policy_id text NOT NULL,
    settlement_policy_version text NOT NULL,
    relative_schedule jsonb NOT NULL,
    selection_evidence jsonb NOT NULL,
    CONSTRAINT chk_merchant_commission_quotes_schedule CHECK (
        jsonb_typeof(relative_schedule) = 'array' AND jsonb_array_length(relative_schedule) > 0
    ),
    CONSTRAINT chk_merchant_commission_quotes_evidence CHECK (
        jsonb_typeof(selection_evidence) = 'array' AND jsonb_array_length(selection_evidence) = 2
    ),
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT chk_merchant_commission_quotes_channel CHECK (purchase_channel IN ('pos', 'online', 'payment_link')),
    CONSTRAINT chk_merchant_commission_quotes_gross CHECK (gross_purchase_amount_minor > 0),
    CONSTRAINT chk_merchant_commission_quotes_rate CHECK (commission_rate_bps BETWEEN 0 AND 10000),
    CONSTRAINT chk_merchant_commission_quotes_amount CHECK (
        commission_amount_minor >= 0 AND commission_amount_minor <= gross_purchase_amount_minor
    ),
    CONSTRAINT chk_merchant_commission_quotes_currency CHECK (currency IN ('IRR', 'EUR', 'USD')),
    CONSTRAINT chk_merchant_commission_quotes_policy CHECK (
        char_length(commission_policy_id) > 0
        AND char_length(commission_policy_version) > 0
        AND char_length(settlement_policy_id) > 0
        AND char_length(settlement_policy_version) > 0
    )
);

-- Settlement plan freezes gross / commission / net for one contract. The
-- invariant net = gross - commission is enforced by the database as well.
CREATE TABLE IF NOT EXISTS merchant_settlement_plans (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- One active settlement plan snapshot per contract.
    contract_id uuid NOT NULL REFERENCES contracts (id),
    merchant_commission_id uuid NOT NULL,
    merchant_profile_id uuid NOT NULL REFERENCES merchant_profiles (id),
    gross_purchase_amount_minor bigint NOT NULL,
    commission_amount_minor bigint NOT NULL,
    net_settlement_amount_minor bigint NOT NULL,
    currency text NOT NULL,
    policy_id text NOT NULL,
    policy_version text NOT NULL,
    agreement_id uuid NULL REFERENCES agreements (id),
    status text NOT NULL,
    activation_recognized_at timestamptz NOT NULL,
    -- Set when successful payouts exceed the revised net after a refund; the
    -- actual clawback is Financial Core-owned.
    recoverable_amount_minor bigint NOT NULL DEFAULT 0,
    metadata jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT uq_merchant_settlement_plans_contract UNIQUE (contract_id),
    CONSTRAINT uq_merchant_settlement_plans_commission UNIQUE (merchant_commission_id),
    CONSTRAINT fk_merchant_settlement_plans_commission_contract FOREIGN KEY (
        merchant_commission_id, contract_id
    ) REFERENCES merchant_commissions (id, contract_id),
    CONSTRAINT chk_merchant_settlement_plans_amounts CHECK (
        gross_purchase_amount_minor > 0
        AND commission_amount_minor >= 0
        AND commission_amount_minor <= gross_purchase_amount_minor
        AND net_settlement_amount_minor = gross_purchase_amount_minor - commission_amount_minor
    ),
    CONSTRAINT chk_merchant_settlement_plans_recoverable CHECK (recoverable_amount_minor >= 0),
    CONSTRAINT chk_merchant_settlement_plans_currency CHECK (currency IN ('IRR', 'EUR', 'USD')),
    CONSTRAINT chk_merchant_settlement_plans_policy CHECK (
        char_length(policy_id) > 0 AND char_length(policy_version) > 0
    ),
    CONSTRAINT chk_merchant_settlement_plans_status CHECK (status IN ('pending', 'canceled', 'completed', 'adjusted')),
    CONSTRAINT chk_merchant_settlement_plans_metadata CHECK (jsonb_typeof(metadata) = 'object')
);

CREATE INDEX IF NOT EXISTS idx_merchant_settlement_plans_merchant_status
ON merchant_settlement_plans (merchant_profile_id, status, created_at DESC);

-- One scheduled net payout share. due_at is computed once from the
-- authoritative activation instant and never rewritten by retries. Workers
-- claim due rows with FOR UPDATE SKIP LOCKED and a time-bounded lease
-- (claim_owner / claim_until); Financial Core is called outside the claim
-- transaction and idempotency_key is stable across every retry.
CREATE TABLE IF NOT EXISTS merchant_settlement_installments (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    plan_id uuid NOT NULL REFERENCES merchant_settlement_plans (id),
    sequence integer NOT NULL,
    -- Share of net in basis points; shares of one plan sum to 10000 (use-case invariant).
    share_bps integer NOT NULL,
    amount_minor bigint NOT NULL,
    due_at timestamptz NOT NULL,
    status text NOT NULL,
    claim_owner text NULL,
    claim_until timestamptz NULL,
    -- Managed by the lifecycle trigger: exact editable state before the lease.
    claim_origin_status text NULL,
    claim_generation bigint NOT NULL DEFAULT 0 CHECK (claim_generation >= 0),
    pre_dispatch_attempt_count bigint NOT NULL DEFAULT 0 CHECK (pre_dispatch_attempt_count >= 0),
    next_dispatch_at timestamptz NULL,
    last_reconciled_at timestamptz NULL,
    next_reconcile_at timestamptz NULL,
    reconcile_attempt_count integer NOT NULL DEFAULT 0 CHECK (reconcile_attempt_count >= 0),
    dispatch_merchant_id text NULL,
    dispatch_entitlement_id text NULL,
    failed_at timestamptz NULL,
    idempotency_key text NOT NULL,
    financial_settlement_instruction_id text NULL,
    financial_settlement_attempt_id text NULL,
    financial_settlement_allocation_id text NULL,
    payout_status_evidence jsonb NULL,
    payout_status_history jsonb NOT NULL DEFAULT '[]'::jsonb,
    payout_status_conflict boolean NOT NULL DEFAULT false,
    last_error_code text NULL,
    succeeded_at timestamptz NULL,
    metadata jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT uq_merchant_settlement_installments_plan_sequence UNIQUE (plan_id, sequence),
    CONSTRAINT uq_merchant_settlement_installments_idempotency UNIQUE (idempotency_key),
    CONSTRAINT chk_merchant_settlement_installments_sequence CHECK (sequence >= 1),
    CONSTRAINT chk_merchant_settlement_installments_share CHECK (share_bps BETWEEN 1 AND 10000),
    CONSTRAINT chk_merchant_settlement_installments_amount CHECK (amount_minor >= 0),
    CONSTRAINT chk_merchant_settlement_installments_status CHECK (
        status IN ('pending', 'claimed', 'sent', 'succeeded', 'failed', 'canceled', 'adjusted')
    ),
    CONSTRAINT chk_merchant_settlement_installments_idempotency CHECK (char_length(idempotency_key) BETWEEN 1 AND 256),
    -- A lease exists exactly while the row is claimed.
    CONSTRAINT chk_merchant_settlement_installments_claim CHECK (
        (status = 'claimed') = (claim_owner IS NOT NULL AND claim_until IS NOT NULL)
        AND (claim_owner IS NULL) = (claim_until IS NULL)
        AND (status = 'claimed') = (claim_origin_status IS NOT NULL)
        AND (claim_origin_status IS NULL OR claim_origin_status IN ('pending', 'adjusted'))
    ),
    CONSTRAINT chk_merchant_settlement_installments_claim_owner CHECK (
        claim_owner IS NULL OR char_length(claim_owner) BETWEEN 1 AND 256
    ),
    CONSTRAINT chk_merchant_settlement_installments_dispatch_retry CHECK (
        next_dispatch_at IS NULL OR status IN ('pending', 'adjusted', 'claimed')
    ),
    CONSTRAINT chk_merchant_settlement_installments_succeeded CHECK (status <> 'succeeded' OR succeeded_at IS NOT NULL),
    CONSTRAINT chk_merchant_settlement_payout_evidence CHECK (
        jsonb_typeof(payout_status_history) = 'array'
        AND (
            financial_settlement_allocation_id IS NOT NULL
            OR (payout_status_history = '[]'::jsonb AND payout_status_evidence IS NULL AND NOT payout_status_conflict)
        )
        AND (financial_settlement_allocation_id IS NULL OR (
            financial_settlement_instruction_id IS NOT NULL AND financial_settlement_attempt_id IS NOT NULL
            AND status IN ('sent', 'succeeded', 'failed')
        ))
        AND (payout_status_evidence IS NULL OR (
            financial_settlement_allocation_id IS NOT NULL
            AND jsonb_typeof(payout_status_evidence) = 'object'
            AND (payout_status_evidence ->> 'payout_id') IS NOT DISTINCT FROM financial_settlement_instruction_id
            AND (payout_status_evidence ->> 'allocation_id') IS NOT DISTINCT FROM financial_settlement_allocation_id
            AND coalesce(payout_status_evidence ->> 'status', '') IN (
                'requested', 'processing', 'unknown', 'succeeded', 'failed', 'cancelled', 'reversed'
            )
        ))
    ),
    CONSTRAINT chk_merchant_settlement_installments_metadata CHECK (jsonb_typeof(metadata) = 'object')
);

CREATE INDEX IF NOT EXISTS idx_merchant_settlement_installments_plan
ON merchant_settlement_installments (plan_id, sequence);

-- Worker scan for claimable rows: unclaimed due rows and expired leases.
CREATE INDEX IF NOT EXISTS idx_merchant_settlement_installments_due
ON merchant_settlement_installments ((GREATEST(due_at, next_dispatch_at, claim_until)), id)
WHERE
status IN ('pending', 'adjusted', 'claimed')
AND LEFT(COALESCE(last_error_code, ''), 14) <> 'manual_review_';

CREATE INDEX IF NOT EXISTS idx_merchant_settlement_installments_claim_expiry
ON merchant_settlement_installments (claim_until)
WHERE
status = 'claimed';

-- Reconciliation scan for instructions sent to Financial Core but unresolved.
CREATE INDEX IF NOT EXISTS idx_merchant_settlement_installments_sent
ON merchant_settlement_installments (next_reconcile_at, id)
WHERE status = 'sent' OR (status = 'succeeded' AND financial_settlement_allocation_id IS NOT NULL);

-- Authoritative refund inbox: unresolved entries fence new settlement claims.
CREATE TABLE IF NOT EXISTS merchant_settlement_refund_inbox (
    event_id text PRIMARY KEY CHECK (char_length(event_id) BETWEEN 1 AND 128),
    refund_id text NOT NULL UNIQUE CHECK (char_length(refund_id) BETWEEN 1 AND 128),
    contract_id uuid NOT NULL REFERENCES contracts (id),
    revision bigint NOT NULL CHECK (revision > 0),
    financial_refund_ref text NOT NULL UNIQUE CHECK (char_length(financial_refund_ref) BETWEEN 1 AND 128),
    external_merchant_id uuid NOT NULL,
    currency text NOT NULL CHECK (currency IN ('IRR', 'EUR', 'USD')),
    remaining_gross_amount_minor bigint NOT NULL CHECK (remaining_gross_amount_minor >= 0),
    reason_code text NOT NULL CHECK (char_length(reason_code) BETWEEN 1 AND 128),
    occurred_at timestamptz NOT NULL,
    correlation_id text NOT NULL CHECK (char_length(correlation_id) BETWEEN 1 AND 128),
    fingerprint bytea NOT NULL CHECK (octet_length(fingerprint) = 32),
    created_at timestamptz NOT NULL,
    next_attempt_at timestamptz NOT NULL,
    applied_at timestamptz,
    UNIQUE (contract_id, revision)
);

CREATE INDEX IF NOT EXISTS idx_merchant_settlement_refund_inbox_due
ON merchant_settlement_refund_inbox (next_attempt_at, event_id)
WHERE applied_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_merchant_settlement_refund_inbox_pending_contract
ON merchant_settlement_refund_inbox (contract_id)
WHERE applied_at IS NULL;

-- This queue records the commercial adjustment and the recovery instruction,
-- not a ledger entry. Financial success requires separate authoritative evidence.
CREATE TABLE IF NOT EXISTS merchant_settlement_adjustments (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    plan_id uuid NOT NULL REFERENCES merchant_settlement_plans (id),
    contract_id uuid NOT NULL REFERENCES contracts (id),
    command_key text NOT NULL CHECK (char_length(command_key) BETWEEN 1 AND 128),
    fingerprint bytea NOT NULL CHECK (octet_length(fingerprint) = 32),
    reason_code text NOT NULL CHECK (char_length(reason_code) BETWEEN 1 AND 128),
    external_merchant_id uuid NOT NULL,
    merchant_entitlement_id text NOT NULL,
    currency text NOT NULL CHECK (currency IN ('IRR', 'EUR', 'USD')),
    original_gross_amount_minor bigint NOT NULL,
    prior_gross_amount_minor bigint NOT NULL,
    revised_gross_amount_minor bigint NOT NULL,
    commission_rate_bps integer NOT NULL CHECK (commission_rate_bps BETWEEN 0 AND 10000),
    revised_commission_amount_minor bigint NOT NULL,
    revised_net_amount_minor bigint NOT NULL,
    paid_amount_minor bigint NOT NULL CHECK (paid_amount_minor >= 0),
    recoverable_amount_minor bigint NOT NULL,
    recovery_delta_amount_minor bigint NOT NULL,
    manual_payable_amount_minor bigint NOT NULL,
    financial_idempotency_key text NOT NULL UNIQUE,
    state text NOT NULL CHECK (
        state IN ('not_required', 'pending', 'accepted', 'unresolved', 'succeeded', 'failed', 'manual_review')
    ),
    financial_adjustment_id text UNIQUE,
    authoritative_result_ref text UNIQUE,
    authoritative_occurred_at timestamptz,
    dispatch_authorized_at timestamptz,
    claim_generation bigint NOT NULL DEFAULT 0 CHECK (claim_generation >= 0),
    next_attempt_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT uq_merchant_settlement_adjustments_command UNIQUE (command_key),
    CHECK (
        original_gross_amount_minor >= prior_gross_amount_minor
        AND prior_gross_amount_minor >= revised_gross_amount_minor
    ),
    CHECK (revised_gross_amount_minor >= 0 AND revised_commission_amount_minor >= 0 AND revised_net_amount_minor >= 0),
    CHECK (revised_gross_amount_minor - revised_commission_amount_minor = revised_net_amount_minor),
    CHECK (recoverable_amount_minor = greatest(paid_amount_minor - revised_net_amount_minor, 0)),
    CHECK (recovery_delta_amount_minor BETWEEN 0 AND recoverable_amount_minor),
    CHECK (manual_payable_amount_minor BETWEEN 0 AND greatest(revised_net_amount_minor - paid_amount_minor, 0)),
    CHECK (recovery_delta_amount_minor = 0 OR btrim(merchant_entitlement_id) <> ''),
    CHECK ((state = 'not_required') = (recovery_delta_amount_minor = 0)),
    CHECK (dispatch_authorized_at IS NULL OR (claim_generation > 0 AND dispatch_authorized_at >= created_at)),
    CHECK (state NOT IN ('accepted', 'unresolved', 'succeeded', 'failed') OR dispatch_authorized_at IS NOT NULL),
    CHECK (state NOT IN ('not_required', 'pending') OR dispatch_authorized_at IS NULL),
    CHECK (state NOT IN ('accepted', 'succeeded') OR financial_adjustment_id IS NOT NULL),
    CHECK (
        state NOT IN ('succeeded', 'failed')
        OR (
            financial_adjustment_id IS NOT NULL
            AND authoritative_result_ref IS NOT NULL
            AND authoritative_occurred_at IS NOT NULL
        )
    )
);

CREATE INDEX IF NOT EXISTS idx_merchant_settlement_adjustments_recovery_due
ON merchant_settlement_adjustments (next_attempt_at, id)
WHERE state IN ('pending', 'accepted', 'unresolved');

-- A later commercial revision absorbs or reallocates older failed amounts.
-- Pin definitive failures to the then-current commercial adjustment, not a
-- timestamp: provider/BNPL clocks and retries need not share an ordering.
ALTER TABLE merchant_settlement_installments
ADD COLUMN IF NOT EXISTS failed_commercial_adjustment_id uuid
REFERENCES merchant_settlement_adjustments (id);

-- A historical success can later be reversed. Pin the observation to the
-- current commercial revision so a subsequent refund absorbs that residual
-- exactly once without relaxing the frozen schedule conservation equation.
ALTER TABLE merchant_settlement_installments
ADD COLUMN IF NOT EXISTS reversal_commercial_adjustment_id uuid
REFERENCES merchant_settlement_adjustments (id);


-- Phase 4 financial snapshots and lifecycle are protected for direct Runtime
-- SQL as well as repository calls. Triggers do not verify external messages:
-- the adapter/use case still owns Financial Core authority and correlation.
CREATE OR REPLACE FUNCTION bnpl.guard_merchant_commission_quote() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF NEW.commission_amount_minor <>
            div(NEW.gross_purchase_amount_minor::numeric * NEW.commission_rate_bps + 5000, 10000)
        OR coalesce(NEW.selection_evidence #>> '{0,family}', '') <> 'merchant_commission'
        OR coalesce(NEW.selection_evidence #>> '{1,family}', '') <> 'merchant_settlement'
        OR jsonb_array_length(NEW.selection_evidence #> '{0,selected}') IS DISTINCT FROM 1
        OR jsonb_array_length(NEW.selection_evidence #> '{1,selected}') IS DISTINCT FROM 1
        OR coalesce(btrim(NEW.selection_evidence #>> '{0,selected,0,assignment_id}'), '') = ''
        OR coalesce(btrim(NEW.selection_evidence #>> '{1,selected,0,assignment_id}'), '') = ''
        OR coalesce(NEW.selection_evidence #>> '{0,selection_timestamp}', '') = ''
        OR coalesce(NEW.selection_evidence #>> '{1,selection_timestamp}', '') = ''
        OR coalesce(NEW.selection_evidence #>> '{0,denied}', 'true') <> 'false'
        OR coalesce(NEW.selection_evidence #>> '{1,denied}', 'true') <> 'false'
        OR (NEW.selection_evidence #>> '{0,selected,0,policy_id}') IS DISTINCT FROM NEW.commission_policy_id
        OR (NEW.selection_evidence #>> '{0,selected,0,policy_configuration_version}') IS DISTINCT FROM NEW.commission_policy_version
        OR (NEW.selection_evidence #>> '{1,selected,0,policy_id}') IS DISTINCT FROM NEW.settlement_policy_id
        OR (NEW.selection_evidence #>> '{1,selected,0,policy_configuration_version}') IS DISTINCT FROM NEW.settlement_policy_version
        OR NOT EXISTS (
            SELECT 1
            FROM bnpl.contracts c
            JOIN bnpl.agreements a ON a.id = c.agreement_id
            WHERE c.id = NEW.contract_id
                AND c.merchant_profile_id = NEW.merchant_profile_id
                AND c.purchase_channel = NEW.purchase_channel
                AND c.financing_plan_code = NEW.financing_plan_code
                AND c.requested_amount_minor = NEW.gross_purchase_amount_minor
                AND c.currency = NEW.currency
                AND a.merchant_profile_id = c.merchant_profile_id
                AND a.template_id = c.agreement_template_id
                AND a.template_version = c.agreement_template_version
                AND (c.point_checkout_session_id IS NULL OR EXISTS (
                    SELECT 1 FROM bnpl.checkout_point_decision_sources p
                    JOIN bnpl.merchant_acceptance_points point ON point.id = p.acceptance_point_id
                        AND point.merchant_profile_id = c.merchant_profile_id
                    WHERE p.decision_id = c.decision_id AND p.checkout_session_id = c.point_checkout_session_id
                        AND NOT EXISTS (
                            SELECT 1
                            FROM jsonb_array_elements(NEW.selection_evidence) AS evidence(item)
                            WHERE NOT EXISTS (
                                SELECT 1 FROM bnpl.policy_assignments assignment
                                JOIN bnpl.policy_versions version ON version.id = assignment.managed_version_id
                                WHERE assignment.id::text = item #>> '{selected,0,assignment_id}'
                                    AND assignment.policy_family = item->>'family'
                                    AND assignment.policy_id = item #>> '{selected,0,policy_id}'
                                    AND assignment.policy_version = item #>> '{selected,0,policy_configuration_version}'
                                    AND assignment.subject_type = item #>> '{selected,0,scope}'
                                    AND assignment.subject_id = item #>> '{selected,0,subject_id}'
                                    AND assignment.valid_from <= (item->>'selection_timestamp')::timestamptz
                                    AND (assignment.valid_until IS NULL OR assignment.valid_until > (item->>'selection_timestamp')::timestamptz)
                                    AND version.published_at <= (item->>'selection_timestamp')::timestamptz
                                    AND (
                                        (assignment.subject_type = 'merchant_acceptance_point' AND assignment.subject_id = p.acceptance_point_id::text)
                                        OR (assignment.subject_type = 'merchant_profile' AND assignment.subject_id = c.merchant_profile_id::text)
                                        OR (assignment.subject_type = 'sales_channel_type' AND assignment.subject_id = point.sales_channel_kind)
                                        OR (assignment.subject_type = 'global' AND assignment.subject_id = '*')
                                    )
                            )
                        )
                ))
        ) THEN
        RAISE EXCEPTION '%', 'merchant commission quote does not match the contract terms'
            USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_commission_quote';
    END IF;
    RETURN NEW;
END;
$body$;

DROP TRIGGER IF EXISTS guard_merchant_commission_quote ON merchant_commission_quotes;
CREATE TRIGGER guard_merchant_commission_quote
BEFORE INSERT ON merchant_commission_quotes
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_merchant_commission_quote();

CREATE OR REPLACE FUNCTION bnpl.guard_merchant_commission_snapshot() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.status <> 'assessed'
            OR NOT EXISTS (
                SELECT 1
                FROM bnpl.merchant_commission_quotes q
                JOIN bnpl.contracts c ON c.id = q.contract_id
                WHERE q.contract_id = NEW.contract_id
                    AND c.agreement_id = NEW.agreement_id
                    AND c.activated_at = NEW.activation_recognized_at
                    AND q.merchant_profile_id = NEW.merchant_profile_id
                    AND q.purchase_channel = NEW.purchase_channel
                    AND q.financing_plan_code = NEW.financing_plan_code
                    AND q.gross_purchase_amount_minor = NEW.gross_purchase_amount_minor
                    AND q.commission_rate_bps = NEW.commission_rate_bps
                    AND q.commission_amount_minor = NEW.commission_amount_minor
                    AND q.currency = NEW.currency
                    AND q.commission_policy_id = NEW.policy_id
                    AND q.commission_policy_version = NEW.policy_version
            ) THEN
            RAISE EXCEPTION '%', 'merchant commission does not match the frozen quote'
                USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_commission_snapshot';
        END IF;
    ELSIF (to_jsonb(NEW) - '{status,metadata,updated_at}'::text[])
            IS DISTINCT FROM (to_jsonb(OLD) - '{status,metadata,updated_at}'::text[])
        OR jsonb_typeof(coalesce(NEW.metadata->'history', '[]'::jsonb)) <> 'array'
        OR (NEW.metadata - 'history') IS DISTINCT FROM (OLD.metadata - 'history')
        OR EXISTS (
            SELECT 1
            FROM jsonb_array_elements(coalesce(OLD.metadata->'history', '[]'::jsonb))
                WITH ORDINALITY AS prior(entry, entry_no)
            WHERE prior.entry IS DISTINCT FROM (NEW.metadata->'history')->(prior.entry_no::integer - 1)
        )
        OR (NEW.status IS DISTINCT FROM OLD.status
            AND NOT (OLD.status IN ('assessed', 'adjusted') AND NEW.status IN ('adjusted', 'canceled'))) THEN
        RAISE EXCEPTION '%', 'merchant commission history cannot be rewritten'
            USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_commission_snapshot';
    END IF;
    RETURN NEW;
END;
$body$;

DROP TRIGGER IF EXISTS guard_merchant_commission_snapshot ON merchant_commissions;
CREATE TRIGGER guard_merchant_commission_snapshot
BEFORE INSERT OR UPDATE ON merchant_commissions
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_merchant_commission_snapshot();

CREATE OR REPLACE FUNCTION bnpl.guard_merchant_settlement_plan_snapshot() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.status <> 'pending'
            OR NEW.recoverable_amount_minor <> 0
            OR NOT EXISTS (
                SELECT 1
                FROM bnpl.merchant_commissions m
                JOIN bnpl.merchant_commission_quotes q ON q.contract_id = m.contract_id
                WHERE m.id = NEW.merchant_commission_id
                    AND m.contract_id = NEW.contract_id
                    AND m.merchant_profile_id = NEW.merchant_profile_id
                    AND m.gross_purchase_amount_minor = NEW.gross_purchase_amount_minor
                    AND m.commission_amount_minor = NEW.commission_amount_minor
                    AND m.currency = NEW.currency
                    AND m.agreement_id = NEW.agreement_id
                    AND m.activation_recognized_at = NEW.activation_recognized_at
                    AND q.settlement_policy_id = NEW.policy_id
                    AND q.settlement_policy_version = NEW.policy_version
            ) THEN
            RAISE EXCEPTION '%', 'settlement plan does not match its own frozen quote and commission'
                USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_settlement_plan_snapshot';
        END IF;
    ELSIF (to_jsonb(NEW) - '{status,recoverable_amount_minor,metadata,updated_at}'::text[])
            IS DISTINCT FROM (to_jsonb(OLD) - '{status,recoverable_amount_minor,metadata,updated_at}'::text[])
        OR jsonb_typeof(coalesce(NEW.metadata->'history', '[]'::jsonb)) <> 'array'
        OR (NEW.metadata - 'history') IS DISTINCT FROM (OLD.metadata - 'history')
        OR EXISTS (
            SELECT 1
            FROM jsonb_array_elements(coalesce(OLD.metadata->'history', '[]'::jsonb))
                WITH ORDINALITY AS prior(entry, entry_no)
            WHERE prior.entry IS DISTINCT FROM (NEW.metadata->'history')->(prior.entry_no::integer - 1)
        )
        OR (NEW.status IS DISTINCT FROM OLD.status
            AND NOT (OLD.status IN ('pending', 'adjusted') AND NEW.status IN ('adjusted', 'completed', 'canceled'))) THEN
        RAISE EXCEPTION '%', 'settlement plan history or lifecycle is invalid'
            USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_settlement_plan_snapshot';
    END IF;
    RETURN NEW;
END;
$body$;

DROP TRIGGER IF EXISTS guard_merchant_settlement_plan_snapshot ON merchant_settlement_plans;
CREATE TRIGGER guard_merchant_settlement_plan_snapshot
BEFORE INSERT OR UPDATE ON merchant_settlement_plans
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_merchant_settlement_plan_snapshot();

CREATE OR REPLACE FUNCTION bnpl.guard_merchant_settlement_installment() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NOT (NEW.status = 'pending' OR (NEW.status = 'canceled' AND NEW.amount_minor = 0))
            OR NEW.claim_generation <> 0
            OR NEW.claim_origin_status IS NOT NULL
            OR NEW.pre_dispatch_attempt_count <> 0 OR NEW.next_dispatch_at IS NOT NULL
            OR NEW.failed_commercial_adjustment_id IS NOT NULL
            OR NEW.reversal_commercial_adjustment_id IS NOT NULL
            OR num_nonnulls(NEW.financial_settlement_instruction_id, NEW.financial_settlement_attempt_id,
                NEW.dispatch_merchant_id, NEW.dispatch_entitlement_id, NEW.succeeded_at, NEW.failed_at,
                NEW.financial_settlement_allocation_id, NEW.payout_status_evidence) <> 0
            OR NEW.payout_status_history <> '[]'::jsonb OR NEW.payout_status_conflict THEN
            RAISE EXCEPTION '%', 'settlement installments must start as unsent scheduled amounts'
                USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_settlement_installment';
        END IF;
        RETURN NEW;
    END IF;

    -- A claim is a lease, not a financial transition. Preserve the exact
    -- editable state through reclaims; restore it on an undispatched release.
    -- This field is database-managed and not writable by the runtime role.
    IF NEW.claim_origin_status IS DISTINCT FROM OLD.claim_origin_status THEN
        RAISE EXCEPTION '%', 'settlement claim origin is assigned by the database'
            USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_settlement_installment';
    END IF;

    IF OLD.status <> 'claimed' AND NEW.status = 'claimed' THEN
        NEW.claim_origin_status := OLD.status;
    ELSIF OLD.status = 'claimed' AND NEW.status <> 'claimed' THEN
        IF NEW.status IN ('pending', 'adjusted') AND NEW.status IS DISTINCT FROM OLD.claim_origin_status THEN
            RAISE EXCEPTION '%', 'undispatched claim must restore its original status'
                USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_settlement_installment';
        END IF;
        NEW.claim_origin_status := NULL;
    END IF;

    IF (
        NEW.pre_dispatch_attempt_count IS DISTINCT FROM OLD.pre_dispatch_attempt_count
        AND NOT (
            OLD.status = 'claimed' AND NEW.status IN ('pending', 'adjusted')
            AND NEW.pre_dispatch_attempt_count::numeric = OLD.pre_dispatch_attempt_count::numeric + 1
            AND NEW.next_dispatch_at IS NOT NULL
            AND NEW.next_dispatch_at > NEW.updated_at
            AND NEW.next_dispatch_at <= NEW.updated_at + INTERVAL '1 hour'
        )
    ) OR (
        NEW.next_dispatch_at IS DISTINCT FROM OLD.next_dispatch_at
        AND NOT (
            (OLD.status = 'claimed' AND NEW.status IN ('pending', 'adjusted')
                AND NEW.next_dispatch_at IS NOT NULL
                AND NEW.next_dispatch_at > NEW.updated_at
                AND NEW.next_dispatch_at <= NEW.updated_at + INTERVAL '1 hour')
            OR (NEW.next_dispatch_at IS NULL AND (
                NEW.status IN ('sent', 'canceled')
                OR (OLD.status = 'claimed' AND NEW.status IN ('pending', 'adjusted')
                    AND LEFT(COALESCE(NEW.last_error_code, ''), 14) = 'manual_review_')
            ))
        )
    ) THEN
        RAISE EXCEPTION '%', 'settlement pre-dispatch retry transition is invalid'
            USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_settlement_installment';
    END IF;

    IF NEW.failed_commercial_adjustment_id IS DISTINCT FROM OLD.failed_commercial_adjustment_id
        OR NEW.reversal_commercial_adjustment_id IS DISTINCT FROM OLD.reversal_commercial_adjustment_id THEN
        RAISE EXCEPTION '%', 'failed settlement attribution is assigned by the database'
            USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_settlement_installment';
    END IF;

    IF ROW(NEW.id, NEW.plan_id, NEW.sequence, NEW.share_bps, NEW.due_at, NEW.idempotency_key, NEW.created_at, NEW.metadata)
        IS DISTINCT FROM
        ROW(OLD.id, OLD.plan_id, OLD.sequence, OLD.share_bps, OLD.due_at, OLD.idempotency_key, OLD.created_at, OLD.metadata)
        OR (NEW.status IS DISTINCT FROM OLD.status AND NOT (
            (OLD.status = 'pending' AND NEW.status IN ('adjusted', 'claimed', 'canceled'))
            OR (OLD.status = 'adjusted' AND NEW.status IN ('claimed', 'canceled'))
            OR (OLD.status = 'claimed' AND NEW.status IN ('pending', 'adjusted', 'sent', 'canceled'))
            OR (OLD.status = 'sent' AND NEW.status IN ('succeeded', 'failed'))
        ))
        OR (OLD.status IN ('sent', 'succeeded', 'failed', 'canceled') AND OLD.amount_minor <> NEW.amount_minor)
        OR (NEW.amount_minor <> OLD.amount_minor AND NEW.status <> 'adjusted')
        OR NEW.amount_minor > OLD.amount_minor
        OR (OLD.financial_settlement_instruction_id IS NOT NULL AND NEW.financial_settlement_instruction_id IS DISTINCT FROM OLD.financial_settlement_instruction_id)
        OR (OLD.financial_settlement_attempt_id IS NOT NULL AND NEW.financial_settlement_attempt_id IS DISTINCT FROM OLD.financial_settlement_attempt_id)
        OR (OLD.dispatch_merchant_id IS NOT NULL AND NEW.dispatch_merchant_id IS DISTINCT FROM OLD.dispatch_merchant_id)
        OR (OLD.dispatch_entitlement_id IS NOT NULL AND NEW.dispatch_entitlement_id IS DISTINCT FROM OLD.dispatch_entitlement_id)
        OR (OLD.succeeded_at IS NOT NULL AND NEW.succeeded_at IS DISTINCT FROM OLD.succeeded_at)
        OR (OLD.failed_at IS NOT NULL AND NEW.failed_at IS DISTINCT FROM OLD.failed_at)
        OR (OLD.financial_settlement_allocation_id IS NOT NULL AND NEW.financial_settlement_allocation_id IS DISTINCT FROM OLD.financial_settlement_allocation_id)
        OR (OLD.payout_status_conflict AND NOT NEW.payout_status_conflict)
        OR EXISTS (
            SELECT 1 FROM jsonb_array_elements(OLD.payout_status_history) WITH ORDINALITY AS prior(entry, entry_no)
            WHERE prior.entry IS DISTINCT FROM NEW.payout_status_history->(prior.entry_no::integer - 1)
        )
        OR jsonb_array_length(NEW.payout_status_history) > jsonb_array_length(OLD.payout_status_history) + 1
        OR (NEW.payout_status_evidence IS DISTINCT FROM OLD.payout_status_evidence AND (
            NEW.payout_status_evidence IS NULL OR NEW.financial_settlement_allocation_id IS NULL OR OLD.payout_status_conflict
            OR coalesce(NEW.payout_status_evidence ->> 'status_changed_at', '') = ''
            OR (OLD.payout_status_evidence ->> 'status' IN ('failed', 'cancelled', 'reversed')
                AND NEW.payout_status_evidence ->> 'status' IS DISTINCT FROM OLD.payout_status_evidence ->> 'status')
            OR (OLD.payout_status_evidence ->> 'status' = 'succeeded'
                AND NEW.payout_status_evidence ->> 'status' NOT IN ('succeeded', 'reversed'))
            OR jsonb_array_length(NEW.payout_status_history) <> jsonb_array_length(OLD.payout_status_history) + 1
            OR NEW.payout_status_history->-1 IS DISTINCT FROM jsonb_build_object('disposition', 'advance', 'observation', NEW.payout_status_evidence)
        ))
        OR (OLD.status IN ('succeeded', 'failed', 'canceled') AND NEW IS DISTINCT FROM OLD AND (
            OLD.financial_settlement_allocation_id IS NULL OR OLD.status = 'canceled'
            OR (to_jsonb(NEW) - '{payout_status_evidence,payout_status_history,payout_status_conflict,last_reconciled_at,next_reconcile_at,reconcile_attempt_count,last_error_code,updated_at}'::text[])
                IS DISTINCT FROM (to_jsonb(OLD) - '{payout_status_evidence,payout_status_history,payout_status_conflict,last_reconciled_at,next_reconcile_at,reconcile_attempt_count,last_error_code,updated_at}'::text[])
        ))
        OR (NEW.status = 'claimed' AND (OLD.status <> 'claimed' OR ROW(OLD.claim_owner, OLD.claim_until) IS DISTINCT FROM ROW(NEW.claim_owner, NEW.claim_until))
            AND NEW.claim_generation::numeric <> OLD.claim_generation::numeric + 1)
        OR (NEW.claim_generation <> OLD.claim_generation AND NOT (
            NEW.status = 'claimed'
            AND (OLD.status <> 'claimed' OR (
                OLD.claim_until <= NEW.updated_at
                AND ROW(OLD.claim_owner, OLD.claim_until) IS DISTINCT FROM ROW(NEW.claim_owner, NEW.claim_until)
            ))
        )) THEN
        RAISE EXCEPTION '%', 'settlement installment history, claim generation, or lifecycle is invalid'
            USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_settlement_installment';
    END IF;

    IF OLD.status IS DISTINCT FROM NEW.status AND NEW.status = 'failed' THEN
        IF NEW.failed_at IS NULL OR coalesce(btrim(NEW.financial_settlement_instruction_id), '') = '' THEN
            RAISE EXCEPTION '%', 'failed settlement requires an authoritative identity and instant'
                USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_settlement_installment';
        END IF;

        SELECT id INTO NEW.failed_commercial_adjustment_id
        FROM bnpl.merchant_settlement_adjustments
        WHERE plan_id = NEW.plan_id AND reason_code <> 'late_settlement_after_cancel'
        ORDER BY revised_gross_amount_minor ASC, created_at DESC, id DESC
        LIMIT 1;
    END IF;

    IF NEW.status = 'succeeded' AND NEW.payout_status_evidence ->> 'status' = 'reversed'
        AND OLD.payout_status_evidence ->> 'status' IS DISTINCT FROM 'reversed' THEN
        SELECT id INTO NEW.reversal_commercial_adjustment_id
        FROM bnpl.merchant_settlement_adjustments
        WHERE plan_id = NEW.plan_id AND reason_code <> 'late_settlement_after_cancel'
        ORDER BY revised_gross_amount_minor ASC, created_at DESC, id DESC
        LIMIT 1;
    END IF;
    RETURN NEW;
END;
$body$;

DROP TRIGGER IF EXISTS guard_merchant_settlement_installment ON merchant_settlement_installments;
CREATE TRIGGER guard_merchant_settlement_installment
BEFORE INSERT OR UPDATE ON merchant_settlement_installments
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_merchant_settlement_installment();

CREATE OR REPLACE FUNCTION bnpl.verify_merchant_settlement_initial_totals() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
DECLARE
    total_shares bigint;
    total_minor numeric;
BEGIN
    SELECT sum(share_bps), sum(amount_minor) INTO total_shares, total_minor
    FROM bnpl.merchant_settlement_installments
    WHERE plan_id = NEW.id;

    IF total_shares IS DISTINCT FROM 10000::bigint
        OR total_minor IS DISTINCT FROM NEW.net_settlement_amount_minor::numeric THEN
        RAISE EXCEPTION '%', 'initial settlement installments must sum to the plan net and full share'
            USING ERRCODE = '23514', CONSTRAINT = 'verify_merchant_settlement_initial_totals';
    END IF;
    RETURN NULL;
END;
$body$;

DROP TRIGGER IF EXISTS verify_merchant_settlement_initial_totals ON merchant_settlement_plans;
CREATE CONSTRAINT TRIGGER verify_merchant_settlement_initial_totals
AFTER INSERT ON merchant_settlement_plans
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION bnpl.verify_merchant_settlement_initial_totals();


CREATE OR REPLACE FUNCTION bnpl.guard_merchant_settlement_refund_inbox() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.applied_at IS NOT NULL OR NOT EXISTS (
            SELECT 1
            FROM bnpl.contracts c
            JOIN bnpl.merchant_profiles m ON m.id = c.merchant_profile_id
            WHERE c.id = NEW.contract_id
                AND c.currency = NEW.currency
                AND m.external_merchant_id = NEW.external_merchant_id
                AND NEW.remaining_gross_amount_minor <= c.requested_amount_minor
        ) THEN
            RAISE EXCEPTION '%', 'refund receipt does not match the purchasing contract'
                USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_settlement_refund_inbox';
        END IF;
    ELSIF (to_jsonb(NEW) - '{next_attempt_at,applied_at}'::text[])
            IS DISTINCT FROM (to_jsonb(OLD) - '{next_attempt_at,applied_at}'::text[])
        OR (OLD.applied_at IS NOT NULL AND NEW IS DISTINCT FROM OLD) THEN
        RAISE EXCEPTION '%', 'applied refund receipt and receipt identity are immutable'
            USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_settlement_refund_inbox';
    END IF;
    RETURN NEW;
END;
$body$;

DROP TRIGGER IF EXISTS guard_merchant_settlement_refund_inbox ON merchant_settlement_refund_inbox;
CREATE TRIGGER guard_merchant_settlement_refund_inbox
BEFORE INSERT OR UPDATE ON merchant_settlement_refund_inbox
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_merchant_settlement_refund_inbox();

-- At most one value-changing refund can spend the same prior gross.
-- This also fences competing writers using a repeatable-read snapshot.
CREATE UNIQUE INDEX IF NOT EXISTS uq_msa_nonzero_prior_gross
ON merchant_settlement_adjustments (plan_id, prior_gross_amount_minor)
WHERE revised_gross_amount_minor < prior_gross_amount_minor AND reason_code <> 'late_settlement_after_cancel';

CREATE OR REPLACE FUNCTION bnpl.guard_merchant_settlement_adjustment() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
DECLARE
    previous_gross bigint;
    late_after_cancel boolean;
    gross_overpayment numeric;
    effective_paid numeric;
    pending_exposure numeric;
BEGIN
    IF TG_OP = 'INSERT' THEN
        late_after_cancel := NEW.reason_code = 'late_settlement_after_cancel'
            OR starts_with(NEW.command_key, 'late_settlement:');
        IF ((late_after_cancel AND NEW.state <> 'manual_review')
                OR (NOT late_after_cancel AND NEW.state NOT IN ('not_required', 'pending')))
            OR NEW.claim_generation <> 0
            OR NEW.dispatch_authorized_at IS NOT NULL
            OR num_nonnulls(NEW.financial_adjustment_id, NEW.authoritative_result_ref, NEW.authoritative_occurred_at) <> 0
            OR NEW.revised_commission_amount_minor <>
                div(NEW.revised_gross_amount_minor::numeric * NEW.commission_rate_bps + 5000, 10000)
            OR NOT EXISTS (
                SELECT 1
                FROM bnpl.merchant_settlement_plans p
                JOIN bnpl.merchant_commissions m ON m.id = p.merchant_commission_id
                JOIN bnpl.contracts c ON c.id = p.contract_id
                JOIN bnpl.merchant_profiles mp ON mp.id = p.merchant_profile_id
                WHERE p.id = NEW.plan_id
                    AND c.id = NEW.contract_id
                    AND p.currency = NEW.currency
                    AND p.gross_purchase_amount_minor = NEW.original_gross_amount_minor
                    AND m.commission_rate_bps = NEW.commission_rate_bps
                    AND mp.external_merchant_id = NEW.external_merchant_id
                    AND coalesce(c.financial_merchant_entitlement_id::text, '') = NEW.merchant_entitlement_id
                FOR UPDATE OF p
            ) THEN
            RAISE EXCEPTION '%', 'settlement adjustment does not match its financial commitment'
                USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_settlement_adjustment';
        END IF;

        SELECT coalesce(min(revised_gross_amount_minor), NEW.original_gross_amount_minor)
        INTO previous_gross
        FROM bnpl.merchant_settlement_adjustments
        WHERE plan_id = NEW.plan_id AND reason_code <> 'late_settlement_after_cancel';

        IF late_after_cancel AND (
            NEW.reason_code <> 'late_settlement_after_cancel' OR NEW.revised_gross_amount_minor <> 0
            OR NEW.revised_net_amount_minor <> 0 OR NEW.manual_payable_amount_minor <> 0
            OR NOT EXISTS (
                SELECT 1
                FROM bnpl.merchant_settlement_installments i
                JOIN bnpl.merchant_settlement_plans p ON p.id = i.plan_id
                JOIN bnpl.merchant_commissions m ON m.id = p.merchant_commission_id
                JOIN bnpl.contracts c ON c.id = p.contract_id
                WHERE p.id = NEW.plan_id
                    AND (p.status = 'canceled' OR m.status = 'canceled')
                    AND c.status IN ('canceling', 'canceled')
                    AND i.status = 'succeeded'
                    AND NEW.command_key = 'late_settlement:' || i.id::text
                    AND NEW.recovery_delta_amount_minor = i.amount_minor
            )
        ) THEN
            RAISE EXCEPTION '%', 'late recovery must match a paid installment on the canceled plan'
                USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_settlement_adjustment';
        END IF;

        IF NEW.prior_gross_amount_minor <> previous_gross THEN
            RAISE EXCEPTION '%', 'settlement adjustment uses a superseded gross amount'
                USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_settlement_adjustment';
        END IF;
        -- Freeze the true paid amount at revision time. Subsequent
        -- authoritative reversals may change current economics, not this snapshot.
        SELECT coalesce(sum(i.amount_minor) FILTER (WHERE i.status = 'succeeded'
            AND coalesce(i.payout_status_evidence ->> 'status', 'succeeded') = 'succeeded'), 0)
        INTO effective_paid FROM bnpl.merchant_settlement_installments i WHERE i.plan_id = NEW.plan_id;
        IF effective_paid <> NEW.paid_amount_minor THEN
            RAISE EXCEPTION '%', 'adjustment paid snapshot disagrees with effective payout evidence'
                USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_settlement_adjustment';
        END IF;
        IF NEW.state = 'pending' THEN
            -- Commercial revision may precede the plan cache update.
            gross_overpayment := greatest(effective_paid - NEW.revised_net_amount_minor, 0);
            SELECT coalesce(sum(a.recovery_delta_amount_minor), 0) INTO pending_exposure
            FROM bnpl.merchant_settlement_adjustments a WHERE a.plan_id = NEW.plan_id
                AND (a.state = 'pending' OR (a.dispatch_authorized_at IS NOT NULL AND a.state <> 'failed'));
            IF pending_exposure + NEW.recovery_delta_amount_minor > gross_overpayment
                OR EXISTS (SELECT 1 FROM bnpl.merchant_settlement_installments i
                    WHERE i.plan_id = NEW.plan_id AND i.payout_status_conflict) THEN
                RAISE EXCEPTION '%', 'recovery instruction exceeds current effective overpayment'
                    USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_settlement_adjustment';
            END IF;
        END IF;
    ELSIF (to_jsonb(NEW) - '{state,financial_adjustment_id,authoritative_result_ref,authoritative_occurred_at,dispatch_authorized_at,claim_generation,next_attempt_at,updated_at}'::text[])
            IS DISTINCT FROM (to_jsonb(OLD) - '{state,financial_adjustment_id,authoritative_result_ref,authoritative_occurred_at,dispatch_authorized_at,claim_generation,next_attempt_at,updated_at}'::text[])
        OR (OLD.state IN ('not_required', 'succeeded', 'failed', 'manual_review') AND NEW IS DISTINCT FROM OLD)
        OR NEW.claim_generation::numeric NOT BETWEEN OLD.claim_generation::numeric AND OLD.claim_generation::numeric + 1
        OR (OLD.dispatch_authorized_at IS NOT NULL AND NEW.dispatch_authorized_at IS DISTINCT FROM OLD.dispatch_authorized_at)
        OR (NEW.dispatch_authorized_at IS DISTINCT FROM OLD.dispatch_authorized_at AND NOT (
            OLD.state = 'pending' AND NEW.state = 'unresolved' AND NEW.claim_generation = OLD.claim_generation
            AND NEW.dispatch_authorized_at < OLD.next_attempt_at AND NEW.dispatch_authorized_at >= OLD.updated_at
        ))
        OR (OLD.state = 'pending' AND NEW.state NOT IN ('pending', 'manual_review', 'unresolved'))
        OR (OLD.state IN ('accepted', 'unresolved') AND NEW.state NOT IN ('accepted', 'unresolved', 'succeeded', 'failed', 'manual_review'))
        OR (OLD.financial_adjustment_id IS NOT NULL AND NEW.financial_adjustment_id IS DISTINCT FROM OLD.financial_adjustment_id)
        OR (OLD.authoritative_result_ref IS NOT NULL AND NEW.authoritative_result_ref IS DISTINCT FROM OLD.authoritative_result_ref)
        OR (OLD.authoritative_occurred_at IS NOT NULL AND NEW.authoritative_occurred_at IS DISTINCT FROM OLD.authoritative_occurred_at)
        OR (NEW.state NOT IN ('succeeded', 'failed') AND num_nonnulls(NEW.authoritative_result_ref, NEW.authoritative_occurred_at) <> 0) THEN
        RAISE EXCEPTION '%', 'settlement recovery identity or outcome is immutable'
            USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_settlement_adjustment';
    END IF;
    IF TG_OP = 'UPDATE' AND NEW.dispatch_authorized_at IS NOT NULL AND OLD.dispatch_authorized_at IS NULL THEN
        SELECT p.recoverable_amount_minor INTO STRICT gross_overpayment
        FROM bnpl.merchant_settlement_plans p JOIN bnpl.contracts c ON c.id = p.contract_id
        WHERE p.id = NEW.plan_id AND c.status = 'active' FOR UPDATE OF p;
        SELECT coalesce(sum(a.recovery_delta_amount_minor), 0) INTO pending_exposure
        FROM bnpl.merchant_settlement_adjustments a WHERE a.plan_id = NEW.plan_id
            AND (a.state = 'pending' OR (a.dispatch_authorized_at IS NOT NULL AND a.state <> 'failed'));
        IF pending_exposure > gross_overpayment OR EXISTS (
            SELECT 1 FROM bnpl.merchant_settlement_installments i
            WHERE i.plan_id = NEW.plan_id AND i.payout_status_conflict
        ) THEN
            RAISE EXCEPTION '%', 'recovery dispatch exceeds current effective overpayment'
                USING ERRCODE = '23514', CONSTRAINT = 'guard_merchant_settlement_adjustment';
        END IF;
    END IF;
    RETURN NEW;
END;
$body$;

DROP TRIGGER IF EXISTS guard_merchant_settlement_adjustment ON merchant_settlement_adjustments;
CREATE TRIGGER guard_merchant_settlement_adjustment
BEFORE INSERT OR UPDATE ON merchant_settlement_adjustments
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_merchant_settlement_adjustment();

CREATE OR REPLACE FUNCTION bnpl.verify_merchant_settlement_adjusted_totals() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
DECLARE
    remaining_minor numeric;
    canceled_plan boolean;
BEGIN
    -- Several adjustments in a transaction may supersede this row before
    -- the deferred check. The current settlement rows reflect only the last gross.
    IF NEW.reason_code <> 'late_settlement_after_cancel' AND EXISTS (
        SELECT 1
        FROM bnpl.merchant_settlement_adjustments a
        WHERE a.plan_id = NEW.plan_id
            AND a.reason_code <> 'late_settlement_after_cancel'
            AND a.revised_gross_amount_minor < NEW.revised_gross_amount_minor
    ) THEN
        RETURN NULL;
    END IF;

    SELECT coalesce(sum(amount_minor) FILTER (WHERE status IN ('pending', 'adjusted', 'claimed', 'sent')), 0)
    INTO remaining_minor
    FROM bnpl.merchant_settlement_installments
    WHERE plan_id = NEW.plan_id;

    SELECT p.status = 'canceled' OR m.status = 'canceled' INTO STRICT canceled_plan
    FROM bnpl.merchant_settlement_plans p
    JOIN bnpl.merchant_commissions m ON m.id = p.merchant_commission_id
    WHERE p.id = NEW.plan_id;

    IF (canceled_plan AND NEW.manual_payable_amount_minor <> 0)
        OR (NOT canceled_plan AND remaining_minor + NEW.manual_payable_amount_minor <>
            greatest(NEW.revised_net_amount_minor - NEW.paid_amount_minor, 0)) THEN
        RAISE EXCEPTION '%', 'revised settlement installment totals do not match refund evidence'
            USING ERRCODE = '23514', CONSTRAINT = 'verify_merchant_settlement_adjusted_totals';
    END IF;
    RETURN NULL;
END;
$body$;

DROP TRIGGER IF EXISTS verify_merchant_settlement_adjusted_totals ON merchant_settlement_adjustments;
CREATE CONSTRAINT TRIGGER verify_merchant_settlement_adjusted_totals
AFTER INSERT ON merchant_settlement_adjustments
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION bnpl.verify_merchant_settlement_adjusted_totals();


CREATE OR REPLACE FUNCTION bnpl.guard_contract_merchant_financial_binding() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF (OLD.financial_merchant_entitlement_id IS NOT NULL AND
                NEW.financial_merchant_entitlement_id IS DISTINCT FROM OLD.financial_merchant_entitlement_id)
            OR (OLD.financial_merchant_entitlement_id IS NOT NULL AND OLD.activated_at IS NOT NULL AND
                NEW.activated_at IS DISTINCT FROM OLD.activated_at) THEN
            RAISE EXCEPTION '%', 'recognized merchant financial identity and activation anchor are immutable'
                USING ERRCODE = '23514', CONSTRAINT = 'guard_contract_merchant_financial_binding';
        END IF;

        IF ROW(NEW.id, NEW.merchant_profile_id, NEW.purchase_channel, NEW.financing_plan_version_id,
                NEW.financing_plan_code, NEW.agreement_id, NEW.agreement_template_id, NEW.agreement_template_version,
                NEW.currency, NEW.requested_amount_minor)
            IS DISTINCT FROM
            ROW(OLD.id, OLD.merchant_profile_id, OLD.purchase_channel, OLD.financing_plan_version_id,
                OLD.financing_plan_code, OLD.agreement_id, OLD.agreement_template_id, OLD.agreement_template_version,
                OLD.currency, OLD.requested_amount_minor)
            AND EXISTS (SELECT 1 FROM bnpl.merchant_commission_quotes WHERE contract_id = OLD.id) THEN
            RAISE EXCEPTION '%', 'contract facts frozen by the merchant quote cannot change'
                USING ERRCODE = '23514', CONSTRAINT = 'guard_contract_merchant_financial_binding';
        END IF;

        IF NEW.financial_merchant_entitlement_id IS NOT DISTINCT FROM OLD.financial_merchant_entitlement_id THEN
            RETURN NEW;
        END IF;
    END IF;

    IF NEW.financial_merchant_entitlement_id IS NOT NULL AND (
        NEW.financial_merchant_entitlement_id = '00000000-0000-0000-0000-000000000000'::uuid
        OR NOT EXISTS (SELECT 1 FROM bnpl.merchant_commission_quotes WHERE contract_id = NEW.id)
    ) THEN
        RAISE EXCEPTION '%', 'merchant financial recognition requires a frozen contract quote'
            USING ERRCODE = '23514', CONSTRAINT = 'guard_contract_merchant_financial_binding';
    END IF;
    RETURN NEW;
END;
$body$;

DROP TRIGGER IF EXISTS guard_contract_merchant_financial_binding ON contracts;
CREATE TRIGGER guard_contract_merchant_financial_binding
BEFORE UPDATE ON contracts
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_contract_merchant_financial_binding();

DROP TRIGGER IF EXISTS verify_contract_insert_merchant_financial_binding ON contracts;
CREATE CONSTRAINT TRIGGER verify_contract_insert_merchant_financial_binding
AFTER INSERT ON contracts
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION bnpl.guard_contract_merchant_financial_binding();

CREATE UNIQUE INDEX IF NOT EXISTS uq_merchant_settlement_allocation_identity
ON merchant_settlement_installments (financial_settlement_allocation_id)
WHERE financial_settlement_allocation_id IS NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS uq_merchant_settlement_instruction_identity
ON merchant_settlement_installments (financial_settlement_instruction_id)
WHERE financial_settlement_instruction_id IS NOT NULL;

CREATE OR REPLACE FUNCTION bnpl.verify_merchant_settlement_installment_totals() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, bnpl AS $body$
DECLARE
    settlement_plan_id uuid;
    plan_status text;
    plan_net bigint;
    plan_recoverable bigint;
    commission_status text;
    contract_status text;
    latest_adjustment uuid;
    revised_net bigint;
    manual_payable bigint;
    paid numeric;
    reversed_historical numeric;
    reversed_current numeric;
    pending_recoveries numeric;
    dispatched_exposure numeric;
    recovered numeric;
    review_conflict boolean;
    newly_completed boolean := false;
    scheduled numeric;
    failed_current numeric;
    recovery_authorized numeric;
    scheduled_count bigint;
    unsent_count bigint;
    share_total bigint;
    original_minor numeric;
    commercially_canceled boolean;
BEGIN
    IF TG_TABLE_NAME = 'merchant_settlement_installments' THEN
        settlement_plan_id := NEW.plan_id;

        IF TG_OP = 'INSERT' THEN
            SELECT sum(share_bps), sum(amount_minor) INTO share_total, original_minor
            FROM bnpl.merchant_settlement_installments
            WHERE plan_id = settlement_plan_id;

            SELECT net_settlement_amount_minor INTO STRICT plan_net
            FROM bnpl.merchant_settlement_plans WHERE id = settlement_plan_id;

            IF share_total IS DISTINCT FROM 10000::bigint OR original_minor IS DISTINCT FROM plan_net::numeric THEN
                RAISE EXCEPTION '%', 'settlement installment insert exceeds the frozen schedule'
                    USING ERRCODE = '23514', CONSTRAINT = 'verify_merchant_settlement_installment_totals';
            END IF;
            RETURN NULL;
        END IF;

        -- Lease/dispatch/reconciliation transitions within the same payable
        -- class do not change the financial position.
        IF NEW.amount_minor = OLD.amount_minor
            AND NEW.payout_status_evidence IS NOT DISTINCT FROM OLD.payout_status_evidence
            AND NEW.payout_status_conflict IS NOT DISTINCT FROM OLD.payout_status_conflict
            AND (NEW.status = OLD.status OR (
            NEW.status IN ('pending', 'adjusted', 'claimed', 'sent')
            AND OLD.status IN ('pending', 'adjusted', 'claimed', 'sent')
        )) THEN
            RETURN NULL;
        END IF;
    ELSIF TG_TABLE_NAME = 'merchant_settlement_plans' THEN
        IF ROW(NEW.status, NEW.recoverable_amount_minor) IS NOT DISTINCT FROM
            ROW(OLD.status, OLD.recoverable_amount_minor) THEN
            RETURN NULL;
        END IF;

        settlement_plan_id := NEW.id;
        newly_completed := OLD.status <> 'completed' AND NEW.status = 'completed';
    ELSIF TG_TABLE_NAME = 'merchant_commissions' THEN
        IF NEW.status = OLD.status OR NEW.status <> 'canceled' THEN
            RETURN NULL;
        END IF;

        SELECT id INTO settlement_plan_id FROM bnpl.merchant_settlement_plans WHERE merchant_commission_id = NEW.id;
        IF NOT FOUND THEN
            RETURN NULL;
        END IF;
    ELSE
        settlement_plan_id := NEW.plan_id;
    END IF;

    -- Official allocated rows cannot become terminal without the
    -- correlated authoritative status. Legacy fixture rows lack that receipt.
    IF EXISTS (
        SELECT 1 FROM bnpl.merchant_settlement_installments i
        WHERE i.plan_id = settlement_plan_id AND i.financial_settlement_allocation_id IS NOT NULL AND (
            (i.status = 'succeeded' AND coalesce(i.payout_status_evidence ->> 'status', '') NOT IN ('succeeded', 'reversed'))
            OR (i.status = 'failed' AND coalesce(i.payout_status_evidence ->> 'status', '') NOT IN ('failed', 'cancelled', 'reversed'))
        )
    ) THEN
        RAISE EXCEPTION '%', 'terminal allocated payout requires authoritative evidence'
            USING ERRCODE = '23514', CONSTRAINT = 'verify_merchant_settlement_installment_totals';
    END IF;

    SELECT p.status, p.net_settlement_amount_minor, p.recoverable_amount_minor, m.status, c.status
    INTO STRICT plan_status, plan_net, plan_recoverable, commission_status, contract_status
    FROM bnpl.merchant_settlement_plans p
    JOIN bnpl.merchant_commissions m ON m.id = p.merchant_commission_id
    JOIN bnpl.contracts c ON c.id = p.contract_id
    WHERE p.id = settlement_plan_id
    FOR UPDATE OF p;

    SELECT id, revised_net_amount_minor, manual_payable_amount_minor
    INTO latest_adjustment, revised_net, manual_payable
    FROM bnpl.merchant_settlement_adjustments
    WHERE plan_id = settlement_plan_id AND reason_code <> 'late_settlement_after_cancel'
    ORDER BY revised_gross_amount_minor ASC, created_at DESC, id DESC
    LIMIT 1;

    SELECT coalesce(sum(amount_minor) FILTER (WHERE status = 'succeeded'
            AND coalesce(payout_status_evidence ->> 'status', 'succeeded') = 'succeeded'), 0),
        coalesce(sum(amount_minor) FILTER (WHERE status = 'succeeded' AND payout_status_evidence ->> 'status' = 'reversed'), 0),
        coalesce(sum(amount_minor) FILTER (WHERE status = 'succeeded' AND payout_status_evidence ->> 'status' = 'reversed'
            AND reversal_commercial_adjustment_id IS NOT DISTINCT FROM latest_adjustment), 0),
        coalesce(bool_or(payout_status_conflict), false),
        coalesce(sum(amount_minor) FILTER (WHERE status IN ('pending', 'adjusted', 'claimed', 'sent')), 0),
        coalesce(sum(amount_minor) FILTER (WHERE status = 'failed'
            AND failed_commercial_adjustment_id IS NOT DISTINCT FROM latest_adjustment), 0),
        count(*) FILTER (WHERE status IN ('pending', 'adjusted', 'claimed', 'sent')),
        count(*) FILTER (WHERE status IN ('pending', 'adjusted', 'claimed'))
    INTO paid, reversed_historical, reversed_current, review_conflict, scheduled, failed_current, scheduled_count, unsent_count
    FROM bnpl.merchant_settlement_installments
    WHERE plan_id = settlement_plan_id;

    SELECT coalesce(sum(recovery_delta_amount_minor), 0),
        coalesce(sum(recovery_delta_amount_minor) FILTER (WHERE state = 'pending'), 0),
        coalesce(sum(recovery_delta_amount_minor) FILTER (WHERE dispatch_authorized_at IS NOT NULL AND state <> 'failed'), 0),
        coalesce(sum(recovery_delta_amount_minor) FILTER (WHERE state = 'succeeded'), 0)
    INTO recovery_authorized, pending_recoveries, dispatched_exposure, recovered
    FROM bnpl.merchant_settlement_adjustments WHERE plan_id = settlement_plan_id;

    commercially_canceled := plan_status = 'canceled' OR commission_status = 'canceled';
    revised_net := coalesce(revised_net, plan_net);
    manual_payable := coalesce(manual_payable, 0);

    IF (commercially_canceled AND (
            commission_status <> 'canceled' OR contract_status NOT IN ('canceling', 'canceled') OR unsent_count <> 0
            OR plan_recoverable <> paid OR recovery_authorized > paid + reversed_historical
        ))
        OR (NOT commercially_canceled AND (
            scheduled + failed_current + manual_payable <> greatest(revised_net - paid - reversed_current, 0)
            OR plan_recoverable <> greatest(paid - revised_net, 0)
            OR (reversed_historical = 0 AND NOT review_conflict AND recovery_authorized <> plan_recoverable)
            OR pending_recoveries > greatest(plan_recoverable - dispatched_exposure, 0)
            OR (review_conflict AND pending_recoveries <> 0)
            OR (manual_payable > 0 AND reversed_historical = 0 AND NOT EXISTS (
                SELECT 1 FROM bnpl.merchant_settlement_installments
                WHERE plan_id = settlement_plan_id AND status = 'failed'
            ))
        ))
        OR (plan_status = 'completed' AND scheduled_count <> 0)
        OR (newly_completed AND NOT commercially_canceled AND revised_net + recovered > paid)
        OR (plan_status = 'completed' AND NOT commercially_canceled AND reversed_historical = 0 AND failed_current + manual_payable <> 0)
    THEN
        RAISE EXCEPTION '%', 'settlement financial position does not match its durable disposition'
            USING ERRCODE = '23514', CONSTRAINT = 'verify_merchant_settlement_installment_totals';
    END IF;

    IF TG_TABLE_NAME = 'merchant_settlement_installments' AND TG_OP = 'UPDATE' THEN
        IF NEW.amount_minor IS DISTINCT FROM OLD.amount_minor AND (latest_adjustment IS NULL OR commercially_canceled) THEN
            RAISE EXCEPTION '%', 'changing a scheduled amount requires matching refund evidence on an open plan'
                USING ERRCODE = '23514', CONSTRAINT = 'verify_merchant_settlement_installment_totals';
        END IF;
    END IF;

    RETURN NULL;
END;
$body$;

DROP TRIGGER IF EXISTS verify_merchant_settlement_installment_totals ON merchant_settlement_installments;
CREATE CONSTRAINT TRIGGER verify_merchant_settlement_installment_totals
AFTER INSERT OR UPDATE ON merchant_settlement_installments
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION bnpl.verify_merchant_settlement_installment_totals();

DROP TRIGGER IF EXISTS verify_merchant_settlement_plan_position ON merchant_settlement_plans;
CREATE CONSTRAINT TRIGGER verify_merchant_settlement_plan_position
AFTER UPDATE ON merchant_settlement_plans
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION bnpl.verify_merchant_settlement_installment_totals();

DROP TRIGGER IF EXISTS verify_merchant_commission_cancel_position ON merchant_commissions;
CREATE CONSTRAINT TRIGGER verify_merchant_commission_cancel_position
AFTER UPDATE ON merchant_commissions
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION bnpl.verify_merchant_settlement_installment_totals();

DROP TRIGGER IF EXISTS verify_merchant_adjustment_position ON merchant_settlement_adjustments;
CREATE CONSTRAINT TRIGGER verify_merchant_adjustment_position
AFTER INSERT ON merchant_settlement_adjustments
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION bnpl.verify_merchant_settlement_installment_totals();

-- -----------------------------------------------------------------------------
-- Repayment Reminders (per-installment SMS request audit + semantic dedupe)
-- -----------------------------------------------------------------------------
-- Aggregation is forbidden: each eligible installment/event gets its own row.
-- Deduplication is enforced by notification_idempotency_key (semantic business
-- identity), not by a customer-day quota. Phone numbers are never stored here;
-- Notification Service resolves recipients from external_customer_id.
CREATE TABLE IF NOT EXISTS repayment_reminders (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    customer_id uuid NOT NULL REFERENCES customer_profiles (id),
    -- External Customer Reference / Identity identifier for Notification Service.
    external_customer_id uuid NOT NULL,
    -- Calendar date in the business timezone (date-only).
    business_date date NOT NULL,
    reminder_type text NOT NULL,
    policy_version text NOT NULL,
    template_id text NOT NULL,
    -- Unique Short Link issued with this Reminder (one link per Reminder row).
    short_link_id uuid NOT NULL REFERENCES short_links (id),
    -- Compact public short-link URL for SMS display (scheme omitted, e.g. dpay.ir/aB72xQ).
    payment_url text NOT NULL,
    -- Exactly one installment per notification (no aggregation).
    installment_ids uuid[] NOT NULL,
    notification_idempotency_key text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT repayment_reminders_idempotency_key_unique UNIQUE (notification_idempotency_key),
    CONSTRAINT repayment_reminders_reminder_type_check CHECK (
        reminder_type IN ('pre_due', 'due_today', 'grace_period', 'grace_final_day', 'collections_default')
    ),
    CONSTRAINT repayment_reminders_installment_ids_exactly_one CHECK (cardinality(installment_ids) = 1)
);

COMMENT ON TABLE repayment_reminders IS 'Durable per-installment repayment reminder requests; semantic uniqueness via notification_idempotency_key.';

COMMENT ON COLUMN repayment_reminders.external_customer_id IS 'Customer Reference Service id used by Notification Service to resolve the recipient phone.';

COMMENT ON COLUMN repayment_reminders.short_link_id IS 'FK to the unique Short Link generated atomically with this Reminder and Outbox event.';

COMMENT ON COLUMN repayment_reminders.notification_idempotency_key IS 'Stable semantic Notification Service idempotency key (repayment:<installment_id>:<type>:<date> or default:<episode_id>:<installment_id>).';

COMMENT ON COLUMN repayment_reminders.installment_ids IS 'Exactly one installment id; aggregation of multiple installments into one SMS is forbidden.';

CREATE INDEX IF NOT EXISTS repayment_reminders_business_date_idx ON repayment_reminders (business_date DESC);

CREATE INDEX IF NOT EXISTS repayment_reminders_external_customer_idx ON repayment_reminders (
    external_customer_id, business_date DESC
);

CREATE INDEX IF NOT EXISTS repayment_reminders_short_link_id_idx ON repayment_reminders (short_link_id);

-- -----------------------------------------------------------------------------
-- Collections: default episodes, customer restrictions, legal cases
-- -----------------------------------------------------------------------------
-- The general-purpose decisions table is intentionally unchanged. Specialized
-- Collections records reference Decision IDs via foreign keys.
CREATE TABLE IF NOT EXISTS default_episodes (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    customer_id uuid NOT NULL REFERENCES customer_profiles (id),
    credit_owner_id uuid NOT NULL REFERENCES credit_owners (id),
    status text NOT NULL,
    opening_decision_id uuid NOT NULL REFERENCES decisions (id),
    closing_decision_id uuid REFERENCES decisions (id),
    started_at timestamptz NOT NULL,
    recovered_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT default_episodes_status_check CHECK (status IN ('active', 'recovered')),
    CONSTRAINT default_episodes_recovered_consistency_check CHECK (
        (status = 'active' AND recovered_at IS NULL AND closing_decision_id IS NULL)
        OR (status = 'recovered' AND recovered_at IS NOT NULL AND closing_decision_id IS NOT NULL)
    ),
    CONSTRAINT uq_default_episodes_id_customer UNIQUE (id, customer_id),
    CONSTRAINT fk_default_episode_customer_owner FOREIGN KEY (
        customer_id, credit_owner_id
    ) REFERENCES customer_profiles (id, credit_owner_id)
);

CREATE OR REPLACE FUNCTION bnpl.set_default_episode_owner() RETURNS trigger
LANGUAGE plpgsql SET search_path = bnpl, pg_temp AS $default_owner$
DECLARE owner_id uuid;
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF OLD.customer_id IS DISTINCT FROM NEW.customer_id OR OLD.credit_owner_id IS DISTINCT FROM NEW.credit_owner_id THEN
            RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'default_episode_owner_immutable', MESSAGE = 'Default episode account and national-code owner are immutable';
        END IF;
        RETURN NEW;
    END IF;
    SELECT credit_owner_id INTO STRICT owner_id FROM customer_profiles WHERE id = NEW.customer_id;
    IF NEW.credit_owner_id IS NOT NULL AND NEW.credit_owner_id <> owner_id THEN
        RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'default_episode_owner_mismatch', MESSAGE = 'Default episode customer does not own legal person';
    END IF;
    NEW.credit_owner_id := owner_id;
    RETURN NEW;
END
$default_owner$;
CREATE TRIGGER default_episodes_owner
BEFORE INSERT OR UPDATE ON default_episodes FOR EACH ROW
EXECUTE FUNCTION bnpl.set_default_episode_owner();

COMMENT ON TABLE default_episodes IS 'One continuous customer default period; recovered episodes are retained forever.';

CREATE UNIQUE INDEX IF NOT EXISTS default_episodes_one_active_per_customer_idx ON default_episodes (customer_id)
WHERE
status = 'active';

CREATE INDEX IF NOT EXISTS default_episodes_customer_started_idx ON default_episodes (customer_id, started_at DESC);

CREATE TABLE IF NOT EXISTS default_episode_triggers (
    episode_id uuid NOT NULL REFERENCES default_episodes (id) ON DELETE RESTRICT,
    installment_id uuid NOT NULL REFERENCES installments (id) ON DELETE RESTRICT,
    customer_id uuid NOT NULL,
    due_at timestamptz NOT NULL,
    grace_period_days integer NOT NULL,
    overdue_eligible_at timestamptz NOT NULL,
    default_eligible_at timestamptz NOT NULL,
    collections_policy_id text NOT NULL,
    collections_policy_version text NOT NULL,
    default_after_days integer NOT NULL,
    detected_at timestamptz NOT NULL,
    PRIMARY KEY (episode_id, installment_id),
    CONSTRAINT default_episode_triggers_grace_nonnegative CHECK (grace_period_days >= 0),
    CONSTRAINT default_episode_triggers_default_after_nonnegative CHECK (default_after_days >= 0),
    CONSTRAINT fk_default_trigger_episode_customer FOREIGN KEY (episode_id, customer_id) REFERENCES default_episodes (
        id, customer_id
    ),
    CONSTRAINT fk_default_trigger_installment_customer FOREIGN KEY (
        installment_id, customer_id
    ) REFERENCES installments (id, customer_id),
    CONSTRAINT default_episode_triggers_collections_policy CHECK (
        char_length(collections_policy_id) BETWEEN 1 AND 128
        AND char_length(collections_policy_version) BETWEEN 1 AND 64
    )
);

CREATE OR REPLACE FUNCTION bnpl.set_default_trigger_customer() RETURNS trigger
LANGUAGE plpgsql SET search_path = bnpl, pg_temp AS $default_trigger_customer$
BEGIN
    SELECT customer_id INTO STRICT NEW.customer_id FROM default_episodes WHERE id = NEW.episode_id;
    RETURN NEW;
END
$default_trigger_customer$;
CREATE TRIGGER default_episode_triggers_owner
BEFORE INSERT ON default_episode_triggers FOR EACH ROW
EXECUTE FUNCTION bnpl.set_default_trigger_customer();

-- Each installment records default-entry evidence at most once across episodes.
CREATE UNIQUE INDEX IF NOT EXISTS uq_default_episode_triggers_installment
ON default_episode_triggers (installment_id);

COMMENT ON TABLE default_episode_triggers IS 'Immutable per-installment default evidence; multiple installments may join one active episode.';

CREATE TABLE IF NOT EXISTS customer_restrictions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    customer_id uuid NOT NULL REFERENCES customer_profiles (id),
    credit_owner_id uuid NOT NULL REFERENCES credit_owners (id),
    restriction_type text NOT NULL,
    reason text NOT NULL,
    status text NOT NULL,
    default_episode_id uuid REFERENCES default_episodes (id) ON DELETE RESTRICT,
    opening_decision_id uuid NOT NULL REFERENCES decisions (id),
    releasing_decision_id uuid REFERENCES decisions (id),
    applied_at timestamptz NOT NULL,
    released_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT customer_restrictions_type_check CHECK (restriction_type IN ('new_credit_usage')),
    CONSTRAINT customer_restrictions_reason_check CHECK (reason ~ '^[a-z][a-z0-9_]{0,63}$'),
    CONSTRAINT customer_restrictions_status_check CHECK (status IN ('active', 'released')),
    CONSTRAINT customer_restrictions_released_consistency_check CHECK (
        (status = 'active' AND released_at IS NULL AND releasing_decision_id IS NULL)
        OR (status = 'released' AND released_at IS NOT NULL AND releasing_decision_id IS NOT NULL)
    ),
    CONSTRAINT fk_restriction_customer_owner FOREIGN KEY (customer_id, credit_owner_id) REFERENCES customer_profiles (
        id, credit_owner_id
    ),
    CONSTRAINT fk_restriction_episode_customer FOREIGN KEY (
        default_episode_id, customer_id
    ) REFERENCES default_episodes (id, customer_id)
);

CREATE OR REPLACE FUNCTION bnpl.set_customer_restriction_owner() RETURNS trigger
LANGUAGE plpgsql SET search_path = bnpl, pg_temp AS $restriction_owner$
DECLARE owner_id uuid;
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF OLD.customer_id IS DISTINCT FROM NEW.customer_id OR OLD.credit_owner_id IS DISTINCT FROM NEW.credit_owner_id
           OR OLD.default_episode_id IS DISTINCT FROM NEW.default_episode_id THEN
            RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'restriction_provenance_immutable', MESSAGE = 'Restriction origin and legal owner are immutable';
        END IF;
        RETURN NEW;
    END IF;
    SELECT credit_owner_id INTO STRICT owner_id FROM customer_profiles WHERE id = NEW.customer_id;
    IF NEW.credit_owner_id IS NOT NULL AND NEW.credit_owner_id <> owner_id THEN
        RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'restriction_owner_mismatch', MESSAGE = 'Restriction legal owner mismatch';
    END IF;
    NEW.credit_owner_id := owner_id;
    RETURN NEW;
END
$restriction_owner$;
CREATE TRIGGER customer_restrictions_owner
BEFORE INSERT OR UPDATE ON customer_restrictions FOR EACH ROW
EXECUTE FUNCTION bnpl.set_customer_restriction_owner();

CREATE INDEX IF NOT EXISTS idx_customer_restrictions_owner_active ON customer_restrictions (credit_owner_id, applied_at)
WHERE status = 'active';

COMMENT ON TABLE customer_restrictions IS 'Durable customer capability restrictions; released rows are never deleted.';

CREATE UNIQUE INDEX IF NOT EXISTS customer_restrictions_one_active_reason_idx ON customer_restrictions (
    customer_id, restriction_type, reason
)
WHERE
status = 'active';

CREATE INDEX IF NOT EXISTS customer_restrictions_customer_active_idx ON customer_restrictions (customer_id)
WHERE
status = 'active';

CREATE TABLE IF NOT EXISTS collections_cases (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    customer_id uuid NOT NULL REFERENCES customer_profiles (id),
    default_episode_id uuid NOT NULL REFERENCES default_episodes (id) ON DELETE RESTRICT,
    opening_decision_id uuid NOT NULL REFERENCES decisions (id),
    status text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    resolved_at timestamptz,
    CONSTRAINT collections_cases_status_check CHECK (
        status IN ('pending_human_review', 'under_legal_review', 'legal_action_started', 'resolved')
    ),
    CONSTRAINT collections_cases_episode_unique UNIQUE (default_episode_id),
    CONSTRAINT fk_collections_case_episode_customer FOREIGN KEY (
        default_episode_id, customer_id
    ) REFERENCES default_episodes (id, customer_id)
);

COMMENT ON TABLE collections_cases IS 'Human/legal collections workflow for one default episode; independent of credit restriction recovery.';

CREATE INDEX IF NOT EXISTS collections_cases_customer_created_idx ON collections_cases (customer_id, created_at DESC);

CREATE TABLE IF NOT EXISTS collections_case_events (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    case_id uuid NOT NULL REFERENCES collections_cases (id) ON DELETE RESTRICT,
    event_type text NOT NULL,
    decision_id uuid REFERENCES decisions (id),
    payload jsonb,
    occurred_at timestamptz NOT NULL,
    actor_type text NOT NULL,
    actor_id uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT collections_case_events_event_type_check CHECK (
        event_type IN ('case_opened', 'customer_recovered', 'status_changed', 'payment_uncertainty_noted')
    )
);

COMMENT ON TABLE collections_case_events IS 'Append-only collections case history; never deleted.';

CREATE INDEX IF NOT EXISTS collections_case_events_case_occurred_idx ON collections_case_events (
    case_id, occurred_at ASC, id ASC
);

-- -----------------------------------------------------------------------------
-- FINANCIAL INTEGRITY: canonical initial definitions (pre-release)
-- Guards run on every newly initialized database, not via a later migration.
-- -----------------------------------------------------------------------------
CREATE FUNCTION bnpl.guard_installment_charge()
RETURNS TRIGGER
LANGUAGE plpgsql
SET search_path = pg_catalog, bnpl
AS $body$
DECLARE
    parent bnpl.installments%ROWTYPE;
    frozen boolean;
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION
            USING ERRCODE = 'BN004', CONSTRAINT = 'installment_financial_component_immutable', MESSAGE = 'Financial charge history cannot be deleted';
    END IF;
    IF TG_OP = 'UPDATE' AND NEW.installment_id IS DISTINCT FROM OLD.installment_id THEN
        RAISE EXCEPTION
            USING ERRCODE = 'BN004', CONSTRAINT = 'installment_financial_component_immutable', MESSAGE = 'Charge ownership is immutable';
    END IF;
    -- NOWAIT avoids the child-row -> parent-row deadlock of arbitrary UPDATE SQL.
    BEGIN
        SELECT
            *
        INTO
            parent
        FROM
            bnpl.installments
        WHERE
            id = NEW.installment_id
        FOR UPDATE
            NOWAIT;
    EXCEPTION
        WHEN lock_not_available THEN
            RAISE EXCEPTION USING ERRCODE = 'BN003', CONSTRAINT = 'installment_payment_in_progress', MESSAGE = 'Installment financial operation is in progress';
    END;
    IF parent.status = 'paid' THEN
        -- Only an exact no-op is permitted; even metadata is frozen after settlement.
        IF TG_OP = 'INSERT' OR NEW IS DISTINCT FROM OLD THEN
            RAISE EXCEPTION USING ERRCODE = 'BN001', CONSTRAINT = 'installment_already_paid', MESSAGE = 'Settled installment is immutable';
            END IF;
            RETURN NEW;
        END IF;
        SELECT
            EXISTS (
                SELECT
                    1
                FROM
                    bnpl.payment_attempts p
                WHERE
                    p.installment_id = NEW.installment_id
                    AND (p.state IN ('created', 'submitted', 'reconciliation_required', 'manual_review_required', 'succeeded')
                        OR (p.state IN ('failed', 'canceled', 'expired')
                            AND NOT p.financial_outcome_resolved)))
        INTO
            frozen;
            UPDATE
                bnpl.installments
            SET
                financial_revision = financial_revision + 1
            WHERE
                id = NEW.installment_id;
                IF frozen THEN
                    IF TG_OP = 'UPDATE' AND OLD.payer_type <> 'customer' AND OLD.charge_status = 'offered' AND NEW.charge_status = 'applied' AND (to_jsonb (NEW) - ARRAY['charge_status', 'updated_at']) = (to_jsonb (OLD) - ARRAY['charge_status', 'updated_at']) THEN
                        RETURN NEW;
                        END IF;
                        IF TG_OP = 'UPDATE' AND (to_jsonb (NEW) - ARRAY['charge_status', 'paid_at', 'updated_at']) = (to_jsonb (OLD) - ARRAY['charge_status', 'paid_at', 'updated_at']) AND OLD.charge_status IN ('offered', 'applied') AND ((OLD.charge_type IN ('discount', 'waiver') AND NEW.charge_status = 'waived' AND NEW.paid_at IS NULL) OR (OLD.charge_type NOT IN ('discount', 'waiver') AND NEW.charge_status = 'paid' AND NEW.paid_at IS NOT NULL)) AND OLD.payer_type = 'customer' AND EXISTS (
        SELECT
            1
        FROM
            bnpl.payment_attempts p
            JOIN bnpl.payment_attempt_items x ON x.payment_attempt_id = p.id
        WHERE
            p.installment_id = parent.id AND (p.state IN ('created', 'submitted', 'reconciliation_required', 'manual_review_required', 'succeeded') OR (p.financial_accounting_receipt_id IS NOT NULL AND NOT p.financial_outcome_resolved)) AND x.item_type = 'charge' AND x.source_id = OLD.id AND x.amount_minor = OLD.amount_minor AND x.effect = CASE WHEN OLD.charge_type IN ('discount', 'waiver') THEN
                'credit'
            ELSE
                'debit'
            END) THEN
    RETURN NEW;
    -- deferred guard requires complete successful settlement at commit
                            END IF;
                            IF TG_OP = 'UPDATE' AND NEW IS NOT DISTINCT FROM OLD THEN
                                RETURN NEW;
                                END IF;
                                RAISE EXCEPTION USING ERRCODE = 'BN003', CONSTRAINT = 'installment_payment_in_progress', MESSAGE = 'Payment snapshot freezes financial components';
                    END IF;
                    RETURN NEW;
END
$body$;

CREATE FUNCTION bnpl.guard_installment_settlement()
RETURNS TRIGGER
LANGUAGE plpgsql
SET search_path = pg_catalog, bnpl
AS $body$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION
            USING ERRCODE = 'BN004', CONSTRAINT = 'installment_financial_component_immutable', MESSAGE = 'Installment history cannot be deleted';
    END IF;
    IF OLD.status = 'paid' AND NEW IS DISTINCT FROM OLD THEN
        RAISE EXCEPTION
            USING ERRCODE = 'BN001', CONSTRAINT = 'installment_already_paid', MESSAGE = 'Paid installment is terminal and immutable';
    END IF;
    IF (NEW.id,
        NEW.merchant_profile_id,
        NEW.merchant_outlet_id,
        NEW.principal_amount_minor,
        NEW.upfront_amount_minor,
        NEW.currency,
        NEW.contract_id,
        NEW.customer_id,
        NEW.decision_id,
        NEW.installment_order,
        NEW.total_amount_minor,
        NEW.base_fee_amount_minor,
        NEW.due_at,
        NEW.grace_period_days) IS DISTINCT FROM (OLD.id,
    OLD.merchant_profile_id,
    OLD.merchant_outlet_id,
    OLD.principal_amount_minor,
    OLD.upfront_amount_minor,
    OLD.currency,
    OLD.contract_id,
    OLD.customer_id,
    OLD.decision_id,
    OLD.installment_order,
    OLD.total_amount_minor,
    OLD.base_fee_amount_minor,
    OLD.due_at,
    OLD.grace_period_days) AND EXISTS (
SELECT
    1
FROM
    bnpl.payment_attempts p
WHERE
    p.installment_id = OLD.id AND (p.state IN ('created', 'submitted', 'reconciliation_required', 'manual_review_required', 'succeeded') OR ((p.state IN ('failed', 'canceled', 'expired') AND NOT p.financial_outcome_resolved) AND NOT ((p.state = 'canceled' AND p.purpose = 'installment_repayment' AND p.failure_code = 'session_creation_retry_exhausted' AND p.submitted_at IS NULL AND (p.payment_url IS NULL OR btrim(p.payment_url) = '')) OR (p.state = 'expired' AND p.purpose = 'installment_repayment' AND p.submitted_at IS NULL AND (p.payment_url IS NULL OR btrim(p.payment_url) = '') AND (p.financial_payment_session_id IS NULL OR btrim(p.financial_payment_session_id) = '')))))) THEN
        RAISE EXCEPTION
            USING ERRCODE = 'BN003', CONSTRAINT = 'installment_payment_in_progress', MESSAGE = 'Payment snapshot freezes installment economics';
    END IF;
    IF TG_OP = 'UPDATE' AND NEW.status IS DISTINCT FROM OLD.status AND NEW.status NOT IN ('scheduled', 'due', 'overdue', 'paid') AND EXISTS (
        SELECT
            1
        FROM
            bnpl.payment_attempts p
        WHERE
            p.installment_id = OLD.id AND (p.state IN ('created', 'submitted', 'reconciliation_required', 'manual_review_required', 'succeeded') OR ((p.state IN ('failed', 'canceled', 'expired') AND NOT p.financial_outcome_resolved) AND NOT ((p.state = 'canceled' AND p.purpose = 'installment_repayment' AND p.failure_code = 'session_creation_retry_exhausted' AND p.submitted_at IS NULL AND (p.payment_url IS NULL OR btrim(p.payment_url) = '')) OR (p.state = 'expired' AND p.purpose = 'installment_repayment' AND p.submitted_at IS NULL AND (p.payment_url IS NULL OR btrim(p.payment_url) = '') AND (p.financial_payment_session_id IS NULL OR btrim(p.financial_payment_session_id) = '')))))) THEN
        RAISE EXCEPTION
            USING ERRCODE = 'BN003', CONSTRAINT = 'installment_payment_in_progress', MESSAGE = 'Unresolved payment prevents extinguishing its installment';
    END IF;
    IF NEW.status = 'paid' AND EXISTS (
        SELECT
            1
        FROM
            bnpl.installment_charges c
        WHERE
            c.installment_id = NEW.id AND c.payer_type = 'customer' AND c.charge_status IN ('offered', 'applied')) THEN
        RAISE EXCEPTION
            USING ERRCODE = 'BN002', CONSTRAINT = 'installment_has_unsettled_charges', MESSAGE = 'Customer components must be finalized before installment settlement';
    END IF;
    IF NEW.status = 'paid' AND NOT EXISTS (
        SELECT
            1
        FROM
            bnpl.payment_attempts p
            JOIN bnpl.payment_attempt_items x ON x.payment_attempt_id = p.id
        WHERE
            p.installment_id = NEW.id AND p.amount_minor = NEW.paid_amount_minor AND p.currency = NEW.currency AND p.contract_id IS NOT DISTINCT FROM NEW.contract_id AND (p.state IN ('created', 'submitted', 'reconciliation_required', 'manual_review_required', 'succeeded') OR (p.financial_accounting_receipt_id IS NOT NULL AND NOT p.financial_outcome_resolved)) AND x.item_type = 'principal' AND x.source_id = NEW.id AND x.amount_minor = NEW.principal_amount_minor AND x.effect = 'debit')
        AND NOT EXISTS (
        SELECT
            1
        FROM
            bnpl.repayment_batch_settlement_allocations a
            JOIN bnpl.repayment_batch_settlements s ON s.id = a.settlement_id
        WHERE
            a.installment_id = NEW.id AND a.amount_minor = NEW.paid_amount_minor AND a.currency = NEW.currency AND s.currency = NEW.currency) THEN
        RAISE EXCEPTION
            USING ERRCODE = 'BN002', CONSTRAINT = 'installment_has_unsettled_charges', MESSAGE = 'Full installment cash must match its immutable payment snapshot';
    END IF;
    RETURN NEW;
END
$body$;

CREATE FUNCTION bnpl.guard_payment_attempt_freeze()
RETURNS TRIGGER
LANGUAGE plpgsql
SET search_path = pg_catalog, bnpl
AS $body$
DECLARE
    parent bnpl.installments%ROWTYPE;
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION
            USING ERRCODE = 'BN004', CONSTRAINT = 'installment_financial_component_immutable', MESSAGE = 'Payment history cannot be deleted';
    END IF;
    IF TG_OP = 'UPDATE' AND (NEW.id,
        NEW.idempotency_key,
        NEW.request_fingerprint,
        NEW.retry_of_attempt_id,
        NEW.created_at,
        NEW.installment_id,
        NEW.contract_id,
        NEW.amount_minor,
        NEW.currency,
        NEW.purpose,
        NEW.snapshot_xid) IS DISTINCT FROM (OLD.id,
    OLD.idempotency_key,
    OLD.request_fingerprint,
    OLD.retry_of_attempt_id,
    OLD.created_at,
    OLD.installment_id,
    OLD.contract_id,
    OLD.amount_minor,
    OLD.currency,
    OLD.purpose,
    OLD.snapshot_xid) THEN
        RAISE EXCEPTION
            USING ERRCODE = 'BN004', CONSTRAINT = 'installment_financial_component_immutable', MESSAGE = 'Payment economic identity is immutable';
    END IF;
    BEGIN
        SELECT
            *
        INTO
            parent
        FROM
            bnpl.installments
        WHERE
            id = NEW.installment_id
        FOR UPDATE
            NOWAIT;
    EXCEPTION
        WHEN lock_not_available THEN
            RAISE EXCEPTION USING ERRCODE = 'BN003', CONSTRAINT = 'installment_payment_in_progress', MESSAGE = 'Installment financial operation is in progress';
    END;
    IF TG_OP = 'INSERT' AND NEW.financial_session_create_request IS NOT NULL THEN
        RAISE EXCEPTION USING ERRCODE = 'BN004', CONSTRAINT = 'checkout_create_request_immutable', MESSAGE = 'Checkout command must be bound by the first dispatch reservation';
    END IF;
    IF TG_OP = 'UPDATE' AND OLD.financial_session_create_request IS NOT NULL
        AND NEW.financial_session_create_request IS DISTINCT FROM OLD.financial_session_create_request THEN
        RAISE EXCEPTION USING ERRCODE = 'BN004', CONSTRAINT = 'checkout_create_request_immutable', MESSAGE = 'Reserved checkout command cannot change';
    END IF;
    IF TG_OP = 'UPDATE' AND OLD.financial_session_create_request IS NULL AND NEW.financial_session_create_request IS NOT NULL THEN
        IF OLD.purpose <> 'checkout_first_installment'
            OR OLD.financial_session_create_attempt_count <> 0 OR NEW.financial_session_create_attempt_count <> 1
            OR NEW.financial_session_create_lease_token IS NULL OR NEW.financial_session_create_lease_until IS NULL
            OR NEW.financial_session_create_request ->> 'SourceType' IS DISTINCT FROM 'bnpl_contract'
            OR NEW.financial_session_create_request ->> 'SourceID' IS DISTINCT FROM OLD.contract_id::text
            OR NEW.financial_session_create_request ->> 'SourceVersion' IS DISTINCT FROM '1'
            OR NEW.financial_session_create_request ->> 'IdempotencyKey' IS DISTINCT FROM OLD.idempotency_key
            OR NEW.financial_session_create_request ->> 'AmountMinor' IS DISTINCT FROM OLD.amount_minor::text
            OR NEW.financial_session_create_request ->> 'Currency' IS DISTINCT FROM OLD.currency
            OR OLD.financial_collection_obligation_id IS NULL
            OR NEW.financial_session_create_request ->> 'CollectionObligationID' IS DISTINCT FROM OLD.financial_collection_obligation_id
            OR NEW.financial_session_create_request ->> 'ProviderCodeFrozen' IS DISTINCT FROM 'true'
            OR NEW.financial_session_create_request ->> 'ProviderCode' IS NULL
            OR NEW.financial_session_create_request ->> 'SuccessReturnURL' IS DISTINCT FROM btrim(OLD.success_return_url)
            OR NEW.financial_session_create_request ->> 'FailureReturnURL' IS DISTINCT FROM btrim(OLD.failure_return_url)
            OR NEW.financial_session_create_request ->> 'CancelReturnURL' IS DISTINCT FROM btrim(OLD.cancel_return_url)
            OR NEW.financial_session_create_request ->> 'PayerType' IS DISTINCT FROM 'customer'
            OR NOT EXISTS (
                SELECT 1 FROM bnpl.customer_profiles c WHERE c.id = parent.customer_id
                    AND c.external_customer_id::text = NEW.financial_session_create_request ->> 'PayerID'
            )
            OR NOT EXISTS (
                SELECT 1 FROM bnpl.contracts c WHERE c.id = OLD.contract_id
                    AND c.expires_at = (NEW.financial_session_create_request ->> 'ExpiresAt')::timestamptz
            )
            OR COALESCE(NEW.financial_session_create_request ->> 'PayeeType', '') = ''
            OR COALESCE(NEW.financial_session_create_request ->> 'Description', '') = '' THEN
            RAISE EXCEPTION USING ERRCODE = 'BN004', CONSTRAINT = 'checkout_create_request_immutable', MESSAGE = 'Reserved checkout request does not match the first immutable debt command';
        END IF;
    END IF;
    IF TG_OP = 'INSERT' AND NEW.retry_of_attempt_id IS NOT NULL AND NOT EXISTS (
        SELECT 1
        FROM bnpl.payment_attempts previous
        WHERE previous.id = NEW.retry_of_attempt_id
            AND previous.contract_id = NEW.contract_id
            AND previous.installment_id = NEW.installment_id
            AND previous.purpose = NEW.purpose
            AND previous.financial_paid_at IS NULL
            AND previous.financial_positive_observed_at IS NULL
            AND previous.applied_at IS NULL
            AND (
                (NEW.replacement_sep_admission_command_id IS NULL AND previous.closed_by_sep_admission_command_id IS NULL
                    AND previous.state IN ('failed', 'canceled') AND previous.financial_outcome_resolved)
                OR (
                    NEW.replacement_sep_admission_command_id IS NOT NULL
                    AND previous.closed_by_sep_admission_command_id = NEW.replacement_sep_admission_command_id
                    AND previous.amount_minor = NEW.amount_minor
                    AND previous.currency = NEW.currency
                    AND previous.state <> 'succeeded'
                    AND EXISTS (
                        SELECT 1 FROM bnpl.financial_command_executions e
                        WHERE e.command_id = NEW.replacement_sep_admission_command_id
                            AND e.operation = 'checkout.sep_retry.admit'
                            AND e.status = 'succeeded'
                            AND e.conflict_evidence IS NULL
                            AND e.result ->> 'Status' = 'recorded_unconsumed'
                    )
                )
            )
    ) THEN
        RAISE EXCEPTION USING ERRCODE = 'BN003', CONSTRAINT = 'installment_payment_in_progress', MESSAGE = 'Retry predecessor is not resolved or exactly admitted';
    END IF;
    IF TG_OP = 'UPDATE' AND ((OLD.financial_payment_intent_id IS NOT NULL AND NEW.financial_payment_intent_id IS DISTINCT FROM OLD.financial_payment_intent_id) OR (OLD.financial_collection_obligation_id IS NOT NULL AND NEW.financial_collection_obligation_id IS DISTINCT FROM OLD.financial_collection_obligation_id) OR (OLD.state = 'succeeded' AND (NEW.financial_paid_at,
NEW.applied_at) IS DISTINCT FROM (OLD.financial_paid_at,
OLD.applied_at))) THEN
        RAISE EXCEPTION USING ERRCODE = 'BN004', CONSTRAINT = 'installment_financial_component_immutable', MESSAGE = 'Payment financial identity and effective application evidence are immutable';
        END IF;
        IF TG_OP = 'UPDATE' AND OLD.state = 'succeeded' AND NEW.state <> OLD.state THEN
            RAISE EXCEPTION USING ERRCODE = 'BN004', CONSTRAINT = 'installment_financial_component_immutable', MESSAGE = 'Successful payment history is terminal';
            END IF;
            IF TG_OP = 'INSERT' AND EXISTS (
                SELECT
                    1
                FROM
                    bnpl.payment_attempts p
                WHERE
                    p.installment_id = NEW.installment_id
                    AND (
                        p.state = 'succeeded'
                        OR p.financial_positive_observed_at IS NOT NULL
                        OR (NEW.replacement_sep_admission_command_id IS NOT NULL AND (p.financial_paid_at IS NOT NULL OR p.applied_at IS NOT NULL))
                        OR (
                            (p.state IN ('created', 'submitted', 'reconciliation_required', 'manual_review_required')
                                OR ((p.state IN ('failed', 'canceled', 'expired') AND NOT p.financial_outcome_resolved)
                                    AND NOT (
                                        (p.state = 'canceled' AND p.purpose = 'installment_repayment' AND p.failure_code = 'session_creation_retry_exhausted' AND p.submitted_at IS NULL AND (p.payment_url IS NULL OR btrim(p.payment_url) = ''))
                                        OR (p.state = 'expired' AND p.purpose = 'installment_repayment' AND p.submitted_at IS NULL AND (p.payment_url IS NULL OR btrim(p.payment_url) = '') AND (p.financial_payment_session_id IS NULL OR btrim(p.financial_payment_session_id) = ''))
                                    )
                                ))
                            AND NOT (
                                NEW.replacement_sep_admission_command_id IS NOT NULL
                                AND p.closed_by_sep_admission_command_id IS NOT NULL
                                AND p.purpose = 'checkout_first_installment'
                                AND p.contract_id = NEW.contract_id
                                AND p.amount_minor = NEW.amount_minor
                                AND p.currency = NEW.currency
                            )
                        )
                    )) THEN
                RAISE EXCEPTION USING ERRCODE = 'BN003', CONSTRAINT = 'installment_payment_in_progress', MESSAGE = 'Existing financial outcome must be resolved before another payment';
                END IF;
                IF TG_OP = 'INSERT' AND parent.status = 'paid' THEN
                    RAISE EXCEPTION USING ERRCODE = 'BN001', CONSTRAINT = 'installment_already_paid', MESSAGE = 'Cannot pay a settled installment again';
                    END IF;
                    IF TG_OP = 'INSERT' THEN
                        NEW.snapshot_xid := pg_current_xact_id ();
                        UPDATE
                            bnpl.installments
                        SET
                            financial_revision = financial_revision + 1
                        WHERE
                            id = NEW.installment_id;
                        END IF;
                        RETURN NEW;
END
$body$;

-- Preserve the exact financial admission that closes a predecessor for new
-- customer action. The existing installment freeze and successful-payment
-- guard remain independent; this receipt never proves bank resolution.
CREATE FUNCTION bnpl.guard_checkout_sep_retry_lineage()
RETURNS TRIGGER
LANGUAGE plpgsql
SET search_path = pg_catalog, bnpl
AS $body$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.financial_accounting_receipt_id IS NOT NULL OR NEW.financial_accounted_at IS NOT NULL OR NEW.financial_positive_observed_at IS NOT NULL THEN
            RAISE EXCEPTION
                USING ERRCODE = 'BN004', CONSTRAINT = 'checkout_accounting_receipt_immutable', MESSAGE = 'New payment cannot contain accounting evidence';
        END IF;
        IF NEW.closed_by_sep_admission_command_id IS NOT NULL THEN
            RAISE EXCEPTION
                USING ERRCODE = 'BN004', CONSTRAINT = 'checkout_sep_admission_immutable', MESSAGE = 'New payment cannot start as a superseded predecessor';
        END IF;
        IF NEW.replacement_sep_admission_command_id IS NOT NULL AND NOT EXISTS (
            SELECT 1
            FROM bnpl.payment_attempts p
            WHERE p.id = NEW.retry_of_attempt_id
                AND p.closed_by_sep_admission_command_id = NEW.replacement_sep_admission_command_id
                AND p.contract_id = NEW.contract_id
                AND p.installment_id = NEW.installment_id
                AND p.amount_minor = NEW.amount_minor
                AND p.currency = NEW.currency
                AND p.financial_collection_obligation_id = NEW.financial_collection_obligation_id
                AND NEW.state = 'created'
                AND NOT NEW.financial_outcome_resolved
                AND NEW.financial_payment_intent_id IS NULL
                AND NEW.financial_payment_attempt_id IS NULL
                AND NEW.financial_payment_session_id IS NULL
        ) THEN
            RAISE EXCEPTION
                USING ERRCODE = 'BN004', CONSTRAINT = 'checkout_sep_admission_immutable', MESSAGE = 'Replacement must reference the exact admitted predecessor';
        END IF;
        RETURN NEW;
    END IF;
    IF OLD.financial_positive_observed_at IS NOT NULL
        AND NEW.financial_positive_observed_at IS DISTINCT FROM OLD.financial_positive_observed_at THEN
        RAISE EXCEPTION
            USING ERRCODE = 'BN004', CONSTRAINT = 'checkout_accounting_receipt_immutable', MESSAGE = 'Positive financial observation cannot change';
    END IF;
    IF OLD.financial_accounting_receipt_id IS NOT NULL AND (
        NEW.financial_accounting_receipt_id IS DISTINCT FROM OLD.financial_accounting_receipt_id
        OR NEW.financial_accounted_at IS DISTINCT FROM OLD.financial_accounted_at
        OR NEW.financial_paid_at IS DISTINCT FROM OLD.financial_paid_at
        OR NEW.financial_payment_attempt_id IS DISTINCT FROM OLD.financial_payment_attempt_id
    ) THEN
        RAISE EXCEPTION
            USING ERRCODE = 'BN004', CONSTRAINT = 'checkout_accounting_receipt_immutable', MESSAGE = 'Primary accounting evidence cannot change';
    END IF;
    IF NEW.replacement_sep_admission_command_id IS DISTINCT FROM OLD.replacement_sep_admission_command_id
        OR (OLD.closed_by_sep_admission_command_id IS NOT NULL AND NEW.closed_by_sep_admission_command_id IS DISTINCT FROM OLD.closed_by_sep_admission_command_id) THEN
        RAISE EXCEPTION
            USING ERRCODE = 'BN004', CONSTRAINT = 'checkout_sep_admission_immutable', MESSAGE = 'SEP payment lineage cannot change';
    END IF;
    IF OLD.closed_by_sep_admission_command_id IS NOT NULL AND (
        NEW.financial_payment_attempt_id IS DISTINCT FROM OLD.financial_payment_attempt_id
        OR (OLD.financial_payment_session_id IS NOT NULL AND NEW.financial_payment_session_id IS DISTINCT FROM OLD.financial_payment_session_id)
        OR (OLD.payment_url IS NOT NULL AND NEW.payment_url IS DISTINCT FROM OLD.payment_url)
    ) THEN
        RAISE EXCEPTION
            USING ERRCODE = 'BN004', CONSTRAINT = 'checkout_sep_admission_immutable', MESSAGE = 'Admitted predecessor handles cannot change';
    END IF;
    IF OLD.closed_by_sep_admission_command_id IS NULL AND NEW.closed_by_sep_admission_command_id IS NOT NULL THEN
        IF OLD.purpose <> 'checkout_first_installment' OR OLD.financial_positive_observed_at IS NOT NULL OR OLD.financial_paid_at IS NOT NULL OR OLD.applied_at IS NOT NULL OR OLD.state = 'succeeded'
            OR NEW.state IS DISTINCT FROM OLD.state
            OR NEW.financial_outcome_resolved IS DISTINCT FROM OLD.financial_outcome_resolved
            OR NEW.financial_paid_at IS DISTINCT FROM OLD.financial_paid_at
            OR NEW.applied_at IS DISTINCT FROM OLD.applied_at
            OR NEW.financial_payment_intent_id IS DISTINCT FROM OLD.financial_payment_intent_id
            OR NEW.financial_payment_attempt_id IS DISTINCT FROM OLD.financial_payment_attempt_id
            OR NEW.financial_collection_obligation_id IS DISTINCT FROM OLD.financial_collection_obligation_id
            OR NEW.financial_payment_session_id IS DISTINCT FROM OLD.financial_payment_session_id
            OR NEW.payment_url IS DISTINCT FROM OLD.payment_url
            OR NOT EXISTS (
                SELECT 1
                FROM bnpl.financial_command_executions e
                JOIN bnpl.installments i ON i.id = OLD.installment_id
                WHERE e.command_id = NEW.closed_by_sep_admission_command_id
                    AND e.operation = 'checkout.sep_retry.admit'
                    AND e.status = 'succeeded'
                    AND e.conflict_evidence IS NULL
                    AND e.immutable_input ->> 'PredecessorID' = OLD.id::text
                    AND e.immutable_input ->> 'ContractID' = OLD.contract_id::text
                    AND e.immutable_input ->> 'InstallmentID' = OLD.installment_id::text
                    AND e.immutable_input ->> 'CustomerID' = i.customer_id::text
                    AND e.immutable_input ->> 'AmountMinor' = OLD.amount_minor::text
                    AND e.immutable_input ->> 'Currency' = OLD.currency
                    AND e.immutable_input ->> 'CollectionObligationID' = OLD.financial_collection_obligation_id
                    AND e.immutable_input ->> 'PreviousIntentID' = OLD.financial_payment_intent_id
                    AND e.immutable_input ->> 'PreviousAttemptID' = OLD.financial_payment_attempt_id
                    AND e.immutable_input -> 'Consent' ->> 'OperationID' = e.command_id::text
                    AND e.immutable_input -> 'Consent' ->> 'Confirmed' = 'true'
                    AND e.immutable_input -> 'Consent' ->> 'EvidenceSHA256' ~ '^[0-9a-f]{64}$'
                    AND (
                        (e.immutable_input -> 'Consent' ->> 'Mode' = 'never_dispatched' AND e.immutable_input -> 'Consent' ->> 'DisclosureVersion' = 'sep-never-dispatched-v1')
                        OR (e.immutable_input -> 'Consent' ->> 'Mode' = 'unresolved_after_window' AND e.immutable_input -> 'Consent' ->> 'DisclosureVersion' = 'sep-unknown-after-window-v1')
                    )
                    AND e.result ->> 'PreviousPaymentAttemptID' = OLD.financial_payment_attempt_id
                    AND e.result ->> 'Mode' = e.immutable_input -> 'Consent' ->> 'Mode'
                    AND e.result ->> 'Status' = 'recorded_unconsumed'
                    AND e.result ->> 'ID' ~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
                    AND e.result ->> 'ID' <> '00000000-0000-0000-0000-000000000000'
                    AND e.result ->> 'AcceptedAt' IS NOT NULL
                    AND e.result ->> 'ReplacementPaymentIntentID' IS NULL
                    AND e.result ->> 'ReplacementPaymentAttemptID' IS NULL
            ) THEN
            RAISE EXCEPTION
                USING ERRCODE = 'BN004', CONSTRAINT = 'checkout_sep_admission_immutable', MESSAGE = 'Only an exact authoritative SEP admission can close customer action';
        END IF;
    END IF;
    RETURN NEW;
END
$body$;

CREATE TRIGGER payment_attempt_sep_retry_lineage
BEFORE INSERT OR UPDATE ON bnpl.payment_attempts
FOR EACH ROW
EXECUTE FUNCTION bnpl.guard_checkout_sep_retry_lineage();

CREATE FUNCTION bnpl.guard_payment_items()
RETURNS TRIGGER
LANGUAGE plpgsql
SET search_path = pg_catalog, bnpl
AS $body$
DECLARE
    parent_id uuid;
    creator xid8;
BEGIN
    IF TG_OP <> 'INSERT' THEN
        RAISE EXCEPTION
            USING ERRCODE = 'BN004', CONSTRAINT = 'installment_financial_component_immutable', MESSAGE = 'Payment items are immutable history';
    END IF;
    SELECT
        installment_id,
        snapshot_xid
    INTO
        parent_id,
        creator
    FROM
        bnpl.payment_attempts
    WHERE
        id = NEW.payment_attempt_id;
    IF creator IS DISTINCT FROM pg_current_xact_id () THEN
        RAISE EXCEPTION
            USING ERRCODE = 'BN004', CONSTRAINT = 'installment_financial_component_immutable', MESSAGE = 'Payment snapshot can only be created with its attempt';
    END IF;
    BEGIN
        PERFORM
            1
        FROM
            bnpl.installments
        WHERE
            id = parent_id
        FOR UPDATE
            NOWAIT;
    EXCEPTION
        WHEN lock_not_available THEN
            RAISE EXCEPTION USING ERRCODE = 'BN003', CONSTRAINT = 'installment_payment_in_progress', MESSAGE = 'Installment financial operation is in progress';
    END;
    RETURN NEW;
END
$body$;

-- Deferred validation permits ordered item inserts, and checkout's successful
-- attempt bookkeeping after charge application, but never an incomplete commit.
CREATE FUNCTION bnpl.verify_payment_snapshot_commit()
RETURNS TRIGGER
LANGUAGE plpgsql
SET search_path = pg_catalog, bnpl
AS $body$
DECLARE
    pid uuid;
    p bnpl.payment_attempts%ROWTYPE;
    i bnpl.installments%ROWTYPE;
BEGIN
    IF TG_TABLE_NAME = 'installments' THEN
        IF NEW.status = 'paid' AND NOT EXISTS (
            SELECT
                1
            FROM
                bnpl.payment_attempts evidence
            WHERE
                evidence.installment_id = NEW.id AND evidence.state = 'succeeded' AND evidence.amount_minor = NEW.paid_amount_minor AND evidence.currency = NEW.currency)
            AND NOT EXISTS (
            SELECT
                1
            FROM
                bnpl.repayment_batch_settlement_allocations a
            WHERE
                a.installment_id = NEW.id AND a.amount_minor = NEW.paid_amount_minor AND a.currency = NEW.currency) THEN
            RAISE EXCEPTION
                USING ERRCODE = 'BN002', CONSTRAINT = 'installment_has_unsettled_charges', MESSAGE = 'Full installment settlement requires successful payment evidence at commit';
        END IF;
        RETURN NULL;
    END IF;
    IF TG_TABLE_NAME = 'payment_attempts' THEN
        pid := NEW.id;
    ELSIF TG_TABLE_NAME = 'payment_attempt_items' THEN
        pid := NEW.payment_attempt_id;
    ELSE
        IF OLD.charge_status IS NOT DISTINCT FROM NEW.charge_status OR NEW.charge_status NOT IN ('paid', 'waived') THEN
            RETURN NULL;
        END IF;
        IF NEW.payer_type <> 'customer' OR (NEW.charge_status = 'waived' AND NEW.charge_type NOT IN ('discount', 'waiver')) THEN
            RETURN NULL;
        END IF;
        IF NOT EXISTS (
            SELECT
                1
            FROM
                bnpl.installments
            WHERE
                id = NEW.installment_id
                AND status = 'paid') THEN
        RAISE EXCEPTION
            USING ERRCODE = 'BN002', CONSTRAINT = 'installment_has_unsettled_charges', MESSAGE = 'Customer settlement cannot commit separately from full installment settlement';
    END IF;
    IF NOT EXISTS (
        SELECT
            1
        FROM
            bnpl.payment_attempts a
        WHERE
            a.installment_id = NEW.installment_id
            AND (a.state IN ('created', 'submitted', 'reconciliation_required', 'manual_review_required', 'succeeded')
                OR (a.state IN ('failed', 'canceled', 'expired')
                    AND NOT a.financial_outcome_resolved))) THEN
    RETURN NULL;
END IF;
    IF NOT EXISTS (
        SELECT
            1
        FROM
            bnpl.installments
        WHERE
            id = NEW.installment_id
            AND status = 'paid')
    OR NOT EXISTS (
        SELECT
            1
        FROM
            bnpl.payment_attempts a
            JOIN bnpl.payment_attempt_items x ON x.payment_attempt_id = a.id
        WHERE
            a.installment_id = NEW.installment_id
            AND a.state = 'succeeded'
            AND x.item_type = 'charge'
            AND x.source_id = NEW.id
            AND x.amount_minor = NEW.amount_minor) THEN
    RAISE EXCEPTION
    USING ERRCODE = 'BN003', CONSTRAINT = 'installment_payment_in_progress', MESSAGE = 'Component settlement requires atomic successful installment application';
END IF;
    RETURN NULL;
END IF;
    SELECT
        *
    INTO
        p
    FROM
        bnpl.payment_attempts
    WHERE
        id = pid;
    SELECT
        *
    INTO
        i
    FROM
        bnpl.installments
    WHERE
        id = p.installment_id;
    IF p.id IS NULL THEN
        RETURN NULL;
    END IF;
    IF p.replacement_sep_admission_command_id IS NOT NULL AND EXISTS (
        (
            SELECT item_type, source_id, amount_minor, effect FROM bnpl.payment_attempt_items WHERE payment_attempt_id = p.id
            EXCEPT
            SELECT item_type, source_id, amount_minor, effect FROM bnpl.payment_attempt_items WHERE payment_attempt_id = p.retry_of_attempt_id
        )
        UNION ALL
        (
            SELECT item_type, source_id, amount_minor, effect FROM bnpl.payment_attempt_items WHERE payment_attempt_id = p.retry_of_attempt_id
            EXCEPT
            SELECT item_type, source_id, amount_minor, effect FROM bnpl.payment_attempt_items WHERE payment_attempt_id = p.id
        )
    ) THEN
        RAISE EXCEPTION
            USING ERRCODE = 'BN004', CONSTRAINT = 'checkout_sep_snapshot_immutable', MESSAGE = 'Replacement must preserve every predecessor payment item';
    END IF;
    IF (
        SELECT
            count(*)
        FROM
            bnpl.payment_attempt_items x
        WHERE
            x.payment_attempt_id = pid AND x.item_type = 'principal' AND x.source_id = i.id AND x.amount_minor = i.principal_amount_minor AND x.effect = 'debit') <> 1 OR (
    SELECT
        count(*)
    FROM
        bnpl.payment_attempt_items x
    WHERE
        x.payment_attempt_id = pid AND x.item_type = 'upfront') <> (
CASE WHEN i.upfront_amount_minor > 0 THEN
    1
ELSE
    0
END)
    OR EXISTS (
        SELECT
            1
        FROM
            bnpl.payment_attempt_items x
        WHERE
            x.payment_attempt_id = pid
            AND ((x.item_type = 'principal'
                    AND (x.source_id <> i.id
                        OR x.amount_minor <> i.principal_amount_minor
                        OR x.effect <> 'debit'))
                OR (x.item_type = 'upfront'
                    AND (x.source_id <> i.id
                        OR x.amount_minor <> i.upfront_amount_minor
                        OR x.effect <> 'debit'))
                OR (x.item_type = 'charge'
                    AND NOT EXISTS (
                        SELECT
                            1
                        FROM
                            bnpl.installment_charges c
                        WHERE
                            c.id = x.source_id
                            AND c.installment_id = i.id
                            AND c.payer_type = 'customer'
                            AND c.amount_minor = x.amount_minor
                            AND c.currency = p.currency
                            AND x.effect = CASE WHEN c.charge_type IN ('discount', 'waiver') THEN
                                'credit'
                            ELSE
                                'debit'
                            END))
                    OR x.item_type NOT IN ('principal', 'upfront', 'charge')))
            OR EXISTS (
                SELECT
                    1
                FROM
                    bnpl.installment_charges c
                WHERE
                    c.installment_id = i.id
                    AND c.payer_type = 'customer'
                    AND c.charge_status IN ('offered', 'applied')
                    AND NOT EXISTS (
                        SELECT
                            1
                        FROM
                            bnpl.payment_attempt_items x
                        WHERE
                            x.payment_attempt_id = pid
                            AND x.item_type = 'charge'
                            AND x.source_id = c.id))
                OR EXISTS (
                    SELECT
                        1
                    FROM
                        bnpl.payment_attempt_items x
                    WHERE
                        x.payment_attempt_id = pid
                    GROUP BY
                        x.item_type,
                        x.source_id
                    HAVING
                        count(*) > 1)
                OR p.currency <> i.currency
                OR p.contract_id IS DISTINCT FROM i.contract_id
                OR p.amount_minor <> (
                    SELECT
                        coalesce(sum(
                                CASE WHEN x.effect = 'debit' THEN
                                    x.amount_minor
                                ELSE
                                    - x.amount_minor
                                END), 0)
                    FROM
                        bnpl.payment_attempt_items x
                    WHERE
                        x.payment_attempt_id = pid) THEN
                RAISE EXCEPTION
            USING ERRCODE = 'BN004', CONSTRAINT = 'installment_financial_component_immutable', MESSAGE = 'Payment snapshot does not cover the complete installment';
    END IF;
    RETURN NULL;
END
$body$;

CREATE TRIGGER installment_no_charges_after_paid
BEFORE INSERT OR UPDATE OR DELETE ON bnpl.installment_charges
FOR EACH ROW
EXECUTE FUNCTION bnpl.guard_installment_charge();


-- Legacy single-installment payment creation must respect active batch ownership.
-- Without this guard an old API path could create a second PaymentAttempt while
-- a CollectionPayment snapshot still holds an active installment claim.
CREATE FUNCTION bnpl.reject_claimed_installment_payment_attempt()
RETURNS TRIGGER
LANGUAGE plpgsql
SET search_path = pg_catalog, bnpl
AS $body$
BEGIN
    -- Use the same installment row lock as repayment batch creation.
    -- This closes the READ COMMITTED race in which a legacy attempt could
    -- otherwise be inserted while the batch is taking its snapshot.
    PERFORM 1 FROM installments WHERE id = NEW.installment_id
    FOR UPDATE;
    IF EXISTS (
        SELECT
            1
        FROM
            repayment_batch_installment_claims
        WHERE
            installment_id = NEW.installment_id
            AND released_at IS NULL) THEN
        RAISE EXCEPTION 'installment already reserved for a repayment batch'
            USING ERRCODE = '23505', CONSTRAINT = 'uq_payment_attempts_repayment_batch_claim';
    END IF;
    RETURN NEW;
END
$body$;

CREATE TRIGGER installment_complete_settlement
BEFORE INSERT OR UPDATE OR DELETE ON bnpl.installments
FOR EACH ROW
EXECUTE FUNCTION bnpl.guard_installment_settlement();

CREATE TRIGGER installment_payment_freeze
BEFORE INSERT OR UPDATE OR DELETE ON bnpl.payment_attempts
FOR EACH ROW
EXECUTE FUNCTION bnpl.guard_payment_attempt_freeze();

CREATE TRIGGER installment_snapshot_immutable
BEFORE INSERT OR UPDATE OR DELETE ON bnpl.payment_attempt_items
FOR EACH ROW
EXECUTE FUNCTION bnpl.guard_payment_items();

CREATE CONSTRAINT TRIGGER installment_snapshot_complete
AFTER INSERT ON bnpl.payment_attempts DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW
EXECUTE FUNCTION bnpl.verify_payment_snapshot_commit();

CREATE CONSTRAINT TRIGGER installment_items_complete
AFTER INSERT ON bnpl.payment_attempt_items DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW
EXECUTE FUNCTION bnpl.verify_payment_snapshot_commit();

CREATE CONSTRAINT TRIGGER installment_components_settled
AFTER UPDATE ON bnpl.installment_charges DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW
EXECUTE FUNCTION bnpl.verify_payment_snapshot_commit();

CREATE CONSTRAINT TRIGGER installment_paid_evidence
AFTER INSERT OR UPDATE ON bnpl.installments DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW
EXECUTE FUNCTION bnpl.verify_payment_snapshot_commit();

CREATE TRIGGER trg_payment_attempt_repayment_batch_claim
BEFORE INSERT ON payment_attempts
FOR EACH ROW
EXECUTE FUNCTION bnpl.reject_claimed_installment_payment_attempt();


-- -----------------------------------------------------------------------------
-- MANAGED DATABASE PERMISSIONS: canonical initial grants (pre-release)
-- -----------------------------------------------------------------------------
-- Bootstrap provisions bnpl_owner and the restricted bnpl role before applying this schema.
DO $check$
BEGIN
    IF CURRENT_USER <> 'bnpl_owner' THEN
        RAISE EXCEPTION 'Run migrations as bnpl_migrator with SET ROLE bnpl_owner';
    END IF;
END
$check$;

REVOKE ALL ON SCHEMA bnpl FROM PUBLIC, bnpl;

GRANT USAGE ON SCHEMA bnpl TO bnpl;

REVOKE ALL ON ALL TABLES IN SCHEMA bnpl FROM PUBLIC, bnpl;

REVOKE ALL ON ALL SEQUENCES IN SCHEMA bnpl FROM PUBLIC, bnpl;

REVOKE ALL ON ALL FUNCTIONS IN SCHEMA bnpl FROM PUBLIC, bnpl;

-- Table revocation does not revoke old column grants. Clear those explicitly.
DO $columns$
DECLARE
    r record;
BEGIN
    FOR r IN
    SELECT
        c.relname,
        a.attname
    FROM
        pg_catalog.pg_class c
        JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
        JOIN pg_catalog.pg_attribute a ON a.attrelid = c.oid
    WHERE
        n.nspname = 'bnpl'
        AND c.relkind IN ('r', 'p', 'v', 'm', 'f')
        AND a.attnum > 0
        AND NOT a.attisdropped LOOP
            EXECUTE format('REVOKE ALL (%I) ON TABLE bnpl.%I FROM PUBLIC, bnpl', r.attname, r.relname);
        END LOOP;
END
$columns$;

-- Future owner-created objects are default deny; no blanket business DML grants.
ALTER DEFAULT PRIVILEGES FOR ROLE bnpl_owner IN SCHEMA bnpl REVOKE ALL ON TABLES FROM PUBLIC, bnpl;

ALTER DEFAULT PRIVILEGES FOR ROLE bnpl_owner IN SCHEMA bnpl REVOKE ALL ON SEQUENCES FROM PUBLIC, bnpl;

ALTER DEFAULT PRIVILEGES FOR ROLE bnpl_owner REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC;

ALTER DEFAULT PRIVILEGES FOR ROLE bnpl_owner IN SCHEMA bnpl REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC, bnpl;

GRANT SELECT ON bnpl.migrations TO bnpl;

GRANT SELECT, INSERT ON bnpl.integration_outbox TO bnpl;

GRANT UPDATE (
    attempt_count, last_error, lock_version, locked_at, locked_by, next_attempt_at, published_at, status
) ON bnpl.integration_outbox TO bnpl;

GRANT SELECT, INSERT ON bnpl.integration_inbox TO bnpl;

GRANT UPDATE (
    failed_at, failure_code, failure_message, processed_at, status, updated_at
) ON bnpl.integration_inbox TO bnpl;

GRANT SELECT, INSERT ON bnpl.integration_inbox_conflicts TO bnpl;

GRANT SELECT, INSERT ON bnpl.saga_instances TO bnpl;

GRANT UPDATE (
    current_step,
    finished_at,
    last_error,
    lease_until,
    locked_by,
    next_attempt_at,
    phase,
    status,
    step_attempt_count,
    updated_at,
    version
) ON bnpl.saga_instances TO bnpl;

GRANT SELECT, INSERT ON bnpl.saga_forward_step_completions TO bnpl;

GRANT UPDATE (compensation_resolved_at, compensation_state) ON bnpl.saga_forward_step_completions TO bnpl;

GRANT SELECT, INSERT, UPDATE ON bnpl.decisions TO bnpl;
GRANT EXECUTE ON FUNCTION bnpl.guard_point_governance_decision() TO bnpl;

GRANT SELECT, INSERT ON bnpl.credit_owners TO bnpl;

-- Row locks require an UPDATE privilege in PostgreSQL. The identity trigger
-- rejects actual changes to id or national_code; only the key-preserving
-- privilege needed by SELECT FOR UPDATE is granted to the Runtime role.
GRANT UPDATE (id, credit_scope, open_membership_id) ON bnpl.credit_owners TO bnpl;

GRANT SELECT, INSERT ON bnpl.customer_profiles TO bnpl;

GRANT UPDATE (status, updated_at) ON bnpl.customer_profiles TO bnpl;

GRANT EXECUTE ON FUNCTION bnpl.guard_policy_version_update() TO bnpl;
GRANT EXECUTE ON FUNCTION bnpl.guard_policy_assignment_update() TO bnpl;
GRANT EXECUTE ON FUNCTION bnpl.guard_policy_assignment_insert() TO bnpl;
GRANT EXECUTE ON FUNCTION bnpl.guard_policy_family_revision_update() TO bnpl;
GRANT SELECT, INSERT ON bnpl.policies TO bnpl;
-- The owner-bound assignment trigger is the only runtime revision writer.
GRANT SELECT ON bnpl.policy_family_revisions TO bnpl;
GRANT SELECT, INSERT ON bnpl.policy_command_receipts TO bnpl;
GRANT SELECT, INSERT ON bnpl.admin_command_receipts TO bnpl;
GRANT SELECT, INSERT, UPDATE ON bnpl.financial_command_executions TO bnpl;
GRANT EXECUTE ON FUNCTION bnpl.guard_financial_command_execution() TO bnpl;
GRANT SELECT, INSERT ON bnpl.policy_versions TO bnpl;
GRANT UPDATE (
    configuration, conditions, revision, updated_at, updated_by, published_at, published_by
) ON bnpl.policy_versions TO bnpl;
GRANT SELECT, INSERT ON bnpl.decision_reasons TO bnpl;
GRANT SELECT, INSERT ON bnpl.policy_assignments TO bnpl;

GRANT UPDATE (updated_at, valid_until) ON bnpl.policy_assignments TO bnpl;

GRANT SELECT, INSERT ON bnpl.policy_assignment_imports TO bnpl;

GRANT UPDATE (completed_at, failure_count, status, success_count) ON bnpl.policy_assignment_imports TO bnpl;

GRANT SELECT ON bnpl.credit_allocation_control TO bnpl;
GRANT UPDATE (revision) ON bnpl.credit_allocation_control TO bnpl;
GRANT SELECT, INSERT ON bnpl.credit_groups TO bnpl;
GRANT UPDATE (name, enabled, updated_by, updated_at) ON bnpl.credit_groups TO bnpl;
GRANT SELECT, INSERT ON bnpl.credit_eligibility_entries TO bnpl;
GRANT UPDATE (credit_owner_id) ON bnpl.credit_eligibility_entries TO bnpl;
GRANT SELECT, INSERT ON bnpl.credit_group_memberships TO bnpl;
GRANT SELECT, INSERT ON bnpl.credit_allocation_rules TO bnpl;
GRANT SELECT, INSERT ON bnpl.credit_requests TO bnpl;
GRANT UPDATE (
    status,
    reason_code,
    decision_id,
    allocation_rule_id,
    queue_source,
    next_attempt_at,
    attempt_count,
    lease_token,
    lease_until,
    updated_at,
    completed_at
) ON bnpl.credit_requests TO bnpl;

GRANT SELECT, INSERT ON bnpl.policy_assignment_import_items TO bnpl;

GRANT UPDATE (error_code, error_message, status, updated_at) ON bnpl.policy_assignment_import_items TO bnpl;

GRANT SELECT, INSERT ON bnpl.merchant_participation_requests TO bnpl;
GRANT SELECT, INSERT ON bnpl.merchant_onboarding_drafts TO bnpl;
GRANT SELECT, INSERT ON bnpl.merchant_onboarding_reviews TO bnpl;
GRANT EXECUTE ON FUNCTION bnpl.guard_merchant_onboarding_review() TO bnpl;
GRANT UPDATE (
    revision, sealed_at, selected_channel_id, selected_channel_observation, submission_snapshot, updated_at, updated_by
) ON bnpl.merchant_onboarding_drafts TO bnpl;
GRANT EXECUTE ON FUNCTION bnpl.guard_merchant_onboarding_draft() TO bnpl;

GRANT UPDATE (
    status,
    merchant_profile_id,
    review_notes,
    last_decision_id,
    reviewed_at,
    reviewed_by,
    updated_at
) ON bnpl.merchant_participation_requests TO bnpl;

GRANT SELECT, INSERT ON bnpl.merchant_financing_eligibilities TO bnpl;

GRANT UPDATE (
    status, last_decision_id, requested_at, decided_at, updated_at
) ON bnpl.merchant_financing_eligibilities TO bnpl;

GRANT EXECUTE ON FUNCTION bnpl.guard_merchant_financing_eligibility() TO bnpl;

GRANT SELECT, INSERT ON bnpl.merchant_purchase_channel_eligibilities TO bnpl;

GRANT UPDATE (
    status, last_decision_id, requested_at, decided_at, updated_at
) ON bnpl.merchant_purchase_channel_eligibilities TO bnpl;

GRANT SELECT, INSERT ON bnpl.signing_authorities TO bnpl;

GRANT EXECUTE ON FUNCTION bnpl.guard_signing_authority_history() TO bnpl;

GRANT UPDATE (
    validated_by,
    validated_at,
    status,
    reviewed_by,
    reviewed_at,
    last_decision_id,
    updated_at
) ON bnpl.signing_authorities TO bnpl;

GRANT SELECT, INSERT ON bnpl.agreement_templates TO bnpl;

GRANT UPDATE (name, status, current_version, updated_at) ON bnpl.agreement_templates TO bnpl;

GRANT SELECT, INSERT ON bnpl.agreement_template_versions TO bnpl;

GRANT UPDATE (published_at, published_by) ON bnpl.agreement_template_versions TO bnpl;

GRANT EXECUTE ON FUNCTION bnpl.guard_agreement_template_version_update() TO bnpl;

GRANT SELECT, INSERT ON bnpl.agreements TO bnpl;
GRANT UPDATE (governing_since, superseded_at) ON bnpl.agreements TO bnpl;
GRANT EXECUTE ON FUNCTION bnpl.guard_agreement_lineage() TO bnpl;
GRANT EXECUTE ON FUNCTION bnpl.check_agreement_handoff() TO bnpl;
GRANT EXECUTE ON FUNCTION bnpl.guard_contract_guarantee_evidence() TO bnpl;

GRANT UPDATE (
    status,
    party_snapshot,
    terms_snapshot,
    guaranteed_limit_minor,
    guaranteed_limit_currency,
    document_storage_key,
    document_sha256,
    document_content_type,
    valid_from,
    valid_to,
    required_acceptance_count,
    last_decision_id,
    updated_at
) ON bnpl.agreements TO bnpl;

GRANT SELECT, INSERT ON bnpl.agreement_acceptances TO bnpl;
GRANT SELECT, INSERT ON bnpl.merchant_onboarding_consents TO bnpl;
GRANT SELECT, INSERT ON bnpl.merchant_onboarding_continuations TO bnpl;
GRANT UPDATE (next_attempt_at, generation, completed_at, disposition) ON bnpl.merchant_onboarding_continuations TO bnpl;

GRANT EXECUTE ON FUNCTION bnpl.guard_agreement_legal_record(),
bnpl.guard_agreement_acceptance_insert(),
bnpl.guard_merchant_onboarding_consent() TO bnpl;

GRANT SELECT, INSERT ON bnpl.merchant_reference_versions TO bnpl;
GRANT UPDATE (
    version, participation_request_id, event_version, event_fingerprint, reference_version, reference_fingerprint
) ON bnpl.merchant_reference_versions TO bnpl;

GRANT EXECUTE ON FUNCTION bnpl.guard_merchant_commercial_terms() TO bnpl;

GRANT SELECT, INSERT ON bnpl.merchant_profiles TO bnpl;
GRANT SELECT, INSERT ON bnpl.merchant_acceptance_points, bnpl.merchant_acceptance_point_lifecycle TO bnpl;
GRANT SELECT, INSERT ON bnpl.merchant_point_channel_suspensions, bnpl.merchant_point_suspension_reviews TO bnpl;
GRANT UPDATE (released_decision_id, released_at) ON bnpl.merchant_point_channel_suspensions TO bnpl;
GRANT UPDATE (
    resolution_decision_id, resolution, reviewer_subject_id, reviewer_tenant_id, reviewer_context_id,
    public_reason, internal_note, resolved_at
) ON bnpl.merchant_point_suspension_reviews TO bnpl;
GRANT EXECUTE ON FUNCTION bnpl.merchant_point_channel_held(uuid, text),
bnpl.merchant_point_channel_generation(uuid, text),
bnpl.guard_point_channel_binding(),
bnpl.guard_point_channel_suspension(), bnpl.guard_point_suspension_review() TO bnpl;
GRANT SELECT, INSERT ON bnpl.merchant_point_eligibility_history TO bnpl;
GRANT SELECT, INSERT ON bnpl.merchant_point_plan_controls TO bnpl;
GRANT EXECUTE ON FUNCTION bnpl.guard_merchant_point_plan_control(), bnpl.point_plan_blocked(uuid, uuid) TO bnpl;
GRANT EXECUTE ON FUNCTION bnpl.point_live_plan_evidence(uuid, bigint, timestamptz) TO bnpl;
GRANT EXECUTE ON FUNCTION bnpl.guard_merchant_point_eligibility(),
bnpl.guard_merchant_acceptance_point_lifecycle() TO bnpl;

GRANT UPDATE (
    display_name, external_subject_id, status, commercial_status, aggregate_version, reference_sync_after, updated_at,
    funding_models,
    settlement_models,
    currencies,
    risk_tier,
    max_amount_minor,
    currency,
    max_tenure_months,
    commercial_terms_approval_id
) ON bnpl.merchant_profiles TO bnpl;

GRANT SELECT, INSERT ON bnpl.merchant_outlets TO bnpl;

GRANT UPDATE (
    display_name,
    status,
    commercial_status,
    presences,
    order_preparation_only,
    aggregate_version,
    updated_at
) ON bnpl.merchant_outlets TO bnpl;

GRANT SELECT ON bnpl.merchant_pos_terminals TO bnpl;

GRANT UPDATE (id) ON bnpl.merchant_pos_terminals TO bnpl;

GRANT SELECT, INSERT ON bnpl.credit_accounts TO bnpl;

GRANT SELECT, INSERT ON bnpl.customer_credit_enrollments TO bnpl;

GRANT SELECT, INSERT ON bnpl.credit_owner_checkout_claims TO bnpl;

-- Runtime may release terminal claims, but cannot delete or alter ownership.
GRANT UPDATE (released_at) ON bnpl.credit_owner_checkout_claims TO bnpl;

GRANT EXECUTE ON FUNCTION bnpl.guard_checkout_claim_history(),
bnpl.maintain_credit_owner_checkout_claim(), bnpl.release_checkout_claim_after_activation() TO bnpl;

GRANT UPDATE (
    effective_from,
    expires_at,
    exposure_amount_minor,
    last_limit_decision_id,
    limit_amount_minor,
    revoked_at,
    status,
    updated_at,
    version
) ON bnpl.credit_accounts TO bnpl;

GRANT SELECT, INSERT ON bnpl.credit_transactions TO bnpl;

GRANT SELECT, INSERT ON bnpl.contracts TO bnpl;

GRANT UPDATE (
    activated_at,
    canceled_at,
    cancellation_context_id,
    cancellation_financial_core_accepted_at,
    cancellation_financial_core_idempotency_key,
    cancellation_idempotency_key,
    cancellation_reason,
    cancellation_request_fingerprint,
    cancellation_requested_at,
    cancellation_tenant_id,
    completed_at,
    financial_invoice_id,
    financial_merchant_entitlement_id,
    financial_payment_attempt_id,
    financial_payment_expires_at,
    financial_payment_intent_id,
    financial_payment_link,
    financial_payment_reused_idempotent_result,
    financial_payment_session_id,
    financial_receivable_id,
    payment_id,
    payment_reference,
    remaining_principal_amount_minor,
    status,
    successful_financial_payment_attempt_id,
    updated_at
) ON bnpl.contracts TO bnpl;

GRANT SELECT, INSERT ON bnpl.installments TO bnpl;

GRANT UPDATE (
    contract_id, due_at, financial_revision, paid_amount_minor, paid_at, status, updated_at
) ON bnpl.installments TO bnpl;

GRANT SELECT, INSERT ON bnpl.installment_charges TO bnpl;

GRANT UPDATE (charge_status, paid_at, updated_at) ON bnpl.installment_charges TO bnpl;

GRANT SELECT, INSERT ON bnpl.payment_attempts TO bnpl;

GRANT UPDATE (
    applied_at,
    cancel_return_url,
    canceled_at,
    closed_by_sep_admission_command_id,
    context_id,
    expired_at,
    failed_at,
    failure_code,
    failure_return_url,
    financial_accounted_at,
    financial_accounting_receipt_id,
    financial_collection_obligation_id,
    financial_outcome_resolved,
    financial_paid_at,
    financial_payment_attempt_id,
    financial_payment_expires_at,
    financial_payment_intent_id,
    financial_payment_session_id,
    financial_positive_observed_at,
    financial_session_create_attempt_count,
    financial_session_create_lease_token,
    financial_session_create_lease_until,
    financial_session_create_request,
    last_reconciliation_error,
    manual_review_required_at,
    next_reconciliation_at,
    payment_url,
    provider_code,
    reconciliation_attempt_count,
    reconciliation_reason,
    reconciliation_requested_at,
    reconciliation_resolved_at,
    state,
    submitted_at,
    success_return_url,
    tenant_id,
    updated_at
) ON bnpl.payment_attempts TO bnpl;

GRANT SELECT, INSERT ON bnpl.payment_attempt_items TO bnpl;

-- Payer attribution is immutable: SELECT and INSERT only.
GRANT SELECT, INSERT ON bnpl.payment_attempt_payers TO bnpl;

GRANT SELECT, INSERT ON bnpl.checkout_point_decision_sources TO bnpl;
GRANT SELECT, INSERT ON bnpl.point_checkout_financial_confirmations TO bnpl;
GRANT EXECUTE ON FUNCTION bnpl.guard_point_checkout_financial_confirmation() TO bnpl;
GRANT EXECUTE ON FUNCTION bnpl.guard_checkout_point_decision_source(),
bnpl.guard_contract_point_decision_source(),
bnpl.guard_checkout_point_settlement_destination() TO bnpl;

GRANT SELECT, INSERT ON bnpl.checkout_decision_allocations TO bnpl;

GRANT UPDATE (decision_id) ON bnpl.checkout_decision_allocations TO bnpl;

GRANT SELECT, INSERT ON bnpl.merchant_return_destinations TO bnpl;

GRANT UPDATE (enabled, return_url, updated_at) ON bnpl.merchant_return_destinations TO bnpl;

GRANT SELECT, INSERT ON bnpl.checkout_sessions TO bnpl;

GRANT UPDATE (
    canceled_at,
    cancellation_pending_at,
    cancellation_reason,
    cancellation_retry_at,
    cancellation_retry_generation,
    cancellation_retry_reason,
    completed_at,
    completion_method,
    confirmation_attempt_id,
    contract_id,
    customer_id,
    decision_id,
    evaluation_generation,
    expires_at,
    merchant_verified_at,
    merchant_verified_terminal_id,
    preferred_credit_kind,
    selected_credit_kind,
    selected_point_plan_id,
    selected_point_plan_version_id,
    settlement_destination_id,
    settlement_destination_observed_at,
    settlement_destination_version,
    status,
    updated_at,
    verification_deadline_at,
    verification_pending_at,
    verification_policy_version
) ON bnpl.checkout_sessions TO bnpl;

GRANT SELECT, INSERT ON bnpl.otp_challenges TO bnpl;

GRANT UPDATE (
    attempt_count,
    context_version,
    expires_at,
    issue_id,
    next_issue_at,
    notification_accepted_at,
    notification_request_id,
    send_count,
    updated_at,
    verified_at,
    verifier
) ON bnpl.otp_challenges TO bnpl;

GRANT SELECT, INSERT ON bnpl.otp_rate_limits TO bnpl;

GRANT UPDATE (send_count, updated_at, window_started_at) ON bnpl.otp_rate_limits TO bnpl;

GRANT SELECT, INSERT ON bnpl.merchant_terminals TO bnpl;

GRANT UPDATE (id) ON bnpl.merchant_terminals TO bnpl;

GRANT SELECT, INSERT ON bnpl.merchant_terminal_credentials TO bnpl;

GRANT UPDATE (retire_at, retired_at, status, updated_at) ON bnpl.merchant_terminal_credentials TO bnpl;

GRANT SELECT, INSERT ON bnpl.merchant_terminal_issuance_deliveries TO bnpl;

GRANT UPDATE (
    api_key_ciphertext, api_key_encryption_key_id, consumed_at, purged_at
) ON bnpl.merchant_terminal_issuance_deliveries TO bnpl;

GRANT SELECT, INSERT ON bnpl.merchant_terminal_permissions TO bnpl;

GRANT UPDATE (revoked_at) ON bnpl.merchant_terminal_permissions TO bnpl;

GRANT SELECT, INSERT ON bnpl.merchant_payment_links TO bnpl;

GRANT UPDATE (status, updated_at, valid_until) ON bnpl.merchant_payment_links TO bnpl;

GRANT EXECUTE ON FUNCTION bnpl.enforce_merchant_payment_link_lifecycle() TO bnpl;

GRANT SELECT, INSERT ON bnpl.merchant_payment_link_issuance_deliveries TO bnpl;

GRANT UPDATE (consumed_at) ON bnpl.merchant_payment_link_issuance_deliveries TO bnpl;

GRANT SELECT, INSERT ON bnpl.short_links TO bnpl;

GRANT UPDATE (destination_url, revoked_at, updated_at) ON bnpl.short_links TO bnpl;

GRANT SELECT, INSERT ON bnpl.repayment_reminders TO bnpl;

GRANT UPDATE (id) ON bnpl.repayment_reminders TO bnpl;

GRANT SELECT, INSERT ON bnpl.default_episodes TO bnpl;

GRANT UPDATE (closing_decision_id, recovered_at, status, updated_at) ON bnpl.default_episodes TO bnpl;

GRANT SELECT, INSERT ON bnpl.default_episode_triggers TO bnpl;

GRANT SELECT, INSERT ON bnpl.customer_restrictions TO bnpl;

GRANT UPDATE (released_at, releasing_decision_id, status, updated_at) ON bnpl.customer_restrictions TO bnpl;

GRANT SELECT, INSERT ON bnpl.collections_cases TO bnpl;

GRANT SELECT, INSERT ON bnpl.collections_case_events TO bnpl;

GRANT SELECT, INSERT ON bnpl.repayment_batches TO bnpl;
GRANT EXECUTE ON FUNCTION bnpl.guard_repayment_batch_snapshot() TO bnpl;

GRANT UPDATE (
    financial_collection_payment_id,
    last_aggregate_revision,
    last_reason_code,
    next_reconciliation_at,
    reconciliation_consecutive_failures,
    reconciliation_generation,
    reconciliation_retry_reason,
    positive_evidence_observed,
    released_at,
    snapshot_accepted_at,
    snapshot_expires_at,
    snapshot_fingerprint,
    snapshot_revision,
    release_evidence,
    status,
    updated_at,
    version
) ON bnpl.repayment_batches TO bnpl;

GRANT SELECT, INSERT ON bnpl.repayment_batch_installment_claims TO bnpl;

-- Logical claim release only; DELETE remains denied for the Runtime role.
GRANT UPDATE (released_at) ON bnpl.repayment_batch_installment_claims TO bnpl;

GRANT SELECT, INSERT ON bnpl.repayment_batch_settlements TO bnpl;

GRANT SELECT, INSERT ON bnpl.repayment_batch_settlement_allocations TO bnpl;

GRANT SELECT, INSERT ON bnpl.repayment_batch_reversal_observations TO bnpl;

GRANT SELECT ON bnpl.credit_kinds TO bnpl;

GRANT SELECT, INSERT ON bnpl.merchant_commissions TO bnpl;

-- Commission snapshot facts are immutable; only lifecycle and history change.
GRANT UPDATE (status, metadata, updated_at) ON bnpl.merchant_commissions TO bnpl;

-- Pinned pre-entitlement quotes are insert-only evidence.
GRANT SELECT, INSERT ON bnpl.merchant_commission_quotes TO bnpl;

GRANT SELECT, INSERT ON bnpl.merchant_settlement_plans TO bnpl;

-- Frozen gross/commission/net, policy identity, and anchors are immutable.
GRANT UPDATE (status, recoverable_amount_minor, metadata, updated_at) ON bnpl.merchant_settlement_plans TO bnpl;

GRANT SELECT, INSERT ON bnpl.merchant_settlement_installments TO bnpl;

-- due_at, share_bps, sequence, plan_id, and idempotency_key are immutable.
GRANT UPDATE (
    amount_minor,
    claim_owner,
    claim_until,
    claim_generation,
    dispatch_merchant_id,
    dispatch_entitlement_id,
    financial_settlement_allocation_id,
    financial_settlement_attempt_id,
    financial_settlement_instruction_id,
    payout_status_evidence,
    payout_status_history,
    payout_status_conflict,
    last_error_code,
    last_reconciled_at,
    next_dispatch_at,
    pre_dispatch_attempt_count,
    next_reconcile_at,
    reconcile_attempt_count,
    failed_at,
    status,
    succeeded_at,
    updated_at
) ON bnpl.merchant_settlement_installments TO bnpl;

-- Immutable refund input and commercial revision; workers may update lifecycle fields only.
GRANT SELECT, INSERT ON bnpl.merchant_settlement_refund_inbox, bnpl.merchant_settlement_adjustments TO bnpl;
GRANT UPDATE (next_attempt_at, applied_at) ON bnpl.merchant_settlement_refund_inbox TO bnpl;
GRANT UPDATE (
    state,
    financial_adjustment_id,
    authoritative_result_ref,
    authoritative_occurred_at,
    claim_generation,
    dispatch_authorized_at,
    next_attempt_at,
    updated_at
) ON bnpl.merchant_settlement_adjustments TO bnpl;

GRANT EXECUTE ON FUNCTION bnpl.guard_financing_plan_version_update() TO bnpl;

GRANT EXECUTE ON FUNCTION bnpl.guard_credit_owner_open_membership() TO bnpl;
GRANT EXECUTE ON FUNCTION bnpl.guard_membership_eligibility(), bnpl.guard_business_partner_membership() TO bnpl;
GRANT EXECUTE ON FUNCTION bnpl.guard_credit_owner_scope_generation() TO bnpl;
GRANT EXECUTE ON FUNCTION bnpl.guard_credit_request_scope(), bnpl.cancel_superseded_credit_requests() TO bnpl;
GRANT EXECUTE ON FUNCTION bnpl.set_credit_account_owner() TO bnpl;
GRANT EXECUTE ON FUNCTION bnpl.guard_credit_enrollment() TO bnpl;

GRANT SELECT, INSERT ON bnpl.financing_plans TO bnpl;

GRANT UPDATE (status, current_version, updated_at) ON bnpl.financing_plans TO bnpl;

GRANT SELECT, INSERT ON bnpl.financing_plan_versions TO bnpl;

GRANT UPDATE (published_at, published_by) ON bnpl.financing_plan_versions TO bnpl;

GRANT SELECT, INSERT ON bnpl.business_partners TO bnpl;

GRANT UPDATE (display_name, status, updated_at) ON bnpl.business_partners TO bnpl;

GRANT SELECT, INSERT ON bnpl.business_partner_membership_eligibilities TO bnpl;

GRANT SELECT, INSERT ON bnpl.business_partner_memberships TO bnpl;

GRANT UPDATE (
    status,
    suspended_at,
    termination_requested_at,
    termination_prior_status,
    terminated_at,
    last_decision_id,
    updated_at
) ON bnpl.business_partner_memberships TO bnpl;

GRANT EXECUTE ON FUNCTION bnpl.guard_installment_charge(),
bnpl.guard_installment_settlement(),
bnpl.guard_payment_attempt_freeze(),
bnpl.guard_checkout_sep_retry_lineage(),
bnpl.guard_payment_items(),
bnpl.verify_payment_snapshot_commit(),
bnpl.reject_claimed_installment_payment_attempt() TO bnpl;

GRANT EXECUTE ON FUNCTION
bnpl.guard_merchant_commission_quote(),
bnpl.guard_merchant_commission_snapshot(),
bnpl.guard_merchant_settlement_plan_snapshot(),
bnpl.guard_merchant_settlement_installment(),
bnpl.verify_merchant_settlement_initial_totals(),
bnpl.guard_merchant_settlement_refund_inbox(),
bnpl.guard_merchant_settlement_adjustment(),
bnpl.verify_merchant_settlement_adjusted_totals()
TO bnpl;

GRANT EXECUTE ON FUNCTION bnpl.guard_contract_merchant_financial_binding(),
bnpl.verify_merchant_settlement_installment_totals() TO bnpl;
