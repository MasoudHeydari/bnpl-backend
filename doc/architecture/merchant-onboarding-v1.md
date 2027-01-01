# Merchant Onboarding V1: acceptance-point architecture

This is the new target for natural-person onboarding, not a description of
the currently deployed outlet-backed path. Baseline reviewed: `19018a70`.
The scope is initial onboarding for a registered natural-person merchant
with a valid website or social channel, independent of physical outlets. Both supported individual and legal-entity merchant types may submit a completed, active base registration.
Adding a physical outlet later must not revoke the existing online path.

## Current shared-link and plan lifecycle contract (29 December 2026, 86057020)

This section supersedes the earlier December 29 and December 28 assessments
below. Those assessments describe historical revisions, not the current contract.

- Merchant owns the Point; the Point may have multiple independent stable
  financing plans and multiple links. The current published plan version,
  approval revision, governing Annex, contracting-party consent and governed
  Point quote must agree for each plan individually.
- Commission and settlement use the existing managed-policy families with
  precedence Point > merchant profile > sales channel type > global. Applicable
  `financing_plan_code` conditions differentiate plans; missing, conflicting,
  expired or unavailable terms do not grant that plan authority. The global
  provisioning policy remains the purchase/product/tenure ceiling. No new
  policy engine or UUID-specific mandatory default is needed.
- A fresh sealed Merchant application and effective Master lead to paginated
  catalog evaluation and selection. No fabricated outlet or Merchant-wide
  currency is required. Unavailable plans do not block other valid choices.
  Each selected plan needs its own actual governed Annex and consent. An
  unchanged sibling Annex does not need replacement for a different plan.
- The Point revision fences the channel and whole-Point security lifecycle.
  Independent merchant pause and administrator suspension are stable-plan
  controls; clearing one does not clear the other. The relevant plan control,
  eligibility, applicable policy and Annex version determine live availability.
  New eligible and consented plans can become available on a published Point
  without changing its whole-Point revision or issuing a new link.
- Wizard publication counts distinguish historical published roots
  (`published_count`), current time-valid publication roots independent of
  plan availability (`valid_published_count`), and those with at least one
  live plan (`usable_published_count`). A paused or temporarily ineligible
  plan never creates a missing-link action when a valid publication remains.
  `onboarding_complete` is historical; operational readiness is current.
  The public eligibility `terms_available` and Annex `terms_current` fields
  are optional booleans: true and false are evaluated facts; omission means
  unknown/unassessed. `can_select` in the catalog describes eligibility to
  select contractual terms under governing and administrator grant rules,
  not immediate permission to sell a paused or suspended plan. The controls
  and publication-ready plans report that independent operational state.
- Merchant creates the shared link with only `acceptance_point_id` and
  `expected_activation_revision`. The public link does not contain a selected
  plan. Availability is the set of currently usable eligible plans. All plans
  unavailable means a temporary unavailable source; revocation, expiry and
  rotation instead follow their existing version rules. A Point security
  revision change still fences old publications.
- Public Resolve reveals safe merchant/channel display information. An
  authenticated customer creates an independent checkout with amount, currency
  and optional description (at most 512 characters, no control characters).
  GET options do not authorize finance. PUT selection binds the exact published
  `financing_plan_version_id`; before financial commitment the customer can select another
  eligible version, replacing only the uncommitted decision and generation.
  Same-credit-kind plans are distinct. Confirm and durable recovery use the
  exact selected version, accepted terms and existing financial evidence.
- Merchant and administrator plan controls are respectively
  `POST /api/v1/merchant/acceptance-points/{acceptance_point_id}/financing-plans/{financing_plan_id}/lifecycle`
  (merchant participation-submit, workspace and all-outlets) and
  `POST /api/v1/admin/merchant/acceptance-points/{acceptance_point_id}/financing-plans/{financing_plan_id}/lifecycle`
  (participation-manage-any), with a stable command ID, expected control
  revision, blocked state and reason. Both are registered in both build profiles.
  Existing Point-wide controls remain independent.
- A completed automatic Point purchase has a buyer receipt and the same
  contract identifier in protected Merchant Sales. See [payment link](payment-link.md)
  and [financial separation](fees-and-settlement.md). No purchase receipt is
  fabricated for pending, rejected or ambiguous finance.

Development and Production share the business routes and registration.
The two Gateway renderers use the canonical route definitions; public resolve
only is anonymous, buyer session/selection/confirm/cancel require authenticated
ownership. Live external providers are not established by local compilation.
Final regression, PostgreSQL, E2E and performance evidence are reported separately.

## Historical implementation and acceptance gates (earlier 29 December 2026)

The pre-release implementation through `ce006047` covers initial Point onboarding
and checkout in the Development build. The following updates supersede the
December 28 assessment below; the older section is retained as historical evidence.
The Outlet-backed path and its existing merchant commercial requirements remain
independent.

- The exact sealed application and governing Master consent are prerequisites
  for the plan offer. BNPL uses the active published, visible, requestable and
  executable plan catalog and applicable policies. One eligible plan is selected
  automatically; multiple eligible plans require explicit merchant selection of
  one or more exact version IDs. An existing grant is not silently replaced or
  restored after revocation. Missing applicable commercial policies are a recorded
  application exception, not an unlimited default or an invented admin grant.
- The accepted Point Annex freezes the platform provisioning currency, purchase
  ceiling, repayment-tenure ceiling, enabled credit products and policy reference
  alongside the exact Point commission and settlement terms. Each stable plan has
  a separate governing Annex, exact version, approval revision, genuine PDF and
  contracting-party consent. Replacing the governing Annex of one plan cannot
  supersede its sibling. No merchant-wide currency or fictitious outlet is created.
- The Point activates only after the current selected approved plans all have
  effective, consented Annexes; the immutable activation bundle includes an exact
  proof per plan. The database guard rejects omitted eligible grants, altered
  policy ceilings, incorrect documents, consent or assignment references. The
  provider path reads FC readiness only during activation; it does not dispatch
  a financial command. Suspension, resumption to pending readiness, administrative
  holds and termination are scoped to that Point and preserve prior purchases.
- A merchant explicitly publishes a shared link with `acceptance_point_id` and
  `expected_activation_revision`. The buyer selects a financing plan at Checkout. Link management
  responses carry the exact stored plan pair. Rotation inherits the pair; historical
  links from an older activation revision do not become usable automatically.
  Public checkout obtains its plan from the link, never an arbitrary buyer field.
  The internal unpublishable shadow path cannot choose between multiple governing
  Annexes. Checkout intersects current and signed purchase/tenure/product limits
  with the existing buyer credit and admission rules. The policy evidence is
  recorded on the decision; the financial quote retains the exact commission and
  settlement evidence contract. Neither this model nor the quote change invents a
  new FC operation or changes Outlet financing terms.

The following eight scoped business operations have been added to the Development
HTTP registration, generated Swagger and both Local and Hamravesh Gateway
configurations. Existing permission checks and Gateway JWT policies are retained.

| Method | Path (all under `/api/v1`) |
| --- | --- |
| POST | `/merchant/onboarding/applications/{application_id}/advance` |
| POST | `/merchant/onboarding/applications/{application_id}/financing-plans` |
| GET | `/admin/merchant/onboarding/applications` |
| GET | `/admin/merchant/onboarding/applications/{application_id}` |
| GET | `/admin/merchant/onboarding/applications/{application_id}/reviews` |
| POST | `/admin/merchant/onboarding/applications/{application_id}/review` |
| POST | `/merchant/acceptance-points/{acceptance_point_id}/lifecycle` |
| POST | `/admin/merchant/acceptance-points/{acceptance_point_id}/lifecycle` |

**Verified:** the isolated PostgreSQL invariant suite on the final formatted
baseline passed all seven top-level tests and six publication subtests. The
clean initial purchase test `TestE2E_FreshPointFirstPurchaseWithMultiplePlans`
passed through real BNPL HTTP handlers, repositories, policy governance, private
Gotenberg documents and PostgreSQL. It creates a new sealed merchant without
currencies or outlets, selects two plans, proves distinct signed Annexes, publishes
both exact links, completes the first customer's simulated upfront payment and
local contract entitlement processing, verifies the other link chooses its own
plan, and confirms that suspending the Point preserves the recognized purchase.
The preceding two-Point Master/restart/operator-review/lifecycle E2E also passed.
The final focused HTTP suite also passed Wizard publication, Point link management,
and definitive checkout failure/retry with both unchanged and terminated Annexes.
External Merchant, Customer and FC operations use the configured test providers;
no working database, live payment, entitlement or payout has been changed.

**Build-profile parity:** the authenticated business and operational API routes,
application dependencies, onboarding, point agreement, and Point payment-link
composition are shared by Development and Production builds. The committed Swagger
contract contains 183 operations across 165 paths. Swagger is enabled only by
`gin.swagger.enabled` in either profile; disabling it registers no UI or document
route. No deployed configuration was enabled or changed. The Fake Simulator's
independent listener, fake provider adapters and HTTP debug restrictions remain
profile/environment guarded. JWT, permissions, workspace ownership, legal consent,
financial readiness and other business guards remain unchanged.

**Remaining gate:** actual external integration and deployment are not established
by the isolated checks. Do not equate an accepted payment, local test entitlement,
or read-only FC readiness with successful settlement or live provider conformance.

## Current onboarding decision and durable continuation (30 December 2026)

Both individual and legal entity applicants may seal an online Sales Channel
application, with, without, or with unknown physical outlet presence. The
external type and completed registration are explicit canonical facts; the
legal party variant must match that type. A company identity is not a person's
identity and panel access is not signing authority. Existing Master/Annex
templates can render verified company identifiers in the authoritative
appendix; no new legal text or inferred corporate signer is authorized. The
current Merchant legal contract contains no representative authority or joint
signature semantics; in this state the corporate acknowledgment remains
fail-closed with MERCHANT_SIGNING_AUTHORITY_REQUIRED at the Wizard. Existing
formal SigningScope does not cover these V1 types. Legal authority and the
newly requested corporate consent/activation are not claimed verified.

A consent transaction schedules the exact sealed application when the
agreement has verified application provenance. Master uses its frozen Draft ID
and Revision. A Point Commercial Annex still has Point/plan/Master-scoped
legal ownership and reuse; its optional immutable
`onboarding_origin_draft_id` and `onboarding_origin_draft_revision` are
scheduling provenance captured at reservation, not additional legal terms or
a different command identity. Automatic reservation uses the explicit sealed
Application; a manual reservation may bind only a single matching sealed
application. With zero or multiple candidates, its valid Point-level
acknowledgement is retained without choosing or scheduling an application.
No later Draft, timestamp or UUID ordering can retarget an existing Annex.
The worker revalidates the origin and current Point, Merchant, channel and
revision. The direct Point activation endpoint has no application ID: it
requires one unambiguous matching seal (multiple candidates return Conflict).
Explicit Application Advance uses its own exact review fence and can reuse the
same valid Master and Point Annex without reviving a rejected sibling.

The scheduler
claims ready work or prerequisite rechecks in a short PostgreSQL transaction,
moves the due time before external work and uses a bounded generation/lease
fence and capped retry backoff. The Core continuation job owns the claim,
scope, wait disposition, retry and finish logic. Its shared deterministic
stage loop is also used by the authenticated Advance route; Bootstrap only
composes the actual scoped sources. Review holds, new consent or explicit plan
selection are distinct from runnable transient prerequisites, completion,
rejection and stale consent. An infrastructure Conflict is not proof that
consent has become stale. Serialization/deadlock errors retain their public
Conflict classification and carry internal retryable evidence; lock/connection
failure and canceled attempts also remain recoverable. An exact domain
mismatch or unambiguous missing scoped record is terminal stale only after
the resolving read transaction succeeds. A failed COMMIT or ambiguous joined
error cannot discard valid retained consent. Stage failure classification
preserves a durable Admin rejection/review fence; temporary failures do not
create an operator review hold. Failed finish leaves the existing generation
and lease recoverable after expiry; retry respects the persisted due time and
the original consent identity.

Admin approve/retry records the decision and requeues the exact reviewed
application in one transaction with existing valid consent; reject fences
the earlier claim. Neither decision creates consent, changes another Point,
or bypasses the commercial/financial checks. A shared Master's original
issuance application does not identify a sibling application. The pending
unsigned corporate Master may contain verified company identity; company
consent and activation without signing authority remain forbidden. The system actor's audit identity comes from the committed
consent, not a stored access token or a manufactured AuthContext. Each write
rechecks the selected sealed application and current claim under the
Merchant fence. Human choices and acknowledgments are never manufactured;
automatic singleton selection uses the existing current policy only.

A selected valid Point's first successful activation completes that
Application. Publication is optional and never triggered by the worker.
Historical completion survives later readiness failures, link revocation and
expiry. Current financial, legal and point-specific controls remain separate.
Older descriptions below are historical and superseded wherever inconsistent.

## Historical implementation assessment (28 December 2026)

The implementation is still pre-release. The earlier phase descriptions below
record the initial architecture review and intermediate limitations; this section
records the current verified behavior. In particular, a valid consented Master
and Annex can now be issued and made effective without impersonating an admin.

1. `SealInitial` checks supported individual or legal-entity type, completed registration, ACTIVE operational
   status and the exact Merchant-owned active channel. It creates a pending BNPL
   profile without inventing Merchant-wide commercial terms. Several immutable
   sealed applications can coexist; at most one editable slot exists per Merchant.
2. `EnsureOnboardingMaster` selects the single active published Master template,
   prepares a durable issuance reservation, renders via Gotenberg and reuses an
   existing valid Merchant-wide document. Only the exact verified individual
   contracting subject can acknowledge the actual PDF, digest and template version.
   `ActivateOnboardingMaster` checks that persisted receipt and fresh legal
   reference; its scoped system decision and authorization evidence commit with
   the status transition. Manual admin activation retains its independent checks.
3. `BindOnboardingPoint` uses the exact sealed application, refreshed channel
   continuity and governing Master consent under the Merchant lock. Existing
   exact channel/destination bindings are reused; a different channel is an
   independent pending Point. Binding grants neither eligibility nor sale authority.
4. `EnsureOnboardingAnnex` consumes an **already approved** exact Point, current
   published plan version and approval revision. It uses the existing point-scoped
   commission and settlement policies and the sole active published Annex template.
   It issues a real document independently for each Point; the originating
   reservation evidence prevents it from taking over unrelated manual reservations.
   `ActivateOnboardingAnnex` requires independent real contracting-party consent,
   fresh legal evidence and the same approved terms. Activation of the Annex is
   not activation of the Point. The database guards reject generic system
   decisions and mismatched authorization evidence for both agreement types.
5. The internal `AdvanceMerchantOnboardingApplication` composes those commands
   and `AutoActivateMerchantPoint`. It reads the exact durable wizard stage before
   each progression. It stops for actual consent, unresolved eligibility or
   ambiguous plan selection, error review or completion. Publication is a separate optional operation after activation.
   Provider reads and rendering happen outside database transactions. Commands
   retain their own idempotency receipts and locks rather than storing ephemeral
   success in the Orchestrator. Actual local restart tests retain the same PG and
   private PDF store; an unavailable FC readiness response leaves the Point
   pending, and a healthy retry resumes from the durable stage.
6. Application exception history is append-only. A transient provider exception
   is retryable; an operator-review failure stops automatic progression. An admin
   can approve retrying the usual prerequisite checks, mark a retry, or reject
   that exact exception application with a reason and immutable actor/scope audit.
   This is **not** a legal acknowledgment, plan grant, position activation or
   settlement authorization. The Merchant lock orders review against each
   autonomous step's transaction-local application fence; a rejection does not
   alter a sibling Point, governing Master, paid purchase or settlement history.
   The existing direct Point activation path also verifies the review of its bound
   application; the merchant-facing wizard exposes only a classified review
   summary, never operator notes or actor metadata. Admin exact detail, bounded
   stage/status list and audit history are implemented internally.
7. Genuine Point activation reuses the established Merchant+channel legal and
   commercial gates and only **reads** the authoritative FC settlement destination.
   Existing payment-link publication is a separate explicit merchant operation;
   no link, purchase or financial instruction is generated by system consent.

**Verified local scope:** the clean-merchant stage E2E
`TestE2E_FreshMerchantMasterIssuanceUsesSealedApplication` uses the real BNPL
application, an isolated PostgreSQL database and actual Gotenberg output with
external Fake Merchant/FC providers. It reaches an explicitly published Point
link without creating any Outlet or contract, reuses the Master across two Points,
proves independent Annex commission terms, tests absence of consent and FC
failure, restarts the application and verifies that the sibling is not activated.
The focused Race E2E orders an operator rejection against an in-flight FC
readiness observation and verifies that the stale activation is denied at the
final local fence. The lifecycle regression suspends the exact published Point,
resumes it only to pending readiness, reactivates it with refreshed prerequisites,
proves the old link is unusable, publishes under the new revision and terminates
only that Point. Historical publication is not current sales permission.
The internal orchestration and admin review commands are not yet published as
new API routes; the existing business routes remain under their current build
profile registration. The test deliberately uses the existing explicit operator
eligibility grant and policy setup, not an invented automated commercial decision.

**Not complete:** the authoritative Point purchase currency/amount/tenure model
and automatic eligibility selection require the recorded business decisions;
checkout with a newly sealed profile's empty `Currencies` remains a reproduced
failure in all three policies. Until resolved, this is not a successful first
purchase E2E. Public application-advance/review/lifecycle API wiring, Dev/Prod
business route parity, Simulator/Swagger exceptions, both Envoy configurations
and cross-service operational testing are separate remaining acceptance gates.
No live financial operation or working DB change is part of this verification.

Current Development-only business operations (16 methods on 15 paths) are
listed below so a later profile review cannot accidentally overlook them:

| Method | Path (all under `/api/v1`) |
| --- | --- |
| GET, POST | `/merchant/onboarding/draft` |
| PUT | `/merchant/onboarding/draft/sales-channel` |
| POST | `/merchant/onboarding/draft/seal` |
| GET | `/merchant/onboarding/status` |
| POST | `/merchant/acceptance-points/{acceptance_point_id}/activate` |
| POST | `/admin/merchant/onboarding/acceptance-points/bind` |
| POST | `/admin/merchant/onboarding/acceptance-points/eligibility` |
| POST | `/admin/master-agreements/issue` |
| POST | `/admin/master-agreements/{agreement_id}/activate` |
| GET | `/merchant/master-agreements` |
| POST | `/merchant/master-agreements/{agreement_id}/accept` |
| POST | `/admin/acceptance-point-annexes` |
| POST | `/admin/acceptance-point-annexes/{agreement_id}/issue` |
| POST | `/admin/acceptance-point-annexes/{agreement_id}/activate` |
| POST | `/merchant/acceptance-point-annexes/{agreement_id}/accept` |

The existing merchant payment-link path is shared but Point-specific issuance
wiring is also Development-restricted. Swagger coverage, exact endpoint
permissions and both Local/Hamravesh policy renders have been checked for the
**current** routes, not asserted as profile parity. The separate fake simulator
listener and Swagger UI are profile-specific exceptions awaiting the explicit
configuration decision. No new public lifecycle or admin exception routes were
registered by the internal progress changes.

## Ownership

Merchant Service owns Merchant, physical Outlet, and online Sales Channel
identity and facts. BNPL owns Merchant participation and its own Acceptance
Point, scoped terms and eligibility. A social account is a Sales Channel,
not an Outlet. A Payment Link is BNPL's trusted Purchase Channel, not a Sales
Channel. Financial Core executes settlement; no bank destination is collected
by this workflow.

A reference observation records the exact Merchant and Sales Channel, channel
kind and status, source reference version, material destination revision, and
observation time. These version fields are internal, opaque consumer evidence;
they do not specify wire mappings, ordering, freshness, or provider guarantees.
A display-only update may change the reference version without breaking the
binding. A destination revision or channel kind change must not transfer the
old binding. An inactive or incomplete observation cannot bind a point.
A new local point is pending readiness, even when Merchant reports ACTIVE.

## Baseline and gaps by delivery phase

| Phase | Existing BNPL chain and what must change |
| --- | --- |
| 1. Point and reference | `pkg/core/model/merchant_outlet.go`, `pkg/core/external/merchant/reference.go`, and the official Merchant v1 Proto describe Merchant/Outlet facts. The local `MerchantAcceptancePoint` model and PostgreSQL store keep the trusted registration observation immutable and enforce owner and channel/destination uniqueness. The separate consumer port has no live adapter. No storefront or Outlet fallback. |
| 2. Agreement scopes | `pkg/core/model/agreement.go`, `pkg/adapter/db/postgres/agreementrp/lineage.go` and the SQL governance guard support cooperation and organizational guarantees. A distinct Master and point-specific Annex have exact ownership, point lineage, and separate governing indexes. Only the internal initial Master can be issued and governed in Development through a separate approved command; Annex issuance remains closed. Legacy cooperation and guarantee lineage are not promoted into new legal evidence. |
| 3. Point lifecycle | `pkg/core/usecase/merchantparticipationuc` and outlet lifecycle show local lifecycle patterns. An upstream channel status is a separate dimension; it cannot activate the point or clear a local suspension. Local suspension, return to readiness and termination are recorded as a scoped append-only history. Authorized command entry points, cross-service signals and activation are pending. |
| 4. Commercial terms | The merchant commission, settlement and financing/channel eligibility consumers already use Policy Maker and versioned governing terms. The existing commission and settlement policy families can select an exact point assignment, without fallback, and an internal verifier checks accepted ranges and exact plan/channel approvals. PostgreSQL can record approval and revocation for the exact point, published plan version, and Payment Link channel in append-only history. Existing Merchant/Outlet eligibility does not populate these records. The Development-only administrative command `POST /api/v1/admin/merchant/onboarding/acceptance-points/eligibility` requires both financing and purchase-channel management permissions and an idempotency key. It approves or revokes only the specified point and plan version. It does not activate a point or authorize a purchase. An internal Annex draft command freezes the approved point, plan version, eligibility revision and exact point-scoped policy terms against an effective Master. A separate internal issuance command renders the exact Annex and rechecks Merchant legal evidence, Master, point eligibility and the frozen policy terms before recording the PDF and moving to pending acceptance. It does not accept or activate terms. The Development API exposes draft reservation, issuance, contracting-party acceptance and independent activation under the point-annex routes. Activating the Annex does not activate the point, issue a Payment Link or prove settlement readiness. Checkout wiring remains pending. |
| 5. Onboarding draft | `merchantparticipationuc/submit.go` already implements workspace-scoped command receipts and open-request handling. A persisted private draft now uses the same workspace boundary and command receipts, with scoped channel selection and optimistic revisions. The versioned snapshot can be sealed immutably; Development exposes workspace-scoped draft commands. Review lifecycle and Production routes are pending. Do not collect Merchant-owned data or invent provider fields. |
| 6. Issuance and acceptance | The internal Master command reuses the immutable PDF and command receipt pipeline from `pkg/core/usecase/agreementuc/generate_agreement.go`, proving an exact sealed draft and current verified contracting person. Development exposes separate, authenticated issue, acknowledgment and independent activation routes; Production does not mount them. `accept.go` and SQL retain Signing Authority for the existing agreement types and reject V1 on that path. Internal Master acknowledgment records the exact PDF, merchant, authenticated actor and command in an append-only receipt. It does not activate the agreement or enable Annex issuance. |
| 7. Checkout without an Outlet | `merchantpaymentlinkuc/create.go` and `checkoutsessionuc/create_payment_link.go` carry Outlet through link identity, replay and session attribution; `merchantadmission/guard.go` rechecks at commitment. Add a distinct point attribution through offer and contract, preserving exact comparison and trusted workspace scope. Making Outlet nullable alone silently weakens composite FKs; use an explicit exclusive source constraint and scoped FKs instead. |
| 8. Automatic activation | Internal readiness diagnostics separate Merchant and Acceptance Point blockers. A current-looking channel observation can establish continuity, not provider freshness or authority; local suspension still denies participation. Legal acceptance, workspace authority, Financial Core readiness and origination are explicitly unresolved. This diagnostic cannot activate a point or authorize a purchase. |
| 9. Financial and historical compatibility | `merchantsettlementuc/activation.go` freezes origination terms and replay does not recompute them from current Merchant state. Add point attribution before that freeze without rewriting old obligations. The PostgreSQL regression proves that terminating a point does not interrupt an already dispatched POS payout for the same Merchant: reconciliation keeps the original Financial Core key, entitlement, identities, amount and frozen settlement policy. It does not assert settlement of new point sales. |
| 10. Tooling and observability | The internal read-only artifact inspector checks an exact, previously authorized agreement ID. It distinguishes missing, digest mismatch, inconsistent, and verified artifacts, including older reservations. It does not expose storage keys or documents, repair data, or enumerate orphaned files. The internal draft preview renders synthetic data through an explicitly preview-capable renderer and places a nonlegal notice in the renderer-owned page margin. The body, notice, and page counters use the same embedded Vazirmatn faces; BNPL rejects newly rendered PDFs with font substitution. It creates no agreement, document pointer, command receipt, acceptance or financial obligation. The existing admin gateway scope and permission checks protect the preview and inspection routes. Preview requires agreement management; exact artifact inspection requires agreement read-any. Neither tool is exposed on Merchant routes. |

## Contracts that are not established

- The vendored `proto/merchant/reference/v1` now defines
  `GetSalesChannel` and `ListSalesChannels`. The BNPL adapter checks the
  scoped Merchant and channel, exact destination identity, and source
  observation. The definition and fake responses do not establish rollout
  or workload access. Missing channel or registration facts must never be
  inferred from an Outlet. The Development connection check returned an
  active Merchant from `GetMerchant`, `Unavailable` from
  `ListSalesChannels` and `PermissionDenied` from `ListOutlets`. These
  checks are separate from the public Merchant registration HTTP flow.
- Freeze the legal acceptance evidence and authorized actor semantics before
  enabling acceptance without the legacy formal signing path.
- The current Financial Core settlement contract is documented in
  [Merchant settlement](../integration/financial-core/merchant-settlement-contract.md).
  The names of Merchant and entitlement fields do not prove that the correct
  verified destination can be selected. No local bank destination fallback.
- Gateway proof and Merchant workspace permissions stay independent. Do not
  infer control of a point from a caller-provided ID or an existing selected
  Outlet grant; agree the required authority before exposing the new routes.

## Local persistence and safety boundary

The pre-release baseline adds `merchant_acceptance_points`. The composite
foreign key binds both the BNPL Merchant profile and its external Merchant ID.
A unique key on profile, external channel and destination revision prevents
creating the same point twice despite display or provider version changes.
A replacement destination requires a distinct point; this does not transfer
participation, a contract, eligibility or old links. The SQL foreign key
cannot prove upstream channel ownership on its own: the trusted registration
observation and application-level validation are required. It does prevent a
mismatched internal/external Merchant pair from being written.

All stored bindings start in `pending_readiness` and Runtime can only SELECT and
INSERT; it cannot mutate attribution, activate a point or delete the original
observation. The current local status is derived from the latest immutable
participation event. Repository reads require the exact merchant profile and point.
Development can bind a pending point through its authorized onboarding
command. No point activation, live checkout or Financial Core call is wired
for this new scope. An upstream ACTIVE channel is not a BNPL participation status.

The DB change updates the canonical **pre-release** schema and all matching
repository fingerprints. It is additive and does not run against existing
environments. Verify it on a disposable database; never reset the working
database. Freeze the baseline at first Production release and use incremental
migrations thereafter.

## Agreement draft scope and compatibility

The existing Agreement table holds internal Merchant Master and Acceptance
Point Commercial Annex drafts. An Annex must point to a durable Acceptance
Point for the same Merchant profile, and to an exact Merchant Master row of
that same Merchant. A legacy cooperation agreement, guarantee, another Annex,
or another Merchant cannot satisfy the Master FK. Two points belonging to the
same Merchant can hold independent drafts and do not share a governing slot.

The draft record is not a contractual commitment. Its point and Master
references cannot be changed; public generation rejects the new types and the
database independently prohibits moving them beyond draft, assigning a
governing timestamp, or attaching issued PDF evidence while the legal flow
is pending. Before a future issuance can use an Annex, it must lock and verify
the exact current participating point and the governing Master (including the
validity window); the structural FK alone does not establish acceptance or
effectiveness. The old Agreement type, acceptance guard and receipts remain
in force. New nullable identifiers are omitted from legacy serialized data.

## Agreement artifact provenance

The immutable PDF reservation binds an Annex to its exact Acceptance Point
and Merchant Master. Recovery rejects a reserved artifact if either reference
differs and never re-renders over that artifact. The new identifiers are
omitted in legacy reservations, so their artifact fingerprints stay unchanged.

Artifact integrity is separate from authorization. The internal Master command
can issue a PDF to pending acknowledgment. Only an explicit action in the
owning Merchant-wide workspace records a V1 consent in an append-only receipt,
with the exact template version, PDF digest, authenticated actor and time.
Only the verified individual contracting party can acknowledge the Master or
Annex. A different workspace member cannot accept even with the accept
permission. BNPL also refreshes Merchant legal facts before a new Master
receipt; a retry only returns its already-recorded acknowledgment.
The same command returns the original receipt; it does not edit the PDF, create
formal signing evidence, or activate the Master. An independent administrator can govern the Master in Development after
verifying the receipt and live legal attribution. The Annex remains draft-only.

### Development HTTP flow

1. An authorized administrator calls `POST /api/v1/admin/master-agreements/issue`
   with `external_merchant_id`, `application_id`, `expected_draft_revision`, `template_code` and an
   `Idempotency-Key`. The draft must be sealed. The service renders and stores
   the actual Gotenberg PDF; this is not the preview route.
2. With the verified Merchant-wide workspace and agreement read permission,
   call `GET /api/v1/merchant/master-agreements` and follow the returned
   `document_path` to download the stored bytes. Keep the listed template
   ID, version and document SHA-256 for acknowledgment.
3. With the agreement accept permission and the same workspace, call
   `POST /api/v1/merchant/master-agreements/{agreement_id}/accept` with
   `accepted: true`, `template_id`, `template_version`, `document_sha256`
   and a new `Idempotency-Key`. Reusing that key for the same action returns
   the original receipt. Issuance alone never records acknowledgment.
4. A different authorized administrator calls
   `POST /api/v1/admin/master-agreements/{agreement_id}/activate` with
   `consent_command_id` and a new `Idempotency-Key`. BNPL checks the live
   contracting party, exact PDF, agreement scope and the immutable receipt.
   The activation decision governs only the Master; it does not admit a
   purchase or authorize any Annex.

Use synthetic fixtures in Development. The receipt is genuine BNPL evidence
of the test action, not legacy formal signing or a Checkout approval.
Only the separate activation decision makes the test Master governing.
The new routes are absent from Production.

## Point participation history

The original Merchant source observation and BNPL governed participation history
remain separate. An initial application that has never reached active belongs
to application review, not operational suspension. A merchant voluntary pause
can return to pending readiness only; an administrative restriction requires
an approved review for its exact generation. Termination is terminal.

The current lifecycle derives from the latest immutable event with a required
Decision reference. Decision records who/why, the specialized event records
the transition and revision, the channel hold records effective administrative
scope, and its review records the request and one immutable resolution. Admin
approval and system reactivation are separate Decisions. These writes share a
transaction and merchant fence. An open administrative hold is unique for the
owner and channel, regardless of Point destination revision. New holds carry
monotonic generation; a release of an earlier hold cannot release a new one.
An active historical sibling on that channel cannot reuse its old activation
generation to authorize a new purchase. Different channel identities are
unaffected. Link publication needs current activation evidence.

Merchant and Admin read exact history and review outcomes; only Admin can see
internal reasons and identities. Admin can filter the review queue by exact
owner, channel, point, review and status with keyset pagination. The same
registration and Gateway behavior apply to Development and Production.

Financial dispatch uses the existing journal/attempt fence and exact published
Point claim. A new dispatch after a committed restriction is denied. Exact
historical dispatch recovery and late results remain valid; the remote call and
the PostgreSQL transaction are not asserted to be atomic. Suspension does not
automatically cancel a recognized purchase.

## Point commercial qualification

The existing Policy Maker families `merchant_commission` and
`merchant_settlement` recognize the internal `merchant_acceptance_point`
scope. A scope must name a stored point. The point selector rejects global and
merchant-wide matches; the legacy merchant selector does not supply a point
scope and retains its existing fallbacks. Exact policy revisions and selection
provenance come from the existing family revision fence and evaluator.

The commercial check requires the exact effective Annex and its effective
Master, a published exact plan version and approved plan and Payment Link
channel outcomes for the same point. Commission can vary inside the accepted
range; the accepted relative settlement schedule must still match. A sibling
point, different plan version, changed schedule or missing explicit point
policy does not inherit authority. This check only evaluates new terms.
It does not re-evaluate historical settlement, create eligibility records,
activate a point or make outletless checkout available yet.

## Payment Link source boundary

The pre-release schema can bind a link version to exactly one source: either
an Outlet with its external ID, or an online Acceptance Point without either
Outlet ID. The point reference must match both Merchant identifiers, and the
root and each rotation must identify the same point. Lifecycle updates cannot
change the source; a different material sales destination requires a new root.

The existing Outlet-scoped repository cannot resolve, display, rotate, or
retire a point-backed link. This holds even for an all-outlets workspace.
The baseline now also ties an internal point-attributed checkout record to
the exact link version, Merchant profile and Acceptance Point. A point row is
unavailable. It can bind only its own exact Decision and Contract and cannot
enter public confirmation or dispatch payment to Financial Core.
The existing Outlet checkout repository does not read or advance point rows.
The internal Payment Link preparation command now creates a version 1 root
under the Merchant lifecycle lock using the exact Acceptance Point and both
Merchant identifiers. A retry with the same Merchant and key replays only
the same point's root; a different point cannot reuse that key. A suspended
or terminated point cannot prepare or rotate a link. Rotation keeps the
same source and logical root, applies the usual grace period, and replays
only the same active version. Revocation can still invalidate the exact root
after suspension without touching an originated checkout or an Outlet link.
Neither the command results nor the outlet-facing repository expose the token.
The authenticated internal start command can resolve a bearer link directly
to its point version, with no client-supplied Merchant, Outlet or customer
profile ID. It uses fresh Customer Reference evidence and checks that it matches
the local Subject, Customer and verified legal person while the profile is
locked. The write rechecks the exact link under the Merchant lifecycle lock.
It returns source identifiers only, never either bearer token.
Preparation does not authorize public issuance or operational checkout;
those paths require point-specific activation and commitment evidence.

## Point checkout offer evidence

The point commercial verifier can build an internal offer freeze from trusted
source rows and exact governing facts. The evidence binds the checkout,
customer, evaluation generation, point, link version, accepted Master and
Annex artifacts, published plan, and evaluated commission and settlement
policies. Replacing a source, document, or policy does not replay the same
offer. Settlement schedule data is copied rather than referenced through a
mutable slice.

An internal transaction can lock the point source only when the stored
checkout, customer, generation, Merchant, point and exact link version all
match. It also checks the latest local point lifecycle and locks the exact
link version before testing usability. The point lifecycle writer shares
the Merchant fence, so a stopped point cannot pass on a stale read after
the writer commits. This read is isolated from ordinary Outlet checkout
and never transitions the checkout to an operational state.

The internal first-commitment preflight reuses the Customer subject trust
contract to check the original customer and person binding, then reads the
exact Merchant Sales Channel. Revoked buyer verification and channel
retirement are independent reasons to refuse a new commitment; an unavailable
dependency is not revocation. No fresh evidence is required to reconcile an
already-originated payment.

The transaction-side legal checker matches the exact Master and Annex
artifacts frozen in the offer against two distinct, immutable V1 consent
commands. It verifies the exact template, PDF digest, authenticated identity
and agreement scope. Only the verified individual contracting party can
acknowledge either document. A Master acknowledgment cannot be reused as
an Annex acknowledgment, and neither agreement uses legacy formal signature
acceptances. A separate administrator decision activates each agreement in
Development; the agreement activation does not activate the sales point.

The internal checkout preflight combines the stored session generation,
exact point and link version, the governing documents and both consents,
the approved plan version, and current point-specific Policy Maker terms.
Revocation blocks new evidence even if the Annex and link remain valid.
The internal checkout preparation command persists an outlet-free Checkout
Session with the exact prepared link version and verified customer. It
generates its own return URL, rejects replacing the source or amount for
the same command, and returns no checkout bearer token. The isolated test
exercises that writer and confirms the session stays unavailable even after
its own Decision and Contract are linked. Separately, the internal
decision binder records an evaluated allocation and the original checkout
generation in the same transaction.
The contract repository inherits the exact checkout from that Decision.
Composite foreign keys permit the internal Checkout to link only the exact
decision generation and the corresponding contract, instead of rejecting
all attribution for an outlet-free Checkout. PostgreSQL rejects a different source, customer, plan, consent or contract
financial snapshot. Point commercial quotes use both current policy
assignments for the exact Acceptance Point and the accepted Annex, without
falling back to the Merchant-wide quote path. Historical replay uses the
pinned commission and relative settlement plan, not today's policy. Point activation, public offer evaluation and live
purchase entry points are not enabled by this storage step. Financial
Core's current merchant-entitlement and settlement contracts do not expose a read-only
pre-sale verification of the destination and its readiness for a point.
The application must not infer availability from an outlet, merchant-wide
defaults, or a previous settlement. Existing obligations are unaffected.

## Internal point credit evaluation

The prepared Checkout can now be assessed without resolving an Outlet. The
internal evaluator refreshes the buyer through Customer Reference outside
the transaction, then compares the verified account/person to the exact
Checkout customer. It resolves the existing owner/group checkout policy,
allows only the plan already pinned by the active Annex and current point
eligibility, and runs the same financing and Shared Credit gates used for
Outlet checkout. Outlet absence is not a reason for denial when the trusted
source is a valid Acceptance Point. A pending Merchant still cannot obtain
approval. The assessment itself writes nothing. A separate internal command
can persist that evaluated result, allocation, and exact decision source in
one transaction, reusing the normal audit and installment writers. A denied
decision may be replayed as history but cannot produce a contract. This still
does not create a payment attempt or enable public purchase admission.

## Internal point contract review

The internal contract review checks fresh Customer and sales-channel evidence
outside the transaction. Under the checkout and Shared Credit fences, it
checks the exact historical Decision policy, accepted plan and documents,
offered installments and current account capacity. A denied decision cannot
be reviewed as a contract and no Payment Attempt or Contract is written by
review. The internal preparation command reuses those checks in the same transaction
that writes the contract, the frozen point quote, the installment links, and
the exact checkout binding. A cash-based plan also writes its first local
payment attempt; a merchant-funded plan does not. A failure rolls back the
whole commitment. Repeating preparation for the same pending source does not
create a second contract or attempt.

The internal commitment entry point now resolves the real BNPL credit decision
from the checkout generation and authenticated buyer. It passes only an
approved or conditional decision to contract preparation; the caller cannot
supply a Decision ID. A denied decision is returned without requesting
financial readiness. Isolated checkout tests use synthetic Merchant/account
state, but exercise the actual decision, offer, and contract writers.

The internal resume entry point checks durable progress first using the exact
authenticated buyer, checkout generation, point, link version, and credit
kind. A committed contract or denial can be recovered after link revocation or
a provider outage. Recovery reveals only the recorded decision and contract
status. An unfinished preparation still runs all current admission checks;
it never starts a financial operation from the recovered state.

No public route invokes this command. It requires an authoritative readiness
check for the exact point and channel, with no runtime implementation yet.
Local preparation and a frozen quote are not authorization to dispatch
payment or record merchant entitlement. Those still require point-specific
public confirmation and Financial Core admission.

### Financial Core destination binding

The internal contract preparation reads Financial Core readiness by external
Merchant ID, separately from the exact Merchant sales-channel check and
before opening the write transaction. An absent, incomplete or future-dated
observation cannot authorize preparation. The first successful preparation
attaches the payout destination ID, version and observation time to the
checkout in the same transaction as the contract binding. PostgreSQL rejects
partial bindings and later substitution. Durable recovery returns that
original pair without asking providers for current readiness.

The observation is not a reservation. Operational dispatch remains closed
until the official Financial Core wire contracts are imported and the same
frozen pair can be sent when recording the entitlement and requesting
settlement. A provider rejection of that pair must not trigger rebinding or
selection of a replacement destination.

## Draft progress before submission

Merchant participation owns a private draft per external Merchant, even when
the first local MerchantProfile does not exist. Opening again resumes the same
draft. Reads, opening and selection use the verified merchant-wide Workspace
and existing authorization/command receipt patterns. Selection uses trusted
Merchant evidence already fetched outside the transaction. An outdated draft
revision or ownership mismatch is rejected by the write path.

This is saved progress, not a submitted participation request. It does not
create a profile or point, issue or accept an agreement, fetch an external
provider inside the transaction, or allow new credit. The internal seal requires explicit supported merchant type and complete registration facts,
independent of physical outlet presence, and the same active channel and material
destination as the exact selected draft revision. Missing/unknown merchant type or registration remains ineligible; unknown outlet presence is not an eligibility failure. A display-only version change does not replace the destination.
The sealed snapshot and revision are immutable under the Runtime role. This
seal preserves the submission evidence; it does not enter the legacy Outlet
review flow. The earlier Development-only restriction described here was superseded by route parity in both build profiles.

Development uses the verified merchant-wide workspace and
`bnpl:merchant:participations:submit:merchant` for these operations:

| Method | Path | Input |
| --- | --- | --- |
| POST | `/api/v1/merchant/onboarding/draft` | Opens or resumes the draft; `Idempotency-Key` UUID. |
| GET | `/api/v1/merchant/onboarding/draft` | Reads the current workspace draft. |
| PUT | `/api/v1/merchant/onboarding/draft/sales-channel` | `application_id`, `expected_revision`, `sales_channel_id`; `Idempotency-Key` UUID. |
| POST | `/api/v1/merchant/onboarding/draft/seal` | `application_id`, `expected_revision`; `Idempotency-Key` UUID. |

The client sends only intent. BNPL reads the exact channel and registration
facts from the Merchant Reference provider outside the write transaction.
Unknown facts, unavailable providers and changed destinations never seal a
draft. A successful retry returns the saved result even when Merchant is
unavailable. The response does not contain provider snapshots, actor IDs or
an approval.

In Development an operator with `bnpl:merchant:participations:manage:any`
can call `POST /api/v1/admin/merchant/onboarding/acceptance-points/bind` with
`external_merchant_id`, `application_id`, `expected_draft_revision` and a command UUID in
`Idempotency-Key`. BNPL refreshes the selected channel, checks the exact
sealed destination and binds it under the existing Merchant profile lock.
The result is `pending_readiness`, never active. A replay returns the
original point. No Outlet, terms approval, agreement or settlement is created.

## Remaining end-to-end gates

1. Confirm real Development workload access to the exact Merchant channel,
   verified contracting-person evidence and initial registration facts. For
   Merchant-side management, the Gateway must resolve selected workspace
   authority rather than accepting a browser-provided scope.
2. Establish a Financial Core pre-sale contract for the exact Merchant and
   settlement destination revision. Settlement execution and status for an
   accepted instruction are not readiness evidence. Missing or unavailable
   readiness must not turn into approval.
3. Connect point activation and authorized Payment Link delivery to public
   Checkout confirmation and Financial Core fulfillment. The internal path
   already makes the credit decision, prepares the exact contract, and
   recovers committed preparation, but it does not create a public
   confirmation attempt or dispatch payment. Preserve the existing
   authority for already-dispatched and historical POS operations.
4. In Development, exercise a genuine social-only Merchant from verified
   onboarding through Master/Annex issuance and consent, then test the exact
   Payment Link, checkout, Financial Core execution and reconciliation.
   Isolated fixture passes establish BNPL behavior, not provider readiness.

## Operator tools and observability

The existing authorized Agreement Template Admin endpoints can manage,
publish and activate versions for Merchant Master and Point Annex templates.
Publishing a template is independent of issuing any legal agreement. It
does not record consent, make a point ready, or open Checkout.

The existing trusted admin gateway is the entry point:

| Method and path | Permission | Result |
| --- | --- | --- |
| `POST /api/v1/admin/agreement-templates/preview` | `bnpl:agreements:manage:any` | Downloads a synthetic, non-authoritative PDF marked "NOT FOR SIGNING". No agreement, accepted hash or storage pointer is created. |
| `GET /api/v1/admin/agreements/{agreement_id}/artifact-inspection` | `bnpl:agreements:read:any` | Returns the status of the exact agreement. The optional RFC3339 `older_than` cutoff flags older reservations; it does not expire or delete them. |

Inspection can distinguish an unreserved draft, a missing reserved PDF, a
verified reserved PDF, a missing issued PDF, a verified issued PDF, a hash
mismatch and other inconsistent artifact facts. A verified reservation is
not an issued agreement. Use the existing authorized retry with the **same**
generation command for a recoverable reservation. Do not repair mismatches
by replacing PDFs or editing the recorded hash. Inspection checks one known
agreement ID; it cannot enumerate orphaned objects or prove the whole storage
bucket is consistent.

### Development dashboard starting points

Use the existing BNPL access logger and Central Alloy pipeline. Known Gin
route templates, not raw URLs or IDs, are suitable dimensions. The two
operator tool paths bypass raw Development HTTP debug capture; ordinary
structured access logs remain available. Prometheus business counters, these
log-derived request counts and Financial Core settlement records are separate
sources and must not be interpreted interchangeably.

Count operator calls and HTTP failures by route and status:

```logql
sum by (route, status) (
  count_over_time(
    {service="bnpl-service", application_env="development"}
    |= "http request completed"
    | json route="[\"http.route\"]", status="[\"http.status_code\"]"
    | route=~"/api/v1/admin/agreement-templates/preview|/api/v1/admin/agreements/:agreement_id/artifact-inspection"
    | __error__=""
    [5m]
  )
)
```

The same access-log view can show the existing Merchant participation,
agreement and Payment Link request families. It counts HTTP calls, not
agreements, point activations or successful sales; retries and authorization
denials are requests too. The outlet-free activation, Sales Channel failure
and purchase paths do not yet have verified live metrics. Do not infer their
health from the existing Outlet routes.

For dispatch and reconciliation, inspect the existing bounded batch events:

```logql
{service="bnpl-service", application_env="development"}
|~ "merchant settlement execution (completed|failed)|merchant settlement not supported by financial core"
| json
```

Check `unresolved_count`, `mismatched_count` and `manual_review_count` on
completion records. These are batch observations, not proof that any
particular instruction settled; confirm Financial Core's authoritative
status before taking action. Correlate requests in Explore using structured
`trace_id`, `request_id` and `correlation_id`; never promote them to index
or metric labels. Do not add document content, legal identifiers, account
details, JWTs, link tokens or financial instruction IDs to dashboard labels.


### Historical Wizard projection (earlier development revision)

`GET /api/v1/merchant/onboarding/status` is restricted to an authenticated
`ALL_OUTLETS` merchant with the participation-read grant. It returns historical
activation and publication progress, including `onboarding_complete` independent of publication, separately
from each Point's current lifecycle and publication counts. `payment_links`
counts distinct root IDs: prepared/internal, ever published, and currently
usable publications. Usability requires the same current active lifecycle
revision, `valid_from <= now`, and an active version or a retiring version
strictly before its deadline. A different Point, a different merchant, an
internal prepared link, or a stale activation revision never contributes to
that Point's usable count. The grouped aggregates share the existing single
merchant-scoped MVCC snapshot and expose no public token or FC destination ID.

For the sealed draft's selected active Point, a scoped commercial/legal policy
observation can refresh the existing monotonic Merchant reference-version
fence; issuance capability additionally requires the management permission.
For a currently usable publication, the configured official FC readiness
reader performs at most one read outside any transaction. Only a valid current
observation matching the activation's pinned ID/version makes source purchase
availability ready. Disabled, failed, malformed, stale, or changed destination
observations never grant authority, nor regress historical onboarding. Link
issuance is independent of FC availability. This endpoint neither reserves
credit nor starts a financial command; buyer eligibility and all provider
admission checks are revalidated at Confirm. The Production route remains
unregistered.
