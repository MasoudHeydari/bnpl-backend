// Package merchantpaymentlinkuc implements merchant payment-link issuance,
// rotation, revocation, listing, and expiry.
//
// Payment links are a BNPL domain aggregate. They bind a Merchant-owned
// presence, reuse terminal-style idempotency and grace-period rotation
// patterns, and never depend on partner terminals or API keys. Public tokens
// are high entropy and must never be logged.
package merchantpaymentlinkuc
