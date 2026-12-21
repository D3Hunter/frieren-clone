# Run issue statistics collection inside serve

This living ExecPlan follows PLANS.md at the repository root.

## Purpose / Big Picture

An operator can start one server, submit a GitHub token locally and leave the dashboard to collect data every five minutes. The same HTTP request replaces an expired token. Stored data remains readable across restarts while collection waits for a fresh token.

## Progress

- [x] (2026-12-21 04:16Z) Inspected CLI, server, database, dashboard and GitHub client. Confirmed in-memory credentials with the user.
- [x] (2026-12-21 04:18Z) Implement and test per-repository refresh and interruptible GitHub waits.
- [x] (2026-12-21 04:21Z) Connect the worker and token endpoint to serve, retire manual commands and update dashboard and documentation.
- [x] (2026-12-21 04:22Z) Verify tests, race detection and a local server.

## Surprises & Discoveries

The old Init writes repo_sync.initialized_at before the first history query. If that query fails, Sync starts from the current snapshot and skips all older weeks. REST retries also sleep through cancellation, while GraphQL already has a cancellable timer.

## Decision Log

On 2026-12-21 the user chose memory-only tokens. The server must wait for a PUT after every restart. On the same date Codex chose a direct loopback-only PUT /api/github-token so exposing the read dashboard does not also grant remote write access. Cancel ongoing work on rotation and serialize scans to avoid concurrent writes. Record initialization after the full history succeeds so retries can use existing completed weekly rows.

On 2026-12-21 Codex made identical token submissions idempotent to avoid duplicate scans. The dashboard checks every 15 seconds during setup and every five minutes afterward, deferring while the drawer or filter is open. GitHub authentication occurs asynchronously so the token request returns immediately.

## Outcomes & Retrospective

The first milestone passes package tests, including a failed first history query alongside a healthy repository. The service now accepts a local token, collects data and refreshes the open page automatically. The worker stops before the store closes. Local tests cover rotation against a simulated GitHub server. No live GitHub account was used.

## Context and Orientation

Run all commands from the repository root. cmd/issuestats/main.go formerly routed three subcommands and now accepts only serve. pkg/issuestats/server.go serves an embedded HTML file and SQLite data. In pkg/issuestats/sync.go, Init collects a snapshot of open issues and four months of history. Sync updates incomplete weeks for initialized repositories. pkg/issuestats/store.go keeps an initialization timestamp per repository and commits each week's results separately.

## Plan of Work

First make a refresh choose Init or incremental Sync independently per configured repository, and share the cancellable GitHub retry timer across pkg/issuestats/github.go and pkg/issuestats/github_ownership.go. Check retry and mixed repository tests.

Next make Serve open SQLite and start a single background worker. A valid local PUT with JSON containing a nonempty token wakes the worker immediately. Stop the worker before closing SQLite. Test token replacement, rejected input, scheduled scans and shutdown. Simplify the CLI to serve and replace the old shell prompt in pkg/issuestats/web/index.html with token and initialization guidance. Document usage in README.md.

## Concrete Steps

Run these commands with Go and Node installed. The local smoke test should use a temporary config and database, with no real credentials.

    go test ./cmd/issuestats ./pkg/issuestats
    go test -race ./cmd/issuestats ./pkg/issuestats
    node --test pkg/issuestats/web/index.test.cjs
    go test ./...
    go run ./cmd/issuestats serve -config /tmp/issuestats-smoke.toml

For the last command copy issuestats.example.toml to /tmp/issuestats-smoke.toml with db_path set to a temporary file and listen set to a free loopback address. GET /api/summary should show initialized false. Stop with Ctrl-C.

## Validation and Acceptance

Tests must pass with no real GitHub traffic. A local PUT with {"token":"example"} should return 204 without echoing the token and trigger a scan using that credential. Tests with fake GitHub responses should show an immediate new scan on rotation, no overlapping scans, retries after failure, and incremental updates on later ticks. A remote write should return 403. A restart should show cached data and require another PUT.

## Idempotence and Recovery

No schema change is required. Failed scans are retried on the next cycle. Each complete history week can be reused. A replacement token only affects the running process. Stop the service and restore the previous binary to roll back.

## Artifacts and Notes

The initial test build failed with undefined refresh. After implementation, go test ./pkg/issuestats passed in 1.112s.

The repository suite, targeted go vet and dashboard tests passed. The race detector passed three consecutive runs with go test -race -count=3 ./cmd/issuestats ./pkg/issuestats. A temporary binary and SQLite file gave these results on two launches.

    GET /api/summary 200   github_token_required=true initialized=false
    PUT /api/github-token with empty token 400
    SIGTERM exit 0
    node --test pkg/issuestats/web/index.test.cjs   59 passed

## Interfaces and Dependencies

Use Go's net/http, context cancellation and timers. Reuse the SearchClient interface and SQLiteStore in pkg/issuestats. In pkg/issuestats/worker.go, syncWorker.run takes a context, interval and callback. Serve supplies a GitHub client for each pass. In pkg/issuestats/server.go, pageHandler.setToken submits an in-memory replacement to syncWorker.setToken. No new dependencies are required.

Revision 2026-12-21 — initial plan based on the existing initialization and retry behavior.

Revision 2026-12-21 — recorded the refresh and retry milestone to capture test evidence.

Revision 2026-12-21 — completed the service and dashboard milestones and recorded repeatable verification results.
