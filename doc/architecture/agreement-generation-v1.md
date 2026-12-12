# Agreement issuance and financial terms

A generation request proposes an existing counterparty, template, required
signature count, effective period, and either a guarantee amount or a
merchant plan/channel selection. It cannot supply legal Party or commercial
Terms JSON. BNPL validates the internal party link, reads authority-owned
legal name/registration ID over the existing private Merchant Reference or
Identity Organization port, and records the reference revision. The two
additive protobuf fields are optional for existing reference consumers;
agreement issuance fails closed when either field or the revision is absent.
No new identity master is introduced in BNPL. The private contracts name the
new authority-owned fields `legal_name` and `registration_id`; upstream
providers need to populate them before real legal issuance can succeed.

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
3. Release the connection. Render the exact draft and write the object at
   `agreements/<agreement-id>/issued.pdf` with `PutIfAbsent`. A matching
   already-stored object is authoritative for a retry. Read its bounded
   content, verify PDF framing, hash and snapshot digest, and never overwrite.
4. Under the same command lock, lock the draft row, recheck reserved identity
   and immutable snapshot, attach the PDF and transition to pending
   acceptance. Persist the first successful command receipt in that same
   transaction. Document generation is not an eligibility Decision.

A crash after creation or upload leaves a durable unissued draft identifying
at most one artifact. Resume with the original actor, command ID and intent.
A different intent is a conflict. The immutable object's key remains tied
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
