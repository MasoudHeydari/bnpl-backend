// Package merchantparticipationuc implements the BNPL-owned merchant
// participation request lifecycle.
//
// A merchant submits a request from its authenticated panel context; the
// merchant identity always comes from the gateway AuthContext, never from the
// request body. An administrator may submit on behalf of a merchant through
// the separate AdminProxySubmit flow, which records actor_kind=admin and the
// real admin subject. Submissions are idempotent through a required command id.
//
// Administrators move a request submitted -> under_review -> approved or
// rejected. Approve and Reject record immutable Decisions with structured
// reason codes. Approving a request creates or links the BNPL merchant profile
// but never activates credit sales: activation additionally requires a valid
// cooperation agreement, approved financing and channel eligibility, and the
// local BNPL status gates.
//
// State changes optionally publish an integration notification event through
// the transactional outbox. Merchant Service acknowledgement is never
// required, and Merchant Reference lookups run outside database transactions.
package merchantparticipationuc
