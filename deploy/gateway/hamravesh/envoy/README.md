# Envoy standalone image

This image consumes the generated envoy.yaml. Make edits to ../../config sources (see the [Gateway README](../../README.md)), then run make -C deploy/gateway render-hamravesh from the repository root. The image target runs that renderer before docker build; an explicit Docker build uses the checked-in artifact.

Build in this directory after placing TLS files under gitignored certs/. JWT issuer/audience and gateway trust proof come from Darkoob ENV at startup; the existing entrypoint performs runtime substitution. The previous public gateway proof must be rotated. The generation and isolated validation workflow does not use or change deployed credentials.
