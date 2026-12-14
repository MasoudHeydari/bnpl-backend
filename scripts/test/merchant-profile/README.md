# Merchant profile and authorized outlets

Run `./scripts/test/merchant-profile/run_merchant_profile_flow.sh --help`.
The `profile` and `outlets` operations use the same authorized Merchant JWT
(`BNPL_MERCHANT_JWT`) and `BNPL_BASE_URL` for the isolated gateway.

| Operation | Request | Permission |
|---|---|---|
| profile | GET /api/v1/merchant | bnpl:merchantprofile:read:merchant |
| outlets | GET /api/v1/merchant/outlets | bnpl:outlets:read:merchant |

The profile may report an unregistered merchant; outlet listing returns the
first page currently scoped to the workspace, including HTTP 200 with an
empty array. An outlet row's `outlet_id` is its external Merchant Service ID;
its separate `id` is a BNPL internal key. Use the external ID for terminal
issuance. The reported display names are projections; this script does not
mutate BNPL or Merchant Service, regardless of provider mode. Re-run reads
to resume. Optional local state may carry the external merchant ID only.

To traverse an authorized outlet list, add `--query pagination=page --query page=2`
or use the returned keyset cursor with `--query after_id=UUID` and
`--query after_created_at=TIMESTAMP`. `--query limit=20` applies to either
pagination mode. The Gateway remains responsible for the authorized scope.
