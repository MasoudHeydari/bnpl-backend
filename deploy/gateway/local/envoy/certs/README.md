# Local Envoy listener TLS materials

Place the development listener certificate and private key here (never commit
the PEM files). Compose mounts this directory at `/etc/envoy/certs`.

```text
README.md
api.bnpl.test.pem
api.bnpl.test-key.pem
```

Copy from `platform-infra/envoy/certs` (or regenerate with mkcert) before
starting the local Envoy container. Include the DNS SAN `api.bnpl.test` for loopback Python flows and any additional name actually used by the local short-link host or LAN clients. Use a user-controlled development CA. See
[`doc/local-development/mkcert/README.md`](../../../../../doc/local-development/mkcert/README.md).
