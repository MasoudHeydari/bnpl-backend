# Distributed tracing — synchronous requests (phase 2)

The runtime has one configured `infrastructure.trace.provider`. `pkg/core/trace`
remains provider-neutral and its identifier contract is unchanged. The SDK and
transport instrumentation live under `pkg/adapter/infrastructure/trace/otel`.
The original ULID implementation is retained under `trace/ulid`.

| Provider | HTTP trace ID | Spans/export |
| --- | --- | --- |
| `noop` | New local ULID (ignores incoming X-Trace-Id) | Disabled |
| `ulid` | Existing X-Trace-Id or new ULID (legacy behavior) | Disabled |
| `otel` | SDK TraceID (32 hex characters) for traced requests | OTLP/gRPC |

An empty provider preserves legacy ULID behavior for existing installations.
All three providers retain ULID request IDs, UUID correlation IDs and ULID
`Generate()` for opaque event identifiers. The separate UUID generator for
UUID-backed domain entities is unchanged. `noop` still supplies audit IDs:
removing them would violate the audit-envelope contract and fail business actions.

## Configure the application

After applying the patch, resolve new OTel modules using the project's Go
version and the normal verified Go module proxy (`go mod tidy`). Run `make test-all`. Update
an existing root `.env` manually; `.env.example` is not automatically merged.
For host-based local development:

```dotenv
TRACE_PROVIDER=otel
OTEL_SERVICE_NAME=bnpl-service
OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4317
OTEL_EXPORTER_OTLP_INSECURE=true
OTEL_TRACES_SAMPLER=parentbased_always_on
OTEL_TRACES_SAMPLER_ARG=1.0
OTEL_EXPORTER_OTLP_TIMEOUT=5000
TRACE_SHUTDOWN_TIMEOUT=5s
TRACE_OTEL_TRUST_REMOTE_PARENT=false
```

Adjust the port if Alloy's `ALLOY_OTLP_GRPC_PORT` was changed. When running BNPL
inside a container, use a reachable Collector address rather than loopback.
On Hamravesh use `http://alloy.parstis-technology-dpay-dev.svc:4317` and apply the
same application environment values in the Darkoob panel. Plaintext OTLP is a
local/private-development setting; use HTTPS with a trusted certificate for
untrusted networks. Timeouts use milliseconds for the standard OTLP timeout
and Go durations for the shutdown timeout. `parentbased_traceidratio` accepts a
ratio between 0 and 1; `parentbased_always_off` is also supported. Use 100%
sampling only where traffic volume and retention justify it.

## Identity, trust and instrumentation

- One HTTP span is started before TraceID middleware. Its TraceID is mirrored
  into the existing core context and response header/envelope. The header
  `X-Trace-Id` never overrides a real SDK TraceID. Unsampled requests still have
  the same valid TraceID, but no exported span.
- `traceparent`/`tracestate` are propagated to trusted configured gRPC services;
  the existing `x-correlation-id` metadata and mTLS settings are not changed.
  Inbound W3C parent acceptance is off by default at the public boundary.
  Set `TRACE_OTEL_TRUST_REMOTE_PARENT=true` only when ingress authenticates
  the upstream and sanitizes headers from untrusted callers.
- Gin server spans use route templates. The existing panic recovery remains
  outermost; a panicking span records failure without capturing the panic
  payload. Ordinary server errors are also recorded.
- The common gRPC dial path instruments Merchant, Customer, Notification,
  CheckoutPayment and CollectionPayment. The remote service must separately
  implement server-side OTel and export to a compatible backend to see its
  server span. No additional metrics exporter is installed.
- Outbound HTTP uses a deliberately minimal span wrapper on both shared and
  secure profiles. It observes status, method and body close/EOF, not URLs,
  query parameters or payloads. These clients may call third-party or merchant
  destinations, so W3C headers are not injected on arbitrary HTTP requests.
  Trusted internal HTTP propagation can be introduced with a destination
  allowlist later. Existing timeout, DNS/IP restrictions and TLS remain intact.
- The bounded batch processor drops observations under overload, never blocks
  on export in the request or database transaction. Export failure is not a
  readiness dependency. The app closes the SDK on startup rollback or normal
  shutdown after stopping in-flight work.
- `trace_id` and `span_id` in logs correlate to the same SDK context. Existing
  Grafana/Loki provisioning already recognizes 32-character hex Trace IDs.
  Background tasks and excluded health/Swagger paths still receive audit IDs,
  but do not produce spans in this phase. They can have no matching Tempo entry.
- No instrumentation for Kafka, Outbox/Inbox, Saga, Temporal, PostgreSQL, Redis,
  or Envoy is introduced. Their business logic and persistence are unchanged.

## Validate

1. Start the existing Local infrastructure and verify synthetic traces:

   ```sh
   python3 deploy/infrastructure/hamravesh/tempo/smoke-test.py \
     --alloy http://127.0.0.1:4318 --tempo http://127.0.0.1:3200
   ```

2. Run focused tests, then the project's full suite:

   ```sh
   go test ./pkg/adapter/infrastructure/trace/... \
     ./pkg/adapter/config/... ./pkg/adapter/infrastructure/log/slog/... \
     ./pkg/adapter/restful/gin/middleware/... ./pkg/adapter/infrastructure/httpclient/standard/... \
     ./cmd/bnpl/bootstrap/...
   make test-all
   ```

3. Run BNPL and make an authenticated development request using a real existing
   route that calls a configured gRPC service (e.g. Merchant Admission or
   Customer Reference). In Grafana Explore, select Tempo and search:

   ```traceql
   { resource.service.name = "bnpl-service" }
   ```

   Compare the response `X-Trace-Id` and JSON `meta.trace_id` with the server
   span's TraceID, and the same ID in Loki. The gRPC client span must be a child
   of the HTTP server span, not a second trace. Test Log-to-Trace and
   Trace-to-Log. A service configured as noop cannot produce a real RPC span.

4. Stop Alloy temporarily on an isolated development environment and verify a
   non-destructive authenticated request still behaves normally. Restart Alloy
   and verify new requests are exported. Dropped traces are not business errors.

5. Switch to `TRACE_PROVIDER=ulid` or `noop` and restart BNPL to verify the API
   and audit contracts continue to work without exporting traces. Do not mix
   traces/IDs from different requests when validating correlation.
