# Hamravesh / Darkoob Gotenberg

Dedicated HTML→PDF service for agreement documents.

- Image: `registry.hamdocker.ir/parstis-technology/dpay-gotenberg:v0.1.0`
- Base (pinned): `docker.arvancloud.ir/gotenberg/gotenberg:8.20.1`
- Internal DNS: `gotenberg.parstis-technology-dpay-dev.svc:3000`
- **Do not** expose through Envoy or public DNS

## Build / push

```sh
make -C deploy/infrastructure/hamravesh gotenberg-image
make -C deploy/infrastructure/hamravesh gotenberg-push-to-hamravesh
```

Fonts are copied from `pkg/adapter/infrastructure/pdf/fonts` (SIL OFL 1.1) into
the image build context before `docker build`. BNPL also uploads the same
Vazirmatn Regular and Bold on each request. The body, page numbers and preview
notice use these faces. Generated PDFs with font substitution are rejected.

## Darkoob

Service is defined in `deploy/infrastructure/hamravesh/compose.yaml` under
`gotenberg`. BNPL sets:

```text
PDF_RENDERER_PROVIDER=gotenberg
PDF_GOTENBERG_BASE_URL=http://gotenberg.parstis-technology-dpay-dev.svc:3000
```

Keep the published port internal-only in the panel (same pattern as Tempo/Loki).
