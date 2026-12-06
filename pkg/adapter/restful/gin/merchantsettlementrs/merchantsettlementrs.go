// Package merchantsettlementrs exposes read-only merchant commission and
// settlement plan HTTP routes for administrators and the merchant panel.
//
// Handlers map gateway-authenticated requests to the merchantsettlementuc
// Reader and serialize responses for the Gin REST API. Merchant routes are
// scoped to contracts of the authenticated merchant workspace.
package merchantsettlementrs
