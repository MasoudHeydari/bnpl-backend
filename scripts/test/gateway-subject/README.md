# Payment Link JWT and Merchant registration gateway regression

Run from the checkout with Docker (Linux host networking), OpenSSL, Python 3 and PyYAML:

```bash
make -C deploy/gateway test-subject-jwt
```

The test uses the same locally available Envoy image as gateway validation
(`docker.arvancloud.ir/envoyproxy/envoy:v1.40.2`, no pull). It exercises the rendered Local
and Hamravesh public listener route, JWT verification and Lua. Transport is
changed only for the test: loopback HTTP, a temporary signing key/public JWKS,
and a stub for the BNPL and Merchant upstreams. All other upstream clusters
have no endpoints.
The stub must see the verified Subject, not a supplied Subject or mobile
header. Request without a token and request with a bad token both fail closed.
For Merchant registration history, the stub checks the exact GET list rewrite
and unmodified pagination query, successful empty list versus Merchant 401,
and the POST resume body, idempotency key, request and response cookies,
credentialed CORS and `Cache-Control: no-store`. The exact method/path combinations do not require an Identity JWT; nearby
methods and suffixes do. The POST postal-address-suggestions check covers
the exact rewrite, unchanged case cookie and idempotency key, credentialed
CORS, and the upstream `401 registration.session_required` without a cookie.
This verifies Envoy behavior, not a live issuer, Merchant OTP/session,
TLS deployment or end-to-end checkout.

This suite is intentionally independent of the BNPL application test runners.
The wrapper loads an optional `.env` next to it, or use
`./scripts/test/gateway-subject/run_payment_link_jwt.sh --env-file /path/to/gateway.env`.
See `.env.example` for the optional local Docker socket setting. No real JWT
or Identity credentials should be added.
