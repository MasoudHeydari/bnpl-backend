# Project development rules for engineers and AI agents

## Purpose and ownership

`doc/ai/` is the tracked source for reusable software engineering and
AI-agent development instructions: how to structure code, manage
dependencies/transactions, map requests, handle errors, preserve contracts,
write tests and validate changes. These rules apply regardless of the domain.

Keep coding conventions, Clean Architecture, dependency direction, package and
repository patterns, technical idempotency/locking/recovery, external adapter
design, error/context/logging/observability, test/mocking/generation, build and
database development conventions, and agent/commit workflows here or linked to
their existing tracked technical ADRs.

**Do not place product policy, domain lifecycle or financial/eligibility rules,
external business contracts, backlog/deferred features, environment status or
frontend usage guides here.** Example domain identifiers may illustrate a
general technical rule, but the specialized documents below own their meaning.
New business decisions and deferred capabilities must always be recorded in
their owning domain or coordination document, never independently in
`doc/ai/`.

## Read before implementation

1. Read this index, [development rules](development-rules.md), and the applicable
   tracked architecture/ADRs and domain references below.
2. Read [UseCase development rules](usecase-development-rules.md) for Core structure, DI, queryer binding, error placement and architecture checks.
3. Read [REST resource architecture](rest-resource-architecture.md) for HTTP
   changes: handler/DTO/error placement, dependency boundaries, strict binding and
   enforcement tests.
4. Read repository `AGENTS.md` and applicable `.cursor/rules/` if available;
   local editor instructions may be ignored by Git. Durable technical
   conventions must remain accessible in tracked documentation.
5. Use Graphify and inspect existing implementation, relevant tests and
   exact contracts before choosing a change. Follow the established project
   and user scope, verification, generation and Git workflow.

## Domain and operational references (not duplicated here)

| Subject | Owning document(s) |
| --- | --- |
| Overall architecture, ADRs, identity and layer boundaries | [Architecture](../architecture.md), [ADRs](../adr/) |
| Checkout, Confirm, payment retry, OTP and verification timeout | [Checkout architecture EN](../architecture/checkout-architecture.md), [FA](../architecture/checkout-architecture.fa.md) |
| Payment Link / Point | [Payment Link EN](../architecture/payment-link.md), [FA](../architecture/payment-link.fa.md) |
| Credit allocation, identity evidence, exposure and scope | [Credit allocation](../credit-allocation.md), [credit architecture](../architecture/credit-architecture.md), [credit scope lifecycle](../architecture/credit-scope-lifecycle.md) |
| Contracts, agreements and Merchant onboarding | [Agreement generation EN](../architecture/agreement-generation-v1.md), [FA](../architecture/agreement-generation-v1.fa.md), [Merchant participation agreements](../architecture/merchant-participation-agreements.md), [Merchant onboarding](../architecture/merchant-onboarding-v1.md) |
| Decision/policy and financing plans | [Decision](../architecture/decision-architecture.md), [Policy Maker](../architecture/policy-maker.md), [financing plan](../architecture/financing-plan.md) |
| Fees, settlement and Financial Core | [Fees and settlement EN](../architecture/fees-and-settlement.md), [FA](../architecture/fees-and-settlement.fa.md), [FC integration](../integration/financial-core/merchant-settlement-contract.md), [FC coordination](../coordination/financial-core/) |
| Collections and installment repayment evidence | [Collections](../collections/), [collections correctness verification](../collections-correctness-verification.md), [payment ownership ADR](../adr/0016-bnpl-payment-attempt-ownership.md) |
| Business partners and organizational guarantee | [Business partner integration](../architecture/business-partner-integration.md), [organizational guarantee capacity](../architecture/organizational-guarantee-capacity.md) |
| API/partner/frontend/integration contracts | [API](../api.md), [integration](../integration/), [frontend](../frontend/) |
| Database, schema and runtime operations | [Database](../database.md), [database invariants](../architecture/database-invariants.md), [operations](../operations.md), [configuration](../configuration.md), [security](../security.md) |
| Local tooling and fake providers | [Local development](../local-development/), [Cursor RTL troubleshooting](../local-development/cursor/cursor-rtl-permission-denied.md), [fake providers](../development/external-fake-providers.md) |
| Deferred work, external dependencies and evidence | [Coordination](../coordination/), [delivery reports](../delivery/) |

## Maintain the documentation

Use the existing domain or technical document as the single source of truth.
Do not duplicate business policy in AI instructions; link to its owner instead.
Keep corresponding Persian/English domain sections aligned, correct all incoming
and outgoing links when moving a file, and update this and the root index.
Local AGENTS/Cursor rules may point to tracked documents; never force-add
ignored personal files. Retain historical test evidence and qualify stale
capability statements rather than treating historical results as current proof.
No documentation rearrangement authorizes a change of executable behavior,
business/financial policy or public contracts.
