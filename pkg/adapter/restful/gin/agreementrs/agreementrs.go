// Package agreementrs exposes the HTTP routes of BNPL agreements.
//
// Administrators manage versioned agreement templates under
// /api/v1/admin/agreement-templates and generate, read, expire, and terminate
// agreements under /api/v1/admin/agreements. Merchants read and accept their
// cooperation agreements under /api/v1/merchant/agreements. Business partner
// guarantee agreements are read and accepted under
// /api/v1/admin/business-partners/{business_partner_id}/agreements.
//
// Agreement documents are the immutable PDF stored when the agreement was
// generated; they are never re-rendered. Acceptance always requires an
// approved signing authority, which the use case verifies; the HTTP layer only
// passes the authenticated subject as signer.
package agreementrs
