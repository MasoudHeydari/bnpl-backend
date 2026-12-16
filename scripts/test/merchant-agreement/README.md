# Merchant agreement and signing authority

Configure the [local test target](../README.md#local-test-target) and copy this suite's
`.env.example` to `.env`. The file is resolved beside the script, regardless of
working directory. Use `--env-file PATH` to override it. Configuration precedence
is CLI, process environment, suite file, then safe defaults.

`./scripts/test/merchant-agreement/run_agreement_flow.sh --help`

`./scripts/test/merchant-agreement/run_signing_authority_flow.sh --help`

Publish a new template separately from generating the agreement:
create-template → create-version → publish-template → activate-template →
generate. Use agreement type `merchant_cooperation`, exact merchant
profile, plan IDs and channel values for `merchant_terms`, and actual
reviewed template HTML. List/get the generated agreement before acceptance.
As an authorized signer, save the PDF using `document --output <new-local.pdf>`;
the tool writes a private copy, not the document contents in logs. Compare
the server digest and template version to the document being accepted, then
submit both fields and a stable command ID. Standard merchant acceptance can
make a generated document active; administrative activation is a distinct
route and still enforces its own gates.

| Operations | Route under /api/v1 | Permission |
| --- | --- | --- |
| agreement list/get template or agreement (Admin) | GET admin/agreementtemplates; GET admin/agreements; GET items and agreement/document | Maker `bnpl:agreements:read:any` |
| create-template, create-version, publish-template, activate-template, generate, activate, expire, terminate | POST corresponding admin template or agreement resource/actions | Maker/checker `bnpl:agreements:manage:any` as selected by operation |
| agreement list/get/document/accept | GET merchant/agreements and item/document; POST item/accept | Signer `bnpl:agreements:read:merchant` or `bnpl:agreements:accept:merchant`, ALL_OUTLETS |
| authority list/get/document | GET admin/signingauthorities and item/document | Maker `bnpl:signingauthorities:read:any` |
| authority submit | POST admin/signingauthorities | Maker `bnpl:signingauthorities:manage:any` |
| validate; approve/reject/revoke/expire | POST admin/signingauthorities/item/action | Validator/independent checker `bnpl:signingauthorities:review:any` |

Authority evidence must already exist: supply the actual Identity subject UUID,
party type and profile, validity/scope, and authorized supporting PDF encoded
as `evidence_pdf_base64` in a private request file. Do not reuse the agreement
PDF as evidence of authority, use invented legal details, or claim that a local
fixture is a real signature. In a synthetic test use explicitly synthetic test
documents only. The script submits unchanged evidence to BNPL and leaves
validation and independent approval to the authorized actors and API.

These wrappers only accept isolated loopback BNPL environments.
Use the [isolated direct-BNPL setup](../README.md#local-test-target) and this suite's `.env.example`.
The client constructs only the fixture actor's route-specific headers. It does not modify provider fixtures.

In an interactive terminal omit the operation to pick from the menu. For scripted
operations inspect `--help`, use `--non-interactive` with all required
parameters, and explicitly `--confirm-write` for changes. Supply body fields via
`--body-file` (a local JSON file) and path values through `--param KEY=VALUE`.
Use a separate local `--state-file` file per isolated test case if you want to reuse
returned IDs; the API remains the source of truth. Keep each write's original
body/command ID and header idempotency key unchanged on replay.
