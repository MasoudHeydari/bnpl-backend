# Local BNPL

BNPL runs on the host with `make run` from repository root. The root application
`.env` plus `deploy/.env` configure the host binary. Place outbound mTLS files in
`certs/` (gitignored). This directory's `.env` controls image tags only.

`make image-development`, `make image-production`, `make image-dbadmin-development`
and `make image-dbadmin-production` build separate images from the shared Dockerfile.
The local development runtime target does not bake private mTLS material; mount it
explicitly if running a container. Hamravesh retains its existing development-only
certificate workflow. `make verify-docker-boundaries` checks the four built images.

Opt-in external simulations for an isolated development/test process are
documented in [Local external provider simulation](../../../doc/development/external-fake-providers.md).
They do not change the default local endpoints, credentials, or provider selection.
