# Local Gotenberg (agreement HTML→PDF)

Pinned Chromium convert service for BNPL agreement documents. Chromium lives
**only** in this image — never in the BNPL runtime.

Upstream base (pinned, not `latest`):

`docker.arvancloud.ir/gotenberg/gotenberg:8.20.1`

The Go adapter uploads Vazirmatn Regular and Bold (SIL OFL 1.1) on every
request. Chromium uses those same faces for the body, page numbers, and
preview notice. BNPL rejects PDFs that use any other font instead of
silently accepting fallback glyphs. The image still includes the offline
fonts.

## Build and run

```sh
make -C deploy/infrastructure/local/gotenberg image
make -C deploy/infrastructure/local up
# or: make -C deploy local-images && make up
```

`make image` syncs fonts from `pkg/adapter/infrastructure/pdf/fonts` into a
local `fonts/` directory (gitignored) before `docker build`.

## Configuration

Service `.env` (from `.env.example`):

| Variable | Purpose |
| --- | --- |
| `GOTENBERG_LOCAL_IMAGE` | Local tag (`dpay-gotenberg-local:v0.1.0`) |
| `GOTENBERG_BASE_IMAGE` | Pinned upstream base |
| `GOTENBERG_PORT` | Host publish port (default `3000`) |

BNPL runtime (`.env` / `configs/runtime.yaml`):

| Variable | Example |
| --- | --- |
| `PDF_RENDERER_PROVIDER` | `gotenberg` (or `noop` in development without this container) |
| `PDF_GOTENBERG_BASE_URL` | `http://127.0.0.1:3000` (host) or `http://gotenberg:3000` (compose net) |
| `PDF_GOTENBERG_TIMEOUT` | `30s` |
| `PDF_GOTENBERG_MAX_CONCURRENT` | `2` |
| `PDF_GOTENBERG_MAX_BODY_BYTES` | `8388608` |

## Health

```sh
curl -fsS http://127.0.0.1:3000/health
```

Compose healthcheck hits the same endpoint inside the container.

## Security defaults

- `CHROMIUM_ALLOW_LIST=^file:///tmp/|^data:|^about:blank$` restricts the
  pinned 8.20.1 renderer to uploaded files and in-document data. Do not
  replace it with settings absent from that version. The BNPL adapter rejects external asset references before rendering and injects a deny-by-default CSP; do not expose this converter as an unrestricted client endpoint.
- `API_DISABLE_DOWNLOAD_FROM=true` and `WEBHOOK_DISABLE=true`
- `CHROMIUM_DISABLE_JAVASCRIPT=true`
- `LIBREOFFICE_DISABLE_ROUTES=true`
- `API_BODY_LIMIT=15MB`

No Envoy / public route is published for Gotenberg. It joins `bnpl-net` only.

## Troubleshooting

| Symptom | Check |
| --- | --- |
| BNPL fails at startup on Gotenberg config | Set `PDF_RENDERER_PROVIDER=gotenberg` and an absolute `PDF_GOTENBERG_BASE_URL` origin without path; or use `PDF_RENDERER_PROVIDER=noop` in development |
| Convert returns non-PDF / 503 | `docker compose ... logs gotenberg`; resource limits; concurrent load |
| PDF font validation fails | Make sure the pinned image is in use, and remove characters that the bundled Vazirmatn faces cannot render. Template code must not set its own font family or page margin boxes. |
| External CSS/images fail convert | Expected — CSP + local-asset allow list + `failOnResourceLoadingFailed` |
