# Prefer linked PR authors when they differ from issue assignees

This ExecPlan is a living document maintained according to `PLANS.md` in the repository root.

## Purpose / Big Picture

The issue drawer currently attributes an issue to its GitHub assignee even when a PR linked by a closing reference has a different author. After this change, the drawer and the dashboard's owner counts use the linked PR author or authors when their login set differs from the assignee set. A PR without an identifiable author leaves the assignee in place. Issue #74532 in `pingcap/tidb` demonstrates the change: it is assigned to `GMHDBJD`, while closing-reference PR #74539 has author `siddontang`.

## Progress

- [x] (2026-12-17 18:20 +08:00) Confirmed the example through GitHub GraphQL and inspected the existing sync, summary, and drawer paths.
- [x] (2026-12-17 18:21 +08:00) Fetch linked PR authors for assigned current-week issues as well as unassigned ones.
- [x] (2026-12-17 18:21 +08:00) Resolve the same owner source in summary and browser rendering, with focused tests.
- [x] (2026-12-17 18:23 +08:00) Run Go and Node tests, refresh the local snapshot, and verify issue #74532 in the served drawer.

## Surprises & Discoveries

- The local database records issue #74532 as a current-week New and Fixed event, with `pr_authors_json` set to `[]`. The sync previously skipped its PR lookup because it has an assignee. The issue is closed, so it is absent from the open snapshot.

## Decision Log

- Decision: Compare case-insensitive sets of assignee and linked PR author logins. If the nonempty PR author set differs, use PR authors. If the sets are equal, keep the assignment label. Preserve all returned PR authors when they win.
  Rationale: This follows the requested divergence rule, handles multiple people, and keeps a stable single source for counts and drawer filtering.
  Date/Author: 2026-12-17, Codex.
- Decision: Keep the existing `pr_author_fallback` JSON field for clients, while displaying its coverage label as linked PR author ownership.
  Rationale: The API field already represents the PR-selected coverage category and retaining it avoids a breaking response change.
  Date/Author: 2026-12-17, Codex.

## Outcomes & Retrospective

The sync now records linked PR authors even when an issue has assignees. The summary and drawer select PR authors when the login sets differ, while keeping assignment ownership when they match or no PR author exists. The local database was backed up and refreshed, and the server was restarted at `127.0.0.1:8080`.

`go test ./...`, all 57 Node web tests, `go build`, and `git diff --check` passed. The refreshed API records `GMHDBJD` as the assignee and `siddontang` as the PR author for issue #74532. The served Fixed list visibly shows `PR author via linked PR: @siddontang` for that issue.

## Context and Orientation

`pkg/issuestats/sync.go` gathers current open issues and New/Fixed event issues, then calls `enrichCurrentOwnership` before writing the snapshot. `SearchClient.LinkedPRAuthor` in `pkg/issuestats/github.go` asks GitHub GraphQL for authors of PRs linked by closing references. `pkg/issuestats/summary.go` builds ownership coverage, ranked people, and the issue list. `pkg/issuestats/web/index.html` renders the drawer and filters the owner-specific issue list. `pkg/issuestats/store.go` persists both owner arrays and already supports the needed data without a schema change.

## Plan of Work

Change `enrichCurrentOwnership` to request linked PR authors for every current open issue reported by `linked:pr`, regardless of assignment, and every current-week New or Fixed issue that is no longer open. Keep empty, non-nil PR author arrays for issues with no matching author, and keep all lookups before the transaction so a failure cannot partially replace the snapshot.

Define one Go owner-selection helper in `summary.go` that returns the chosen people and whether the PR author source won. Use it for coverage and ranking. Apply equivalent source selection in `index.html` for the drawer and owner-button filtering. The drawer must identify PR authors as linked-PR authors when they win. Keep the existing null-versus-empty treatment for legacy rows.

Update sync tests for assigned issue lookup, changed PR authors, and failure before mutation. Update summary tests for divergent, equal, and empty author sets. Update web tests for the drawer and owner filtering. Revise the ownership design document to state the new rule.

## Concrete Steps

Run from `/Users/jujiajia/code/frieren-clone`:

    go test ./pkg/issuestats -run 'TestOwnership|TestSummarizeOwnership' -count=1
    node --test pkg/issuestats/web/index.test.cjs
    go test ./...
    git diff --check

After tests pass, back up `~/.issuestats/issuestats.db`, run `issuestats sync` with the existing GitHub login token, restart the already running local server at `127.0.0.1:8080`, and inspect issue #74532 in the New or Fixed drawer. The drawer should say `PR author via linked PR: @siddontang`.

## Validation and Acceptance

The tests above must pass. The current-week sync should save a nonempty `pr_authors_json` for issue #74532. The served dashboard should attribute that issue to `siddontang` in both New and Fixed lists. Open-owner ranking and owner-button filtering should agree on which person owns an issue with divergent assignees and PR authors.

## Idempotence and Recovery

The sync can be rerun. Owner arrays and the current snapshot are replaced only after required PR queries complete. If GitHub rejects a query, retain the prior database and retry later. The backup allows direct restoration of the pre-sync state if needed.

## Artifacts and Notes

Read-only GitHub GraphQL inspection returned `assignees: [GMHDBJD]` and PR `74539` with author `siddontang` for issue `74532`.

## Interfaces and Dependencies

Keep `SearchClient.LinkedPRAuthor(ctx, repo, numbers)` and the existing `Issue.Assignees` and `Issue.PRAuthor` fields. The sync still uses GitHub's `linked:pr` search to bound open-issue lookups, and GraphQL still includes closed PRs and excludes user-linked references. No new dependency or database migration is required.
