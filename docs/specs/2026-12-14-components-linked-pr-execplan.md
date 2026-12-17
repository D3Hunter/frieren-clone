# Components linked PR count Implementation Plan

> **For agentic workers:** Follow this plan on `main`. Keep pre-existing worktree edits. Use test-first changes and track completion in Progress.

**Goal:** Add a Components column that counts open issues with a GitHub linked PR.

**Architecture:** `init` and current-week `sync` fetch the open set and its `linked:pr` subset, then save each open issue's linkage in the same SQLite snapshot transaction. `Summarize` applies existing component and severity classification to the saved current snapshot, and the embedded page renders the result.

**Tech Stack:** Go, SQLite through `modernc.org/sqlite`, embedded HTML and JavaScript, Go and Node tests.

This living ExecPlan follows `/Users/jujiajia/code/frieren-clone/PLANS.md`; keep its Progress, Surprises & Discoveries, Decision Log, and Outcomes & Retrospective sections current as work proceeds.

---

## Purpose / Big Picture

After `issuestats init` or `issuestats sync`, the local dashboard's Components table shows a `Linked PR` count beside `Open`. A user can select a repository or severity and see that count change with the same filters as the Open count. This is a count of issues, not PRs: an issue with several linked PRs contributes one. GitHub's `linked:pr` qualifier covers closing-reference links and accepts a linked PR of any state.

## Progress

- [x] (2026-12-14) Confirmed design with user and inspected the current data path and worktree.
- [x] (2026-12-14) Wrote failing tests for query, snapshot persistence and migration, init/sync, summary, and page.
- [x] (2026-12-14) Implemented linked search and snapshot storage; focused storage and sync tests passed.
- [x] (2026-12-14) Added filtered summary and page rendering; focused Go and Node tests passed.
- [x] (2026-12-14) Ran full Go and Node suites, built the binary, checked the diff, and inspected desktop and narrow layouts.

## Surprises & Discoveries

- The working tree already contains unrelated in-progress changes to issue-stats storage, summary, and page files. Edit these files in place without reverting or committing those changes.
- The existing snapshot severity feature provides the pattern for a nullable per-issue value plus a week-level completion marker. A marker is needed even for an empty snapshot.
- The existing preview fixture uses `ReplaceSnapshotWithSeverity`, so its linked PR cells correctly show unknown. Recorded numeric values are covered by the summary and page tests.

## Decision Log

- Decision: Use GitHub `linked:pr` and intersect its result with the ordinary open query. Rationale: GitHub defines this as closing-reference linkage, and the existing search client already handles pagination and large results. Date/Author: 2026-12-14, Codex.
- Decision: Save linkage on current-week snapshot rows, with a completion marker in `week_stats`. Rationale: old data must display unknown rather than false zero; current linked status must survive a page load without GitHub access. Date/Author: 2026-12-14, Codex.

## Outcomes & Retrospective

The Components table now has a `Linked PR` column beside `Open`. `init` and current-week `sync` save linked status for each open issue; a failed linked search leaves the prior snapshot intact, and a past-week rebuild preserves its recorded status. Legacy snapshots show an unknown value until refreshed. Fresh verification passed: `go test ./...` (all packages), `node --test pkg/issuestats/web/index.test.cjs` (11/11), `make build-issuestats`, and `git diff --check`. A read-only code review found no actionable defects in the linked PR changes. The local preview showed the column and unknown values at desktop and 390px widths, with no document overflow; the preview test process was intentionally interrupted after inspection because its fixture server sleeps for two minutes. Live GitHub search was not run, so the qualifier's behavior relies on GitHub's documented `linked:pr` semantics.

## Context and Orientation

Run commands from `/Users/jujiajia/code/frieren-clone`. `pkg/issuestats/query.go` constructs GitHub issue searches. `pkg/issuestats/sync.go` runs them with `SearchClient` and writes through `pkg/issuestats/store.go`. `week_snapshots` contains current and historical open issue numbers; `week_stats` records whether an open count is known. `pkg/issuestats/summary.go` builds `GET /api/summary`, and `pkg/issuestats/web/index.html` renders the Components table. Existing tests use fake search clients and temporary SQLite files, so no test needs a GitHub token.

## Plan of Work

### Chunk 1: Collect and store linkage

Add a query helper in `pkg/issuestats/query.go` that appends `linked:pr` to `OpenQuery(repo, userQuery)`. In `pkg/issuestats/query_test.go`, assert the resulting query retains repo, `is:issue`, `is:open`, and the configured expression. In `pkg/issuestats/sync_test.go`, first make init and current sync tests fail by checking the second query and the saved true/false linkage; check that a failed second query leaves the old snapshot intact and that rebuilding a past week preserves its marker.

In `pkg/issuestats/store.go`, add nullable `linked_pr` to `week_snapshots`, a `linked_pr_recorded` marker to `week_stats`, and additive migrations for old databases. Extend `StoredSnapshot` and `WeekStats` in `summary.go` and `store.go`, including `LoadRows`, `GetWeekStats`, and `PutWeekStats`. Extend the snapshot writer to accept a set of linked issue numbers. On a successful open and linked search, `Init` and current `syncWeek` save complete per-issue Booleans and set the marker in one transaction. A past-week rebuild preserves the previous marker. Test a legacy database, zero linked matches, and an empty completed snapshot in `pkg/issuestats/store_test.go` or a focused new test file. Preserve the existing `ReplaceSnapshot` method for legacy fixtures.

### Chunk 2: Summarize and render

In `pkg/issuestats/summary_test.go`, add a fixture with a linked issue in two components, an unlinked issue, multiple repos, and a severity filter. Assert one count per issue per component, zero when known, null for a legacy or missing current snapshot, and the repository and severity filters. In `pkg/issuestats/summary.go`, add nullable `ComponentSummary.LinkedPROpen` serialized as `linked_pr_open`; read current-week saved linkage by repo and issue number and count it only for open issues that pass severity filtering. If any selected repo lacks a completed linked snapshot, expose null for each component. Treat a marked row with a missing Boolean as an integrity error.

In `pkg/issuestats/web/index.test.cjs`, write a failing page test for the new column header, numeric rendering, and unknown rendering. Add the `Linked PR` header and cell to `pkg/issuestats/web/index.html` next to `Open`. Keep values as text nodes. Update the note for an unavailable linked count without changing the existing issue drawer.

### Chunk 3: Verify

Run `gofmt` on touched Go files. Run focused tests after each red and green step, then `go test ./...`, `node --test pkg/issuestats/web/index.test.cjs`, `make build-issuestats`, and `git diff --check`. Inspect `git status --short` and the final diff to confirm pre-existing edits were retained. Do not stage or commit unrelated worktree changes.

## Concrete Steps

From `/Users/jujiajia/code/frieren-clone`, run tests first, observe an assertion failure or compile failure for missing fields, then implement and rerun:

    go test ./pkg/issuestats -run 'TestQuery|TestLinkedPR' -count=1
    node --test pkg/issuestats/web/index.test.cjs
    go test ./...
    make build-issuestats
    git diff --check

The final Go and Node commands must exit 0. The new test must fail before implementation and pass after. `git diff --check` must print nothing.

## Validation and Acceptance

With a fake search returning two open issues and only one for the `linked:pr` query, the saved snapshot has one true and one false. The summary's component row displays `Open: 2` and `Linked PR: 1`; a severity filter can reduce both. A legacy current snapshot displays an unknown linked count until the next init or current-week sync. A completed empty snapshot displays zero.

For a local visual check, run `ISSUESTATS_PREVIEW=1 go test ./pkg/issuestats -run '^TestDashboardPreview$' -v -count=1` and open the `preview:` URL logged by the test while it serves its two-minute fixture. Inspect that Components has the new column next to Open and that the table stays readable at desktop and narrow widths. The preview fixture predates linked PR recording, so it shows the unknown symbol; the Node page test and Go summary test prove a recorded count of one. A configured live database can be refreshed with `issuestats init -config <config>` or `issuestats sync -config <config>`, then viewed through `issuestats serve -config <config>` at its configured address.

## Idempotence and Recovery

The migration checks each column before adding it, so reopening the database is safe. Repeated init or current-week sync replaces the same snapshot and marker. A failed linked search occurs before snapshot writes and leaves the previous data. If any test fails, fix the failing layer and rerun the focused test before running the full suite.

## Artifacts and Notes

Record focused and full test results in Outcomes & Retrospective. Keep the build output `bin/issuestats` out of the staged diff unless it is already tracked.

## Interfaces and Dependencies

The existing `SearchClient.SearchIssues(ctx, query)` handles both searches and returns complete slices. `StoredSnapshot.LinkedPR *bool` distinguishes legacy null from true or false. `WeekStats.LinkedPRRecorded bool` distinguishes a completed empty snapshot from missing data. `ComponentSummary.LinkedPROpen *int` maps to `linked_pr_open` in JSON. Do not add a new GitHub API client or a page-time network request.

Revision note (2026-12-14): Initial plan created from the approved design; it accounts for concurrent uncommitted work in the repository. Added the required `PLANS.md` reference and concrete local browser observation instructions after plan review. Updated progress, discoveries, and results after implementation and verification.
