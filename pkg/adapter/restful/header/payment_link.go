package header

const (
	// InternalPaymentLinkClientIP is the gateway-injected client address used
	// as an optional secondary public resolve rate-limit key. Envoy must strip
	// caller-supplied copies before injecting DOWNSTREAM_REMOTE_ADDRESS.
	InternalPaymentLinkClientIP = "x-internal-payment-link-client-ip"

	// InternalPaymentLinkProxyProof is the gateway-injected shared proof that
	// authenticates InternalPaymentLinkClientIP. BNPL ignores the client IP
	// header unless this matches the configured trusted proxy proof.
	InternalPaymentLinkProxyProof = "x-internal-payment-link-proxy-proof"
)
