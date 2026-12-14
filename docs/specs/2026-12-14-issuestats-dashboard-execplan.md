# Refresh the issue stats dashboard Implementation Plan

> **For agentic workers:** REQUIRED: Use superpowers:subagent-driven-development (if subagents available) or superpowers:executing-plans to implement this plan. Track completion in the Progress checklist; repository `PLANS.md` reserves checklists for that section.

**Goal:** Make `issuestats serve` show a warm, readable dashboard with side-by-side weekly movement and open-by-severity trends, while preserving historical severity accurately from new snapshots onward.

**Architecture:** `init` and current-week `sync` save severity with each open snapshot in SQLite. `Summarize` adds severity history and chart-specific unique weekly totals/primary-component stacks to the existing JSON. The embedded HTML renders two responsive SVG charts and retains the component table and issue drawer.

**Tech Stack:** Go, `modernc.org/sqlite`, embedded HTML/CSS/vanilla JavaScript, Go tests.

---

This ExecPlan is a living document and follows `PLANS.md` in the repository root. Keep Progress, Surprises & Discoveries, Decision Log, and Outcomes & Retrospective current as work proceeds. The approved behavior is in `docs/specs/2026-12-14-issuestats-dashboard-design.md`; the details required to implement it are repeated here.

## Purpose / Big Picture

Someone opening the local stats page should see weekly new and fixed issue lines with component stacks beneath them, alongside a separate line chart of open bugs by severity. The severity line must represent what was observed in each weekly open snapshot; older snapshots from before this change remain gaps. The page continues to work with existing databases and needs no CDN, build step, or GitHub call in `serve`.

## Progress

- [x] (2026-12-14 06:06 UTC) Approved the design and created this plan.
- [x] (2026-12-14 06:18 UTC) Added additive SQLite migration and snapshot-time severity writes, with tests; spec and quality reviews passed.
- [x] (2026-12-14 06:28 UTC) Added summary JSON for unique weekly movement and severity history; spec and quality reviews passed after indexing the saved history.
- [x] (2026-12-14 07:32 UTC) Rendered and inspected the responsive dashboard and interactions; spec and quality reviews passed after UI corrections.
- [x] (2026-12-14 07:42 UTC) Ran the full Go suite, nine UI script tests, binary build, and diff checks; final color review found no remaining major issue.

## Surprises & Discoveries

- The current `weeks` component maps count memberships: an issue with two component labels appears in two components. They cannot be summed to derive unique issue totals. The new chart needs separate unique totals and primary-component maps.
- `week_snapshots` currently saves issue numbers only, while `issues.labels_json` is overwritten. Old severity history cannot be reconstructed without making a current-label estimate, which the user declined.
- Two processes can race while adding a missing SQLite column on the same legacy database; one may need to retry `Open` after the other migrates it. Code quality review rated this minor because the migration is one-time.
- The new severity-history path initially rescanned all snapshots per week; commit `7c51979` indexed saved rows by repo and week. The older movement path still rescans events per week and was not changed in this milestone.
- Browser preview found a removed `#mix` element still referenced by JavaScript; the page test now checks all referenced element IDs. Later checks found duplicate y-axis labels at a one-issue scale; tick generation now uses distinct integers.
- The test-only preview has a classified mode and an all-legacy mode. It does not model a known–missing–known sequence; summary tests verify gaps and the renderer breaks lines at unavailable weeks.
- Final review found that a name hash into eight component colors gave `planner` and `tikv` the same shade. A follow-up review found that namespaced `other` groups also shared one neutral shade. The page now allocates distinct colors per full component name for the browser session, with separate neutral shades for `other` groups and the empty component.

## Decision Log

- Decision: Preserve all existing JSON fields and component table membership behavior; add chart-specific data. Rationale: avoid changing existing API meanings while making stacked bar totals agree with the lines. Date/Author: 2026-12-14, Codex.
- Decision: A null saved severity is legacy/unknown, while an empty saved severity is explicitly unlabeled; a week-level marker identifies a complete empty snapshot. Rationale: zero open issues and missing historical data must be distinguishable. Date/Author: 2026-12-14, Codex.
- Decision: The chart is informational and the component table remains the issue-list entry. Rationale: primary-component bar counts need not equal the multi-membership issue list. Date/Author: 2026-12-14, Codex.

## Outcomes & Retrospective

Storage milestone: commit `7466cd8` saves severity at snapshot time and preserves past-week snapshots. Fresh focused tests passed (`go test ./pkg/issuestats -run 'TestInit|TestSync|TestStore' -count=1`). Summary milestone: commits `8c5c982` and `7c51979` add chart data and index severity history. Fresh focused tests passed (`go test ./pkg/issuestats -run 'TestSummarize|TestServer' -count=1`). Page milestone: commits `d71ec06`, `2d148b6`, `65a5887`, and `9cea2f3` add the warm side-by-side charts, legacy-history guidance, and robust filter/drawer behavior. Commits `9753cb3` and `c977061` assign distinct, session-stable component colors, including namespaced neutral groups, after final review found collisions. Both exact two-minute fixture-preview commands passed. Browser checks observed desktop side-by-side panels, mobile stacking without overflow, classified and legacy states, componentless bar details, drawer focus restoration, and no console errors. Fresh final checks passed: `go test ./...` across all packages, all nine tests in `node --test pkg/issuestats/web/index.test.cjs`, `make build-issuestats`, `git diff main...HEAD --check`, working and cached diff checks, and a clean worktree. The Node command is not part of `make test`. Final read-only review found no remaining Critical or Major color distinction issue. Component color assignments remain stable during a page session; a new page load can assign a different palette slot if it first sees another component set.

## Context and Orientation

`cmd/issuestats/main.go` selects `init`, `sync`, or `serve`. `pkg/issuestats/sync.go` writes weekly data through `Tx` methods in `pkg/issuestats/store.go`. `pkg/issuestats/summary.go` turns loaded `StoredRows` into the response from `GET /api/summary`, served by `pkg/issuestats/server.go`. The page and all its CSS/JavaScript are in `pkg/issuestats/web/index.html`. Tests use temporary SQLite databases and `httptest`; no test should call GitHub.

An open snapshot means the issue numbers returned by an `is:open` GitHub search while a week is current. `init` saves one immediately. `sync` replaces the current-week snapshot each time it runs. A past week is never retroactively given an open snapshot by `sync -rebuild`. `WeekStats.OpenCount` is null when no open snapshot is known. The configured week calendar uses timezone and week-start values in `Config`.

## Plan of Work

### Chunk 1: Persist snapshot severity

The database milestone gives new snapshots a stable severity classification without changing old ones. Work in `pkg/issuestats/store.go`, `pkg/issuestats/sync.go`, `pkg/issuestats/summary.go` (the `StoredSnapshot` type only), `pkg/issuestats/store_test.go`, and `pkg/issuestats/sync_test.go`.

1. **Step 1: Write failing storage tests.** Add `TestStoreMigratesSeveritySnapshot` that creates a legacy schema/database with a snapshot and week stats before calling `Open`, then checks the legacy snapshot severity is unknown, the marker is false, and a second `Open` remains safe. Add `TestStoreSnapshotSeverity` that saves a new snapshot with `severity/major` and an unlabeled issue, updates the mutable issue labels, reloads rows, and confirms the saved severity remains `severity/major` and `""`. Include a valid empty snapshot with the marker true.
2. **Step 2: Confirm the red tests.** Run `go test ./pkg/issuestats -run 'TestStoreMigratesSeveritySnapshot|TestStoreSnapshotSeverity' -count=1`. Expect an assertion or compile failure for missing severity fields.
3. **Step 3: Add schema and store operations.** New `week_snapshots` rows have nullable `severity TEXT`; new `week_stats` rows have `severity_recorded INTEGER NOT NULL DEFAULT 0`. `migrate` checks `PRAGMA table_info` before `ALTER TABLE` on old databases. Add `Severity *string` to `StoredSnapshot` and `SeverityRecorded bool` to `WeekStats`; read/write both in `LoadRows`, `GetWeekStats`, and `PutWeekStats`. Keep existing `ReplaceSnapshot` for legacy fixture tests, and add `ReplaceSnapshotWithSeverity(ctx, repoID, weekStart, issues, severityLabels)` to atomically replace rows with classified severity in the caller's transaction. Empty issues still replace rows. Document every exported method/comment per `AGENTS.md`.
4. **Step 4: Make storage tests green.** Run the same focused test command and expect `ok`.
5. **Step 5: Write failing sync tests.** Check `Init` and current-week `Sync` set `SeverityRecorded`, repeated current-week sync replaces saved severity, and `Sync(..., rebuild=true)` for a past week preserves both saved severity values and the marker.
6. **Step 6: Make sync tests green.** In `Init` and the current-week branch of `syncWeek`, call `ReplaceSnapshotWithSeverity` and set the marker true in the same transaction as `PutWeekStats`. When `init` retains existing stats, preserve other fields; when `syncWeek` handles a past week, preserve the existing marker. Run `go test ./pkg/issuestats -run 'TestInit|TestSync|TestStore' -count=1` and expect `ok`. Run `gofmt` on changed Go files.
7. **Step 7: Commit this milestone.** Stage only the relevant `pkg/issuestats` files and commit with a concise diff-based message. Do not stage the user-modified `AGENTS.md`.

### Chunk 2: Build chart data in the summary

The JSON milestone exposes counts that the UI can render without deriving totals from component memberships. Work in `pkg/issuestats/summary.go`, `pkg/issuestats/summary_test.go`, and `pkg/issuestats/server_test.go`.

1. **Step 1: Write failing summary tests.** Use a fixture with one issue carrying two components, one carrying none, current and historical snapshots, a renamed severity label, and an available zero-open week. Assert each `WeekSummary` has `new_total`, `fixed_total`, `new_by_primary_component`, and `fixed_by_primary_component`; the primary maps sum to the unique totals and use `""` for no component. Assert the old `new_by_component` map still counts multi-membership. Assert `severity_weeks` has null counts for legacy/missing weeks, zeros for a valid empty week, and stored counts unaffected by later changes in `Issue.Labels`. Test two repos with different init weeks, an aggregate gap when a contributing repo lacks severity data, an integrity error when a marked week's snapshot row count differs from `OpenCount`, and selecting a severity name present only in saved history.
2. **Step 2: Confirm red tests.** Run `go test ./pkg/issuestats -run 'TestSummarize|TestServer' -count=1`. Expect missing-field or wrong-count failures.
3. **Step 3: Add response types and unique movement.** Extend `WeekSummary` with `NewTotal`, `FixedTotal`, `NewByPrimaryComponent`, and `FixedByPrimaryComponent` JSON fields. In `addWeekEvents`, increment each total once after severity filtering; increment only the first `componentNames` result in each primary map, using `""` when none. Leave existing component maps and current-week cards unchanged.
4. **Step 4: Add severity history.** Add `SeverityWeek` with `week_start`, nullable `open_by_severity`, and nullable `without_severity`; include ordered `SeverityWeeks` in `Summary`. For each week from earliest selected init through current, include only initialized repos active by that week. The entry is available only if each contributing repo has `OpenCount` and `SeverityRecorded`; count `StoredSnapshot.Severity` saved strings, not mutable issue labels. A null saved severity or row-count mismatch in a marked week is an integrity error. For unavailable weeks, emit null counts; for available empty weeks, emit a map of zeroes and zero unlabeled. Update `prepareSelection` to merge configured/current severity names with saved historical names case-insensitively; update `visibleSeverities` to retain historical-only names in the selector and `severity_open` display list. The severity chart values remain unfiltered; only selected repo membership applies.
5. **Step 5: Make summary tests green.** Run `go test ./pkg/issuestats -run 'TestSummarize|TestServer' -count=1` and expect `ok`; run `gofmt`.
6. **Step 6: Commit this milestone.** Stage the relevant summary and test files only, then commit.

### Chunk 3: Render the dashboard

The page milestone replaces the two weekly horizontal-bar sections with the approved side-by-side charts and warm palette. Work in `pkg/issuestats/web/index.html`, `pkg/issuestats/server_test.go`, and a test-only preview in `pkg/issuestats/preview_test.go`. Keep all inserted issue titles and label names as `textContent` or SVG text nodes; do not interpolate them into HTML strings.

1. **Step 1: Update page assertions.** Check that the embedded page has a `Weekly movement` panel, an `Open bugs by severity` panel, the expected controls and empty-state text, and no external URL or script. Replace the old assertion that forbids all `<button>` elements; semantic controls are now desirable. Keep the HTTP endpoint tests.
2. **Step 2: Confirm the red test.** Run `go test ./pkg/issuestats -run TestServer -count=1` and expect a missing-page-element failure.
3. **Step 3: Build layout and palette.** Use CSS variables for ivory surfaces, plum text, plum/new and burnt-orange/fixed lines, and stable component/severity categorical colors. Place three totals above a two-column `.trend-grid`; stack at a narrow breakpoint. Put the components table below, with a compact current-severity count row in or below the severity panel. Keep the existing uninitialized and null-current-open guidance.
4. **Step 4: Render two SVG charts.** Use `document.createElementNS` and DOM attributes. Movement uses one common x position per week, lines for `new_total`/`fixed_total`, and paired stacked bars from the primary-component maps in a lower band. Severity uses one line per visible severity plus a `No severity` line when any available week has a nonzero unlabeled count, with breaks at unavailable weeks. Compute a readable y-axis from maxima; show week labels without overlap, and allow horizontal scrolling when many weeks exist. Add `title`/`aria-label` and keyboard focus for chart points and segments. On focus, show a visible tooltip or value text containing week, series/component, and count; hide it on blur. Keep the chart informational. Show a clear empty state and textual guidance that names the missing weeks or range.
5. **Step 5: Restore interactions and error states.** Repo and severity selects still reload the summary; selected severity emphasizes its line while preserving all lines. The component table remains clickable through a real button and opens the existing issue drawer; the drawer close control is a button and Escape closes it. Preserve the issue set selector, safe external issue links, pending-init messages, and fetch errors. Reset or hide the drawer when the selection becomes uninitialized.
6. **Step 6: Verify rendering.** Add `TestDashboardPreview` in `preview_test.go`: skip unless `ISSUESTATS_PREVIEW=1`; write a representative fixture to `openTestStore`, start `httptest.NewServer(NewHandler(...))`, print `preview: <server.URL>/` with `t.Log`, and wait two minutes for manual inspection, then close via `defer`. Run `ISSUESTATS_PREVIEW=1 go test ./pkg/issuestats -run '^TestDashboardPreview$' -v -count=1` in a persistent terminal session, open the logged URL, inspect desktop and narrow layouts, exercise repo/severity selection, chart gaps, visible tooltip on keyboard focus, component drawer, and empty/uninitialized states. Stop the session with Ctrl-C after inspection; `httptest` serves only a temporary local fixture. Also run `go test ./pkg/issuestats -run TestServer -count=1` and record observations here.
7. **Step 7: Commit this milestone.** Stage UI and page-test files, then commit.

### Chunk 4: Final verification

1. **Step 1: Run the full suite.** From `/Users/jujiajia/code/frieren-clone`, run `go test ./...` and expect all packages to pass. Run `git diff --check` and expect no output.
2. **Step 2: Review the actual branch diff.** Run `git status --short`, `git diff --check`, `git diff --cached --check`, and `git diff main...HEAD --stat`; confirm only the design, plan, and issue-stats code/tests changed. Keep the user's `AGENTS.md` modification out of commits.
3. **Step 3: Update this plan.** Mark progress and describe observed UI behavior, test output, limitations, and any design changes. Commit the updated plan if it changed after the last milestone.

## Concrete Steps

Run all commands from `/Users/jujiajia/code/frieren-clone`. Start with focused tests in each chunk, use `gofmt -w` on modified Go files, then finish with:

    go test ./...
    git diff --check
    git diff --cached --check
    git status --short
    git diff main...HEAD --stat

The expected full test result is `ok` for `pkg/issuestats`, `cmd/issuestats`, and the other repository packages. `git diff --check` should print nothing. No command in this plan requires a GitHub token or a production service.

## Validation and Acceptance

Open the fixture page at a desktop width. Three totals appear above two charts: weekly movement on the left and open severity backlog on the right. Movement lines and paired component stacks share week positions. Both charts have text labels and hover/focus values. The component table appears below and opens the issue drawer. At a narrow width, the charts stack without horizontal page overflow. A migrated database with only legacy snapshots shows a severity-history empty state; after `init` or a current-week `sync`, the current week appears, while older weeks remain gaps. An issue whose severity changes after a snapshot does not change that saved week's severity count.

## Idempotence and Recovery

`Open` checks for columns before adding them and may be run repeatedly. `init` and current-week `sync` replace only the current snapshot; past snapshots stay unchanged. If a focused test fails, fix the relevant milestone before proceeding. If browser preview data is created in a temporary directory, remove only that temporary directory when finished. Do not reset or overwrite `AGENTS.md`.

## Artifacts and Notes

The approved design is `docs/specs/2026-12-14-issuestats-dashboard-design.md`. Record short test transcripts and browser observations in Outcomes & Retrospective. The brainstorming HTML lives under ignored `.superpowers/brainstorm/` and is not part of the product.

## Interfaces and Dependencies

Use the existing `SQLiteStore`, `Tx`, `StoredRows`, `Summarize`, and `NewHandler` interfaces. Add `Tx.ReplaceSnapshotWithSeverity(context.Context, int64, string, []Issue, []string) error`, `WeekStats.SeverityRecorded bool`, and `StoredSnapshot.Severity *string`. Add JSON fields to `WeekSummary` and `Summary` as stated in Chunk 2. The page uses only standard browser DOM and SVG APIs. No new Go module or JavaScript package is needed.

Plan revision note: Initial plan created from the approved dashboard design on 2026-12-14. Review revisions added the `StoredSnapshot` file boundary, named tests, explicit count-integrity checks, visible focus feedback, an exact fixture-preview command, and working-tree checks. Numbered implementation steps replace checklists outside Progress to follow repository `PLANS.md`. The 2026-12-14 06:18 UTC revision records completed storage work and a minor migration race found in review. The 06:28 UTC revision records summary completion and the indexing fix required by code review. The 07:32 UTC revision records the reviewed UI and actual browser checks. The 07:42 UTC revision records final color fixes, verification, and review.
