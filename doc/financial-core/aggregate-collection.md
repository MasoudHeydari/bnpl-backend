# Aggregate cash collection and atomic installment settlement

BNPL selects the customer's recognized obligations and freezes the exact
CollectionPayment V10 snapshot. FC is the authority for payment intent, provider
outcome, accounting, allocation and receipt. The official
`parstis.financial.collectionpayment.v1.CollectionPaymentService` accepts a
stable `bnpl_repayment_batch` source and explicit Item, Component and Allocation
identities. Purchase upfront remains a separate CheckoutPayment operation.

The normal principal-only rule is resolved by
`repaymentbatchuc.PrincipalFinancialInstructionsResolver` in actual bootstrap:
`bnpl.principal.receivable_recovery`, version `1`, using the recognized contract
entitlement as FinancialClaimID, EntitlementReference and RecognitionReference.
FundingShares are empty and FundingShareID is absent; no artificial funder is
invented. Customer-payable charges require their own approved financial allocation
authority; the principal resolver fails closed rather than ignoring them.

Single installment, selected consecutive installments, and Pay Next Month
use the same durable batch and claim pipeline. The single entry retains server
priority and channel; group selection retains the all-overdue rule. The browser
supplies installment IDs, not economic components. The claim transaction
revalidates ownership, exact economics, outstanding principal, charges and prior
unresolved payments; no external RPC runs inside it. The existing single API
returns a local collection ID, not a fabricated legacy attempt.

Prepare commits the immutable acceptance fingerprint, times and snapshot revision.
Get/Start observations must carry a positive monotonic aggregate revision distinct
from the snapshot. The first Start command binds one immutable key, provider and
return URLs. Unknown or rejected outcomes retain claims; only authoritative
never-bound evidence and FC release receipt authorize release. Exact recovery
preserves the original source and key; no automatic legacy fallback. A definite
operational refusal waits for repair and explicit exact retry; timeout is not
evidence of absence. FC candidate Start readiness remains an external gate.

FC's SUCCEEDED + POSTED and exact receipt/allocations are required for local
success. Validate every allocation and posting reference; provider payment alone
does not mark Paid. A historical primary receipt can win after a technical
replacement without falsely marking the replacement successful. BNPL commits
the verified settlement, per-installment financial effects, exposure release and
claim release atomically. Conflicting definitive receipts are retained as
`financial_evidence_conflict`, never silently applied again. Only principal
changes financed exposure.

Customer GET /installments exposes unresolved claims; GET /payments returns
finalized legacy attempts and actual committed Collection allocations with local
receipt/collection IDs. Neither exposes provider identities. See the existing
[English](../frontend/bnpl-frontend.en.md) and
[Persian](../frontend/bnpl-frontend.fa.md) frontend documentation.

Paid is permanently closed. No residual-charge/charge-only repayment is supported.
Historical paid-with-outstanding-charge records are integrity findings, reported
read-only and requiring explicit reconciliation; no second payment or silent
historical rewrite is manufactured. Full rule, migration, locking and verification
contracts are in [database-invariants.md](../architecture/database-invariants.md).

Zero, negative and invalid economics have explicit safe lifecycle handling. New
incompatible issuance is blocked, existing obligations retain history/exposure,
automatic wrongful default/communication is suppressed, and precise reconciliation
blockers are exposed. The existing generic ReverseMerchantEntitlement RPC has
reversal economics; a safe funded noncash write-off/application contract preserving
merchant economics is not confirmed by the current BNPL integration. No unsupported
RPC or guessed financial success is introduced.
