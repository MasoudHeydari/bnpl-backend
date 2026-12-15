# Payment Link JWT gateway regression

Run from the checkout with Docker (Linux host networking), OpenSSL, Python 3 and PyYAML:

```bash
make -C deploy/gateway test-subject-jwt
```

The test uses the same locally available Envoy image as gateway validation
(`docker.arvancloud.ir/envoyproxy/envoy:v1.40.2`, no pull). It exercises the rendered Local
and Hamravesh public listener route, JWT verification and Lua. Transport is
changed only for the test: loopback HTTP, a temporary signing key/public JWKS,
and a stub BNPL upstream. All other upstream clusters have no endpoints.
The stub must see the verified Subject, not a supplied Subject or mobile
header. Request without a token and request with a bad token both fail closed.
This verifies Envoy behavior, not a live issuer, Customer provider, TLS deployment
or end-to-end checkout.
