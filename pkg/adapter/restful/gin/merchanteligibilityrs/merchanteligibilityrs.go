// Package merchanteligibilityrs exposes the HTTP routes of merchant financing
// plan and purchase channel eligibilities.
//
// Merchants request and read their own eligibilities under
// /api/v1/merchant/financing-eligibilities and
// /api/v1/merchant/purchase-channel-eligibilities. Administrators approve,
// reject, suspend, and revoke them under /api/v1/admin/merchant/... Each
// administrator decision records an immutable Decision and is idempotent
// through a required command id. The merchant identity always comes from the
// trusted gateway authentication context.
package merchanteligibilityrs
