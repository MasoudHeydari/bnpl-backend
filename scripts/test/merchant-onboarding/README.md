# Onboard one fresh merchant through BNPL local APIs

Configure the [local test target](../README.md#local-test-target) and copy this suite's
`.env.example` to `.env`. The file is resolved beside the script, regardless of
working directory. Use `--env-file PATH` to override it. Configuration precedence
is CLI, process environment, suite file, then safe defaults.

Run with Python 3.10+ and an [local BNPL instance](../README.md#local-test-target).
Start with the documented disposable Development seed. Configure Merchant,
Maker, Checker, Validator and Signer fixture subjects in this suite's `.env`;
Maker, Checker, Validator and Signer must be distinct. Set merchant-wide scope
with `ALL_OUTLETS` and an empty outlet ID array. No external authentication
service is required for this test; the real BNPL permission and Workspace checks still run.

```bash
mkdir -m 700 -p scripts/test/.local
scripts/test/merchant-onboarding/run_merchant_onboarding_flow.sh \
  --base-url http://127.0.0.1:7080 \
  --config scripts/test/.local/onboarding.json \
  --state-file scripts/test/.local/onboarding-state.json \
  --until preflight
```

`preflight` reads the live workspace and plan catalog; it sends no mutation.
The test only sends to the verified loopback server and never follows redirects.

## Private configuration

Create a JSON object using real (or explicitly synthetic) inputs.
Do not copy deployment credentials or invent legal evidence.

| Key | Type and meaning |
| --- | --- |
| `run_id` | New, locally generated UUID identifying this one workflow. Keep it unchanged on retry. |
| `external_merchant_id`, `external_outlet_id` | Real Merchant Service references or explicitly synthetic provider-fixture IDs. Neither is a BNPL primary key. |
| `plan_codes` | Exact catalog codes. At least one must allow initial participation. Admin-managed plans stay out of the initial request. |
| `commercial_terms_plan_code`, `channel` | One of those plan codes; explicit `online` or `pos`. |
| `policies` | Array of objects with `family`, `code`, `name`, `configuration`, optional `conditions`, `priority`, `valid_from`, and `reason`. Include `checkout`, `merchant_commission`, and `merchant_settlement`. Use the official policy DTOs, not inferred defaults. |
| `template` | Object with `code`, `name`, `html_body` for the agreed merchant cooperation template. |
| `signing_authority` | Object with `signer_subject_id`, `title`, `valid_from`, `evidence_source`, `evidence_reference`, and `evidence_pdf_base64`. Supply authentic authorized evidence for a real party. |
| `commercial_terms`, `commercial_reason` | Exact agreed commercial terms object and decision reason; see the dedicated commercial-terms flow. |

Keep configuration, document artifacts, and state under the ignored private
local directory or outside the repository. The configuration hash binds
the workflow, and the state records only allowlisted IDs and command
fingerprints. Re-run with the original config and state after interruption.
Do not edit/delete state to force progress. Review server state before
repeating a non-idempotent API that returned no confirmed response.

## Order and checkpoints

1. Read enrollment/readiness and resolve the published plan versions.
2. Submit an authorized administrator request for the explicit external
   merchant and outlet; confirm that the Merchant fixture actor sees that same
   request before Checker review and approval.
3. Create, publish, and assign the scoped Checkout, Commission and
   Settlement policies from supplied configuration.
4. Create/publish/activate the agreement template and generate the actual
   cooperation agreement. Propose, validate and approve independent
   evidence-backed signing authority. Review the canonical PDF using the
   Agreement `document` operation and verify its SHA-256 before acceptance.
5. Activate participation after its governing agreement is effective.
6. Request eligible catalog plans and approve the exact current versions;
   for admin-managed plans perform the admin approval only. Request and
   approve the explicit purchase channel.
7. Maker proposes commercial terms; Checker approves independently. The
   flow does not replace existing commercial terms. Read local readiness.
8. Optionally provision the terminal and save the one-time credential to an
   explicit new mode-0600 file. Do not print the key or rotate automatically
   on lost issuance output.

Use the same invocation with `--until readiness` or `--until terminal` and
`--credential-output scripts/test/.local/terminal-key`. Interactive mode
asks for confirmation at mutations and the reviewed agreement digest at
acceptance. In non-interactive mode add `--confirm-write` and
`--reviewed-document-sha256 <digest>` only after the signer reviews the
actual PDF. Provide the digest on the resumed command, not by altering the
bound config. The API remains the source of truth for readiness; no local
checkpoint, generated PDF, or HTTP 2xx authorizes real sales or settlement.

See the [manual-flow index](../README.md) and each subflow README for
permissions, individual routes, direct execution, and recovery procedures.


## Outletless Acceptance Point checks

The existing `run_merchant_onboarding_flow.sh` continues to exercise the legacy
outlet-backed flow. `run_point_onboarding_flow.sh` exercises the **current**
merchant-facing Point endpoints using the same suite `.env`, actor scopes and
idempotency protections. It never requires an external Outlet ID or constructs
financial terms. Use an isolated local test database and an authorized synthetic
Merchant. For each distinct mutation retain the same state file or its original
`--replay-key` UUID for an exact retry; `new` deliberately starts a new editable
application, whereas `open` resumes the current one.

```bash
# The actor/header setup is documented in .env.example beside these scripts.
P=scripts/test/merchant-onboarding/run_point_onboarding_flow.sh
S=scripts/test/.local/point-onboarding-state.json
$P open --state-file "$S" --confirm-write
$P select --application-id "$DRAFT_ID" --revision 1 --channel-id "$SALES_CHANNEL_ID" \
  --state-file "$S" --confirm-write
$P seal --application-id "$DRAFT_ID" --revision "$DRAFT_REVISION" --state-file "$S" --confirm-write
$P status --application-id "$DRAFT_ID" --state-file "$S"
$P advance --application-id "$DRAFT_ID" --state-file "$S" --confirm-write
$P document --agreement-id "$AGREEMENT_ID" --output scripts/test/.local/point-agreement.pdf
```

Read the draft ID, revision, current stage, and exact offered document metadata
from the API response. Download and actually review the PDF before accepting;
the CLI compares the PDF bytes to the supplied exact document SHA-256, then
requires the regular explicit write confirmation and appropriate merchant actor.
It does not fabricate consent.

```bash
$P accept-master --agreement-id "$AGREEMENT_ID" --template-id "$TEMPLATE_ID" \
  --template-version "$TEMPLATE_VERSION" --document-sha256 "$PDF_SHA256" \
  --reviewed-pdf scripts/test/.local/point-agreement.pdf --state-file "$S" --confirm-write
# After Master acceptance, resume and choose one or more exact offered versions.
$P advance --application-id "$DRAFT_ID" --state-file "$S" --confirm-write
$P plans --application-id "$DRAFT_ID" --plan-version-id "$PLAN_VERSION_ID" \
  --state-file "$S" --confirm-write
# Repeat --plan-version-id for additional eligible plans; never use guessed IDs.
$P advance --application-id "$DRAFT_ID" --state-file "$S" --confirm-write
# Use accept-annex for every separately reviewed Annex, with its own exact PDF/metadata.
$P activate-point --point-id "$POINT_ID" --revision "$POINT_REVISION" \
  --state-file "$S" --confirm-write
$P publish --point-id "$POINT_ID" --revision "$ACTIVATION_REVISION" \
  --plan-id "$PLAN_ID" --plan-version-id "$PLAN_VERSION_ID" \
  --state-file "$S" --token-output scripts/test/.local/point-link-token.txt --confirm-write
```

The first activation revision is 1; the initial pending lifecycle revision is
0. Obtain both from the actual wizard, not guessed constants. Publication is an
explicit operation, and its token is not emitted to shared state or printed by
this CLI. Supply a new private `--token-output` file only if you need the token.
The authenticated onboarding transport is registered in both application build profiles.
The development simulator and fake providers remain separate and development-only;
run this manual flow only against the isolated test environment described above.
The CLI does not silently execute admin review, eligibility approval, or acceptance
on behalf of the signer. For a real exception, use the authorized admin actor
with participation read/manage permissions:

```bash
$P admin-list --status review_required
$P admin-detail --application-id "$DRAFT_ID" --merchant-id "$MERCHANT_ID"
$P admin-history --application-id "$DRAFT_ID" --merchant-id "$MERCHANT_ID"
$P admin-review --application-id "$DRAFT_ID" --merchant-id "$MERCHANT_ID" \
  --revision "$REVIEW_REVISION" --decision retry --reason "Reviewed exception" \
  --state-file "$S" --confirm-write
```

Approval/retry authorizes ordinary checks, not actual activation, consent, or
financial activity. The merchant calls advance again after approval. To perform
an explicit point lifecycle action use `lifecycle` (merchant scope) or
`admin-lifecycle` (explicit `--merchant-id` and admin permission), providing
`--point-id`, exact `--revision`, `--status` (suspended, pending_readiness or
terminated), `--reason`, state/replay and confirmation. Resume moves to pending
readiness; activation and publication remain separate. Stop at unresolved steps
shown by status or advance; first-purchase validation is separate.

Offline verification: `python3 -B -m unittest discover -s scripts/test/merchant-onboarding -p 'test_point_onboarding_flow.py'`.
