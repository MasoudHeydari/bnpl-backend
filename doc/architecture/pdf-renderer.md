# PDF Renderer (provider-based)

Agreements and other legal documents render HTML to PDF through
`pkg/core/pdf.Renderer`. Selection is infrastructure-only
(`infrastructure.renderer.provider`). Use cases never branch on the provider.

## Configuration

```yaml
infrastructure:
  renderer:
    provider: ${PDF_RENDERER_PROVIDER}   # noop | gotenberg

    noop:

    gotenberg:
      base_url: ${PDF_GOTENBERG_BASE_URL}
      timeout: ${PDF_GOTENBERG_TIMEOUT}
      max_concurrent: ${PDF_GOTENBERG_MAX_CONCURRENT}
      max_body_bytes: ${PDF_GOTENBERG_MAX_BODY_BYTES}
```

| Provider | Environment | Behavior |
| --- | --- | --- |
| `noop` | Development / tests | Startup OK; `RenderHTML` → `PDF_RENDERER_UNAVAILABLE` |
| `noop` | Production | Startup failure (no silent fallback) |
| `gotenberg` | Any | Validates Gotenberg settings; talks to external convert service |
| empty / unknown | Any | Startup failure |

Gotenberg settings are validated **only** when provider is `gotenberg`.

## Errors

| Code | When |
| --- | --- |
| `PDF_RENDERER_UNAVAILABLE` | Noop (or equivalent) refuses to render; agreement must not persist a fake document |
| `SERVICE_UNAVAILABLE` | Operational failure talking to Gotenberg (timeout, non-PDF, circuit open) |

Message key: `error.pdf_renderer_unavailable`.

## Deployment

- Local: `deploy/infrastructure/local/gotenberg/`
- Hamravesh: `deploy/infrastructure/hamravesh/gotenberg/`
- Production BNPL must set `PDF_RENDERER_PROVIDER=gotenberg`
- Development may set `PDF_RENDERER_PROVIDER=noop` and omit the Gotenberg container

See ADR [0009](../adr/0009-provider-based-infrastructure-configuration.md).
