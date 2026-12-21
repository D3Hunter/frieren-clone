# Send Lark alerts when open issues become critical

Maintain this living ExecPlan according to PLANS.md at the repository root.

## Purpose / Big Picture

An operator can configure a bot address for Markdown alerts. After a repository finishes its initial scan, a new open critical issue or an upgrade to critical should produce one linked message. Normal scans of an unchanged issue should stay silent. Local HTTP tests demonstrate delivery without reaching a real chat.

## Progress

- [x] (2026-12-21 07:25Z) Traced initialization and incremental scans, checked the bot identity and confirmed that upgrades count.
- [x] (2026-12-21 07:27Z) Compared saved open issues and recorded pending deliveries in SQLite.
- [x] (2026-12-21 07:31Z) Added direct HTTP delivery, documented setup and verified rollback behavior.
- [x] (2026-12-21 07:33Z) Narrowed delivery to the selected custom group webhook and reran verification.
- [x] (2026-12-21 07:43Z) Added optional request signing, verified the signature locally and confirmed acceptance of one signed test card.

## Surprises & Discoveries

In pkg/issuestats/sync.go both Init and syncRepo call syncWeek for the current week. A current-week check alone would also send during backfill. Historical scans update issues with today's labels, so the issues table cannot reliably tell us the previous severity.

## Decision Log

On 2026-12-21 the user selected transitions into open critical status, including upgrades, and requested direct delivery without the CLI. Use the previous observed open snapshot, which is the list of open issues from the last successful scan. This avoids re-alerting at week boundaries. Keep failed deliveries in the same database as the scan so they survive restarts.

On 2026-12-21 the user clarified that the destination is a custom group bot webhook. Remove the alternative app-bot API and keep a single URL setting. A webhook is a private HTTP address that routes a request to its group. It can duplicate a delivery if a response gets lost. Keep issue titles in a plain text element alongside the Markdown link to avoid interpreting title markup.

On 2026-12-21 the user requested configurable signature verification. Sign every delivery attempt with the current Unix timestamp in seconds if lark_webhook_secret is configured. Keep existing URL-only configurations compatible.

## Outcomes & Retrospective

The optional configuration, persistent retry state and group webhook passed local tests. A forced snapshot failure verified the commit boundary. Feishu returned HTTP 2xx and code 0 for the signed test message. This confirms acceptance, while signature enforcement is controlled by the group bot settings.

## Context and Orientation

Run commands from the repository root. The service in pkg/issuestats/server.go calls refresh every five minutes once a token is supplied. Each repository goes through Init once and syncRepo thereafter. The week_stats table records whether an open count was observed, including zero. The week_snapshots table records each issue's effective severity from pkg/issuestats/classify.go. The dashboard treats the final slash-separated severity name as critical without regard to case.

## Plan of Work

First add a small pending delivery table in pkg/issuestats/store.go. In pkg/issuestats/sync.go compare current open issues against the last observed snapshot before replacing it. Keep a delivery only while it still applies. Commit before contacting the bot. Verify with fake GitHub results and a temporary database.

Then add optional bot configuration to pkg/issuestats/config.go and direct HTTP delivery in pkg/issuestats/lark.go. Document it in README.md and issuestats.example.toml. Exercise requests against a local test server. Use cancellation and a timeout to bound network waits and avoid logging secrets.

## Concrete Steps

From the repository root run the following after the edits.

    go test ./pkg/issuestats -run 'Critical|Lark|Webhook|LoadConfig' -count=1
    go test ./...
    go test -race ./pkg/issuestats -count=1
    go vet ./...
    git diff --check

For deployment, set lark_webhook_url before the first [[repo]] in config.toml to the URL copied from the group's custom bot settings. For a signed webhook, enable verification on the bot and set lark_webhook_secret alongside the URL in the private config. Run go run ./cmd/issuestats serve and submit the GitHub token using the local request in README.md. Only do this with an intended recipient, since the first scan of an already initialized repository can alert.

## Validation and Acceptance

Use Go tests with a local HTTP server that counts and checks messages. Initialization, history, an unchanged open critical issue and a week change should produce no requests. A new critical issue and an upgrade should each send one message with a GitHub link. Fail a delivery and confirm the stats commit and the next scan retries. All packages should pass.

## Idempotence and Recovery

Tests use temporary files. Create the table only if absent. Omit bot settings and restart to disable delivery. Keep prior snapshots intact and avoid live messages during verification.

## Artifacts and Notes

The focused tests, all packages, race detector, vet and whitespace check passed. TestCriticalAlerts uses a temporary database to simulate a restart. TestCriticalAlertAfterCommit installs a failing SQLite trigger, a rule that aborts the snapshot insert, then removes it and retries.

    ok  github.com/D3Hunter/frieren-clone/pkg/issuestats  0.975s
    ok  github.com/D3Hunter/frieren-clone/pkg/issuestats  3.273s

The service uses only the custom group webhook. No credentials belong in this plan.

## Interfaces and Dependencies

Keep the existing Init, Sync and refresh signatures. In pkg/issuestats/critical.go, Tx.stageCriticalAlerts compares snapshots and replaces the pending_critical_alerts rows for the repository. SQLiteStore.deliverCriticalAlerts calls larkWebhook.send from pkg/issuestats/lark.go after commit, with a 30 second batch timeout and 10 seconds per request. Use crypto/hmac with SHA-256 on an empty message and a key composed of the decimal timestamp, a newline and the secret. Put the timestamp string and the Base64 signature in the timestamp and sign fields. Use net/http/httptest for local verification.

Revision on 2026-12-21 recorded the requested behavior and the shared scan path before implementation.

Revision on 2026-12-21 narrowed delivery to the custom group webhook requested by the user.

Revision on 2026-12-21 documented optional signature verification and the signed delivery check requested by the user.
