# Agreement issuance and financial terms

A generation request proposes an existing counterparty, template, required
signature count, effective period, and either a guarantee amount or a
merchant plan/channel selection. It cannot supply legal Party or commercial
Terms JSON. For a Merchant cooperation agreement BNPL resolves its internal
profile, reads the current commercial Merchant, and calls the separate Legal
Reference with the exact authoritative contracting Subject. Legal evidence,
timestamps, the typed Merchant/Subject pair and the opaque equality-only
revision belong to the protected immutable snapshot. The independent
commercial version is not a legal revision. Identity Organization and
deployment issuer facts keep their existing revision semantics.

The authorized document workflow can render the verified facts. Normal
merchant and administrative list/detail API payloads do not serialize the
protected Merchant legal evidence. No operator JWT supplies the merchant's
legal identity or confers signing authority.

The issuer identity is supplied only by the deployment: set
`BNPL_AGREEMENT_ISSUER_ID`, `BNPL_AGREEMENT_ISSUER_LEGAL_NAME`,
`BNPL_AGREEMENT_ISSUER_REGISTRATION_ID`, and a positive
`BNPL_AGREEMENT_ISSUER_REVISION` on the BNPL service after verifying the
issuing corporate entity. Increment the revision when the verified issuer
facts change. Do not derive these fields from a request or a trade name.
Missing/invalid settings prevent new issuance but do not block historical
reads or pre-existing obligations.

Merchant generation selects active plans and published plan versions from
BNPL. The managed evaluator resolves commission per plan/channel and the
relative Jalali settlement schedule per plan. If both commission bounds are
absent, the contract fixes the rate evaluated at issuance. If both are
supplied, the current rate must be inside the proposed range, and only that
range is accepted. The authorized plan, repayment schedule, purchase
channels, amount/currency facts, policy provenance, and issuer and party
identities appear in the mandatory authoritative appendix of the PDF.
Commerce configuration remains in Policy Maker; an accepted legal document
limits it rather than creating another policy registry. Ordinary merchant
eligibility checks still apply.

A materially equivalent published revision can satisfy the commercial
agreement; a changed repayment schedule cannot. At origination, currently
resolved commission/settlement must fit the signed terms. A subsequent
withdrawal or incompatible policy must not overwrite earlier financial
obligations. The merchant activation quote can use the same previously
accepted historical policy versions if current configuration no longer fits.
Already pinned quotes and Financial Core outcomes still use the existing
financial replay path and are not re-quoted.

## Generation and recovery

1. After the authenticated actor and normalized intent are fingerprinted,
   check the shared command receipt and any previous reservation. Fresh
   generation obtains authoritative legal identity outside the DB transaction.
2. Under the command, party and template locks, create one unissued durable
   draft with immutable material terms and the exact published version.
3. Release the connection. Re-read Merchant legal evidence for every pending
   reservation before rendering. Render the exact draft and write the object at
   `agreements/<agreement-id>/issued.pdf` with `PutIfAbsent`. A matching
   already-stored object is authoritative for a retry. Read its bounded
   content, verify PDF framing, hash and snapshot digest, and never overwrite.
4. Re-read Merchant and legal facts after render/storage and before entering
   the final transaction. Under the command lock, fence the current local
   Merchant version and attribution, lock the draft row, and recheck the
   immutable snapshot. Only then attach the PDF and move to pending acceptance. Persist the first successful command receipt in that same
   transaction. Document generation is not an eligibility Decision.

A crash after creation or upload leaves a durable unissued draft identifying
at most one artifact. Resume with the original actor, command ID and intent.
A different intent is a conflict. An unissued draft whose subject or legal
evidence changed is not rewritten or reused for issuance; reconcile the legal
party and use a new reviewed command when appropriate. A completed command
replays without demanding a new authoritative read. The immutable object's key remains tied
to the reservation even if committing the finalization fails; a retry
reattaches that same validated object without a new render. The runtime does
not delete agreement blobs automatically. Do not configure a bucket lifecycle
rule that deletes the agreement prefix. Repeatedly failed/abandoned drafts
must be inspected via their reservation; cleanup tooling for permanently
abandoned drafts is not shipped and no deletion of accepted or referenced
documents is authorized. The PDF hash evidences exact document bytes; it is
not a qualified digital signature or a guarantee of legal enforceability.


## Non-destructive operational cleanup design

The v1 runtime deliberately retains unissued drafts and never deletes legal
objects. An operator inventory can classify an object whose immutable name
has no matching reserved Agreement as an orphan candidate. Never use object
age alone: a failed finalize and an unfinished render both have a matching
draft and may safely resume with the original command. A future sweeper must
work under the generation lock, recheck the current authoritative reservation,
all issued document references and retention/hold approvals, and emit an
auditable deletion decision before any provider Delete. No bucket prefix
expiration or sweeper is enabled in this release.
