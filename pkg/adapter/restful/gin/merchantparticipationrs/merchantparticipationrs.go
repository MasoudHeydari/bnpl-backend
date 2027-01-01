// Package merchantparticipationrs exposes the HTTP routes of the BNPL-owned
// merchant participation request lifecycle.
//
// Merchants submit and read their own requests under
// /api/v1/merchant/participation-requests; administrators review them under
// /api/v1/admin/merchant/participation-requests (queue, proxy submit, review, approve,
// and reject). The merchant identity always comes from the trusted gateway
// authentication context, never from a request body. Approving a request never
// activates credit sales.
package merchantparticipationrs
