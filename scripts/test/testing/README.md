# BNPL PostgreSQL integration harness

Use `make test-integration` (or `make test-all` to include unit tests). By
default the harness starts a disposable loopback PostgreSQL container, applies
the baseline, runs the test command, and removes its own container. It does
not need an Identity Service, a Gateway, or the working database.

The harness loads `.env` next to the script, not the repository-root `.env`.
Copy `.env.example` only if you need local overrides. Existing process
variables take priority. For a different file, specify `--env-file` before the
test command; relative paths refer to the caller's working directory:

```bash
./scripts/test/testing/run-integration-tests.sh --env-file /path/to/private-test.env -- \
  go test -tags='go_json nomsgpack development integration' -count=1 ./pkg/core/usecase/merchantterminaluc
```

External mode is only for a preconfigured disposable PostgreSQL database
bound to loopback. Set `INTEGRATION_POSTGRES_MODE=external` and explicitly
confirm isolation with `INTEGRATION_CONFIRM_DISPOSABLE=1`. All three
connection URLs must point at the same instance and disposable database;
they may use different roles. Neither loopback validation nor the
confirmation flag detects port forwarding. Do not use shared, forwarded,
working or production databases.

Keep credentials in the ignored private file or process environment. Never
commit a filled-in `.env`.
