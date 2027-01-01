# Policy Maker — phase 1 runtime and governance

## Ownership and scope

Static/code-owned policies remain under `pkg/core/policy/staticpolicy`: OTP,
checkout origin/verification, repayment priority/selection, default notification,
return and shortlink destinations. `dynamicpolicy` owns the bounded condition
compiler, registry, snapshots and typed business evaluators. The parent package
owns shared references. Neither policy evaluator performs I/O.

The bootstrap registers the following managed families. The table describes
what is actually configurable, not future product capabilities.

| Family | Configuration | Supported scope |
| --- | --- | --- |
| `merchant_provisioning` | merchant ceilings, enabled credit kinds | global |
| `checkout` | current credit kinds, three/four installments or monthly, initial payment, TTL/window, financing ceiling, grace and reminder lead | global, credit_owner, credit_group, merchant_profile |
| `initial_credit_limit` | default/maximum amount and validity | global, credit_owner, credit_group |
| `collections` | default-entry days and non-compounding daily fee numerator (denominator 100000) | global |
| `repayment_reminder` | pre-due, due-today and grace dispatch hour | global |

Scope subjects are internal UUIDs (owner/merchant), an existing credit group code,
or `*` for global. Checkout uses the actual owner and merchant mapping; the
current verified group is loaded from eligibility history, never from the
client. The existing credit allocation control fence is acquired before owner
locks for this lookup. Phase 2 owns removal of that global membership fence,
existing allocation-rule admission and fixed-limit amount selection, new credit kinds/plans, BusinessPartner and CreditScope. The managed
initial-credit policy governs the maximum and validity of existing fixed-limit
rules; its default is not an implemented risk assessor. No default approval is
invented when that assessor is unavailable.

## Evaluator and applicability

The registry exposes each family schema, evaluator version, typed facts and
supported scopes. Configuration requires all fields; null, duplicate and unknown
fields are rejected. Conditions permit `eq`, `neq`, `in`, `not_in`, `gt`, `gte`,
`lt`, `lte`, `between`, `all`, `any`, `not`. Limits: depth eight, 128 nodes,
100 list items. Integer money is never represented by a float. Missing facts
fail closed. Checkout adds a non-removable condition matching the configured
credit kind. Existing launch full-financing-only rule, contract activation
requirements, payment authority and repayment predicates remain code-owned.

## Composition strategies

Composition is the strategy that turns the set of matching assignments into a
result. It is **code-owned per Family** (`dynamicpolicy.Family.Composition`),
declared when the Family is registered. It is not stored on a policy or
assignment and an Admin cannot choose or change it. An empty value normalizes
to `first_match`; an unknown value, or `deny_overrides` without a
`ClassifyEffect`, is rejected by `NewRegistry` at startup. The value is exposed
read-only as `composition` by `GET /admin/policies/families`.

All five registered families (`merchant_provisioning`, `checkout`,
`initial_credit_limit`, `collections`, `repayment_reminder`) declare
`first_match`. The other two strategies are implemented and unit tested in
`dynamicpolicy` (`composition_test.go`) but **no registered family uses them
yet**. They exist for a future family that needs them (for example financing
eligibility); adding such a family also requires a reviewed runtime
integration. `deny_overrides` is not benchmarked (see
[performance](policy-maker-performance.md)).

| Strategy | Selection | `Select` result | Ties |
| --- | --- | --- | --- |
| `first_match` | The single highest-priority match | one candidate | Equal highest priority fails closed with `ErrConflict` |
| `collect_matches` | Every match, ordered by priority descending then assignment id | all matches | Allowed; order is stable by assignment id |
| `deny_overrides` | Any match classified `deny` wins; otherwise the highest-priority `allow` | the denying candidate (`Denied=true`), or one allow | Equal highest-priority `allow` fails closed with `ErrConflict`; a deny never needs a tiebreak |

Common rules for every strategy:

- No match is `ErrNotConfigured`, never an implicit allow or default.
- A missing fact, an evaluator error or an unregistered family/schema/evaluator
  fails closed.
- `deny_overrides` calls the Family's `ClassifyEffect(configuration)`, which
  maps a validated configuration to `allow` or `deny`. It must never turn an
  error into an allow; an unknown effect is an error.
- `Snapshot.Select(family, scopes, facts, now)` is the general entry point and
  returns a `Selection` (`Composition`, `Selected`, `Denied`, `Denying`). It is
  the only way to consume `collect_matches`.
- `Snapshot.ResolveFamily` is the exclusive-result shortcut for `first_match`
  and `deny_overrides`. It returns the one selected candidate; for a denial it
  returns the denying candidate together with `ErrDenied`. For a
  `collect_matches` Family it returns an error and the caller must use
  `Select`. `Snapshot.Resolve` is a first-match convenience that ignores the
  registered composition.
- `Runtime.Resolve` uses `ResolveFamily`. `ErrDenied` is mapped to a conflict
  error; other selection errors (not configured, tie conflict, evaluator
  failure) are mapped to service unavailable, so a business operation that
  needs a policy stops instead of inventing one.

## Scope and priority resolution

Scope precedence and assignment priority are independent:

- **Scope precedence** is code-owned per Family (`Family.ScopePrecedence`),
  exposed read-only on `GET /admin/policies/families`. It ranks scopes from
  highest business precedence to lowest. Admins cannot change it.
- **Priority** is admin-managed only inside one Family + Scope + Subject
  partition. Reorder is constrained to that partition.

The caller supplies applicable scopes from trusted domain facts, never from
HTTP input. `Runtime.Resolve` / `Runtime.Select` always include `global` / `*`
and append supplied non-global scopes. Caller slice order does **not** change
business ranking; `Snapshot.Select` walks `ScopePrecedence`.

| Strategy | Cross-scope behaviour |
| --- | --- |
| `first_match` | Walk scopes in precedence order; first scope with a match wins. Equal priority conflicts only inside that scope. |
| `collect_matches` | Collect matches in precedence order (then priority / assignment id). Equal priorities allowed. |
| `deny_overrides` | Any matching Deny from any scope wins (including lower-precedence scopes). Otherwise pick exclusive Allow by scope precedence then priority. |

Activation and reorder reject overlapping equal priorities for exclusive
compositions. `collect_matches` skips that check so equal priorities can be
stored.

Registered multi-scope families:

| Family | Scope precedence (high → low) |
| --- | --- |
| `initial_credit_limit` | credit_owner → credit_group → global |
| `checkout` | credit_owner → credit_group → merchant_profile → global |
| `customer_financing_fee` | credit_owner → credit_group → merchant_profile → global |
| `merchant_commission` / `merchant_settlement` | merchant_profile → global |
| global-only families | global |

Candidate capacity per partition is `dynamicpolicy.MaxCandidatesPerPartition`
(1000). Activation counts all published, nonempty intervals that have not expired,
including nonoverlapping scheduled rows, under the exclusive family fence.
Reorder counts replacements after closing originals; runtime fails closed above the cap.

## Persistence and lifecycle

Foundation tables: `policies`, `policy_versions`, `decision_reasons`; extended
`policy_assignments`. This follow-up adds two narrow technical tables:
`policy_family_revisions` (one counter per family) and `policy_command_receipts`
(immutable successful command result and request fingerprint). No per-family
configuration tables. Receipts are not Decisions. The baseline schema and
privilege registry are changed; no legacy-data migration is supplied.

Published content is immutable. Draft edits use optimistic revision. Publication
rejects the creator and every successful draft editor, using immutable command
receipts as the editor trail. Activation is an independent
half-open interval. Expiration shortens it (including cancellation of a future
interval); reactivation creates a new interval. Reorder closes all selected
effective assignments and inserts replacements atomically, retaining their
original end time. It is bounded to 100 items and constrained to **one Family
and one Scope/Subject**: priorities are only comparable inside that partition.
The request carries `family`, optional `scope` (default `global`) and optional
`subject_id` (default `*` for `global`; required otherwise). The scope must be
supported by the Family and a global scope requires `*`. Every listed
assignment must belong to exactly that family, scope and subject, otherwise the
whole command is rejected with a conflict and nothing changes. All lifecycle operations and
receipt persistence run under the exclusive family fence in one transaction.
Replays of successful commands return the original result, not a mutable row.
Edit, publish, expire and reorder require a distinct `command_id`; creates use
the requested entity ID. Changed actor/target/body conflicts with the original
fingerprint. Receipt retention must preserve the editor trail for the lifetime of the draft.

## Runtime, historical obligations and concurrency

### Mandatory Runtime at wiring

`policymanagementuc.Runtime` is constructed once in bootstrap and is
**mandatory** for every use case that evaluates or replays a Dynamic Policy
(collections, installment lifecycle, customer credit, decision, contract,
checkout session, repayment reminder, merchant provisioning). Each use case
exposes `WithManagedPolicies(runtime)`, which returns an error for a nil runtime,
and bootstrap fails startup if any of them cannot be wired. There is no
`managedRuntime == nil` branch and no fallback to compiled catalogs for Dynamic
Policies. Credit allocation also switches to managed terms at wiring.

New originations obtain managed policies under the same business transaction
as the durable decision. A missing policy (`ErrNotConfigured`) is an
operational failure for origination, not a fabricated denial or a compiled
default. The Admin Policy Maker still boots and works with no assignments
because authoring never depends on a resolved policy; operators publish and
activate policies through it. Ordinary reminders are disabled if their dispatch
policy is absent; default notices stay independent. Repayment and servicing of
obligations that already exist resolve their **historical references** (below),
not the current assignment, so removing or expiring a policy does not block
collection of prior obligations.

### Revision fencing and caching

Every authoritative resolve takes the shared family advisory lock
(`LockFamily(..., false)`) and reads the indexed durable revision. The
authoring paths (create, edit, publish, activate, expire, reorder) take the
same lock exclusively inside one transaction, so a resolver and a writer for a
family are serialized. The durable revision in `policy_family_revisions` is
incremented atomically by the database's owner-bound trigger on each effective
managed assignment mutation (activation, expiry, reorder), not by publication
alone. Runtime can read the counter but cannot write it directly. The trigger
uses the existing family lock key and avoids waiting in inverse lock order.

The Runtime caches one compiled **global** snapshot per family, keyed by that
revision. It is reused only while the stored revision equals the cached one and
the clock has not gone backwards; otherwise it is reloaded and recompiled. Each
replica re-reads the durable revision on every authoritative resolve, so there
is no Kafka event or cache-TTL correctness window. Future assignment intervals
are included and the injected clock decides expiration. Non-global scope
candidates (owner, group, merchant) are loaded per request in bounded indexed
queries and compiled per request; group membership is never cached. A scope
holding more than 1,000 candidates fails closed rather than being truncated.
For measured latency, SQL statement counts and query plans of this design see
[policy-maker-performance.md](policy-maker-performance.md); numbers are not
repeated here.

### Historical resolution and evaluator versioning

The registry identity of an evaluator is
`Family + SchemaVersion + EvaluatorVersion`. Each Family Code has exactly one
**current** evaluator used for new drafts, publishes and activations.
Additional **historical** evaluator generations may be registered with
`NewRegistryWithHistorical` so existing obligations keep resolving against the
evaluator that produced them. `Family()` never returns a historical entry, so
admins cannot activate obsolete evaluators for new purchases.

A persisted policy reference (`policy_id` + `policy_version`) resolves through
the shared `Runtime.Historical(ctx, scope, family, ref)`. Historical lookup
uses `Registry.Evaluator(family, schema, evaluator)` and validates with that
generation. Typed factories then build that exact evaluator for Runtime and
Simulation instead of using a current-version constructor. Unknown evaluators
fail closed with no implicit fallback. See the [safe rolling rollout guide](policy-maker-evaluator-rollout.md).

Family helpers cover historical checkout, collections, initial credit,
commission, fees and settlement. Checkout replay binds the exact persisted plan
version and business rule to the historical evaluator when an offer previously
froze an allocation. A decision that created no allocation is not treated as an
existing financed obligation.

- It looks up the exact published `family` + policy id + version, so it is
  independent of whether any assignment is currently active, expired or
  reordered. Current assignment changes never alter existing obligation terms.
- The lookup is family-qualified: an identical reference is never interpreted by
  another Family's evaluator.
- The stored schema and evaluator version must match the registered Family and
  the configuration must still validate. An unknown or unregistered historical
  evaluator **fails closed**; it is never re-interpreted by the current one.
  Future evaluator upgrades must keep the previous implementation, not
  relabel old versions.
- Results are kept in a bounded cache of 512 immutable rows. The implementation
  clears the whole map when it reaches 512 entries. Rows are immutable, so a
  dropped entry is simply reloaded.
- There is **no silent compiled-catalog fallback**. A managed UUID reference
  that cannot be loaded is an error even if a compiled catalog is available.
  A non-UUID reference denotes a legacy compiled identity (test fixtures and
  pre-managed data) and is resolvable only through an explicit legacy registry
  injected by the caller (`checkout.Registry`, `collections.Registry`,
  `initialcreditlimit.Registry`). A nil registry is an error. Production wiring
  of managed policies does not rely on these registries for new origination.

Checkout decisions persist policy identity; the original checkout evaluator
is reconstructed for offer replay, activation, recovery and reminder lead.
Collections stamps its policy reference and default threshold on installments;
late fees resolve that exact version. Fee arithmetic uses integer floor and no
compounding. Current assignment changes never change existing terms. Default
entry uses the first deterministic triggering installment's reference and
preserves each trigger's own contractual evidence. A zero fee is excluded from
the late-fee work queue to prevent starvation. Repayment reminders use the
current dispatch configuration while lead/grace remains contractual.

## Simulation

`POST /admin/policies/families/{family_code}/simulate` is a real evaluator dry-run for
**all five** dynamic families, not a generic condition match. After validating
the hypothetical configuration and conditions, it compiles the same predicate as
production (including the code-owned implicit conditions), evaluates the
hypothetical facts and, when matched, builds the production evaluator from the
hypothetical configuration (`merchantprovisioningv1.NewConfigured`,
`configuredcheckout.New`, `initialcreditlimit.NewConfigured`,
`collectionsv3.NewConfigured`, `reminderv1.NewConfigured`). Modes:
`merchant_evaluation`, `checkout_evaluation`, `initial_credit_limit_evaluation`,
`collections_evaluation`, `repayment_reminder_evaluation`; `configuration_match`
remains only as the fallback for a family registered without a dedicated
evaluator (none today).

The result is family-neutral: `family`, `mode`, `matched`, `approved`,
`configuration`, `output` (the evaluator's terms as JSON), `examined` (the single
hypothetical candidate), `selected_reason`, and for merchant provisioning also
`issues` and the backward-compatible `terms`. `approved` is true only for
outcomes that are approval-like (merchant provisioning and initial credit
limit). Simulation evaluates exactly the one supplied configuration; it does not
load assignments, compose with existing policies or apply scope/priority.

Simulation performs no database read or write, creates no Decision, writes no
Financial Core effect and calls no external system. It does not authorize a real
merchant or customer. The collections output uses the configured business
location from the injected clock.

## Decision architecture

There are two kinds of Decision records and they must not be confused:

- **Governance decisions** record administrative changes to the policy system:
  publish, activate, expire and reorder write a `Decision` with target type
  `policy_version` or `policy_assignment` plus structured reasons, atomically
  with the change. They answer "who changed which policy, when and why". They
  are not business outcomes and do not authorize anything.
- **Business decisions** record checkout, fixed limit grants, and collections
  entry/recovery. The stamped policy identity and reason evidence are written
  in their originating transaction. A later checkout-session update runs in
  a separate transaction and does not erase the already committed Decision.
  Operational failures are not recorded as policy denials.

The checkout Decision retains the actual checkout assignment, the applied
fee assignment per installment (including an explicitly configured zero),
and the collections assignment frozen at origination. Fixed-limit grants
carry the initial-credit assignment and the allocation rule ID/version.
Collections entry and recovery use the exact historic policy reference and the
original assignment evidence, fetched in a batch rather than resolved against
current policy. If collections blocks a checkout, the decision carries the
historical assignments relevant to the refusal alongside the checkout selection. Historical evidence preserves the selection time and points to
the originating Decision; the top-level evaluation time describes the current
Decision. No full configuration, conditions, customer IDs, or contact details
are copied into the evidence document. Scope subject IDs are internal.

The reason envelope lists all contributing policy families, exact assignment
and evaluator identities, scope precedence, composition, selected matches or
all relevant Denies, and the controlled business facts. `rule_version` is the
actual evaluator version, not the policy configuration version (that version
is preserved separately). A solely compiled rule has no managed evidence.
Merchant participation retains its dedicated evaluation evidence. Governance,
simulation, receipt replays and individual predicate checks do not create
additional business Decisions. The admin evidence endpoint requires
`bnpl:decisions:read:any`.

## Security
Existing permissions: `bnpl:policies:read:any`, `manage:any`, `publish:any`,
`activate:any` (same prefix). Gateway permissions must come from the trusted
authentication context. Reorder uses activate. External services remain outside
transactions. Reuse the existing private admin routing prefix.

The separate [merchant commercial terms operator API](../integration/merchant-commercial-terms-admin.md)
uses this private ingress prefix but requires independent proposal and review
grants. An ordinary Policy Maker grant never authorizes commercial terms.

## Startup and testing

Start the service and publish/activate valid policies through Admin. Production
must not bootstrap hidden commercial defaults. For a fresh development database
use the existing dbadmin initialization workflow; no data-preservation migration
is intended. Existing compiled fixtures are not a production fallback.

Before closing phase 1, run the full Go 1.26.2 build/test matrix, PostgreSQL
integration tests, invariant/privilege verification, simultaneous authoring /
publication / replay / reorder tests, and mixed workload load tests. Targets are
10,000 requests/minute steady and 30,000 stress, with 1M group members and 1,000
policies. These are **targets, not results**. What was actually measured, on
which hardware, and what was not measured (including the 1M-member scale, which
has not been run; the measured scale was 100,000 members) is recorded only in
[Policy Maker performance verification](policy-maker-performance.md). This
document makes no capacity claim. Use `EXPLAIN (ANALYZE, BUFFERS)` for scoped
resolution and the late-fee claim query. Bounded candidate sets (1,000 per
scope) fail closed instead of silently truncating.

Unit tests cover composition semantics (`composition_test.go`), reorder
constraints, historical resolution (`historical_test.go`,
`initial_credit_test.go`), simulation (`simulation_test.go`) and runtime wiring
(`managed_policies_test.go` in the consuming use cases). Use cases under test
obtain a runtime from `test/support/managedpolicyfixture`; non-UUID compiled
fixtures reach historical resolvers only through an explicit legacy registry.

### Runtime simulation response

The existing state-free administrative simulation reports inspected candidates within the
bounded snapshot. `not_effective` is separate from `not_matched`. A lower first-match partition whose
diagnostic predicate lacks a fact is `not_evaluated`, not a failed live decision.
`shadowed` contains
only candidates that matched but were not selected. `conflicts` identifies candidates
tied at the decisive priority. `denials` lists applicable deny candidates, with the
primary deny also in `selected`. Per-candidate `outputs` are ordered by production
composition; the single `output` field is retained for exclusive successful evaluations.
Each reported candidate carries its schema and evaluator version. Drafts must address
an applicable partition and fit its capacity. Reads share the production family fence,
but neither decision storage nor the runtime cache is changed. The read is bounded and
does not list all assignments expired before the snapshot cutoff.
