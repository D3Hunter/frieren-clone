# Implement the backlog-focused issue stats dashboard

> For agentic workers: use `superpowers:subagent-driven-development` to implement this plan. Work directly on `main` and preserve all pre-existing working-tree edits.

**Goal:** Make the issue stats first screen show backlog pressure clearly, with readable recent movement, a current severity mix, and usable component details on desktop and phones.

**Architecture:** Keep the existing `GET /api/summary` response and embedded page. Derive the new headline, comparisons, chart range, current mix, and component insight in the browser. Make the old severity history and primary-component mix secondary views, while preserving their data and accessible interactions.

**Tech Stack:** Go embedded HTML, vanilla JavaScript, CSS, SVG, Node's built-in test runner, SQLite-backed Go tests.

This ExecPlan follows `/Users/jujiajia/code/frieren-clone/PLANS.md` and must stay current through implementation. The approved behavior is in `docs/specs/2026-12-17-issuestats-backlog-dashboard-design.md`. The only product file to change is `pkg/issuestats/web/index.html`; tests belong in `pkg/issuestats/web/index.test.cjs` and, only if embedded-page assertions need updating, `pkg/issuestats/server_test.go`. The local mockup is an ignored design reference.

## Purpose / Big Picture

At a glance, a reviewer should be able to tell that 47 new issues and 14 fixed issues create +33 net flow this week, then see the eight-week pattern and which primary components drive new issues. Current severity composition should be readable without tracing five nearly flat lines. All components and their metrics should remain reachable on a phone. An issue list should open without squeezing the dashboard charts.

## Progress

- [x] (2026-12-17 12:15 Asia/Shanghai) Approved the visual direction using the static mockup and recorded the design.
- [x] (2026-12-17 12:15 Asia/Shanghai) Confirmed baseline `node --test pkg/issuestats/web/index.test.cjs` passes 20 tests and focused Go packages pass.
- [x] (2026-12-17 12:31 Asia/Shanghai) Wrote failing tests for headline net flow, week comparisons, recent/full chart states, and two-week pressure.
- [x] (2026-12-17 12:31 Asia/Shanghai) Implemented and reviewed headline and movement views; Node 27/27, focused Go tests, and whitespace check passed. Quality review fixes removed duplicate tab stops and clarified quiet-week copy.
- [x] (2026-12-17 12:42 Asia/Shanghai) Wrote failing tests and implemented current severity mix, history, primary-component insight, responsive component rows, and overlay drawer; focused Node 37/37 and Go tests passed before final quality corrections.
- [x] (2026-12-17 12:42 Asia/Shanghai) Inspected initialized data on desktop and at 390px: headline 842 open, 47 new, 14 fixed, +33 net; filter counts changed, chart controls showed latest weeks, all mobile metrics were visible without document overflow, and the drawer did not resize charts.
- [x] (2026-12-17 12:49 Asia/Shanghai) Resolved review findings for mismatched severity sources, accessible component breakdown, and modal keyboard behavior, including focus recovery when data closes the drawer. Quality and spec re-reviews approved the result.
- [x] (2026-12-17 12:50 Asia/Shanghai) Ran 41/41 Node tests, `go test ./...`, `make build-issuestats`, and `git diff --check`; all passed. Verified real-browser modal focus cycling and Escape restoration. Integrated read-only review found no material defects; stopped the review server and removed its isolated database/config.

## Surprises & Discoveries

- The working tree already has changes in the issue stats UI, tests, summary, and persistence. Do not reset, stage, or commit those user changes as part of this dashboard work.
- `severity_open` supplies all named severity counts for the selected repositories, but `existing_open` is filtered and an old current-week snapshot can lack `without_severity`. The mix must omit its proportional bar and all-severity total when the complete current snapshot is unavailable.
- Before editing the already-modified UI and test files, save their file-scoped `git diff` under `/tmp/issuestats-backlog-preedit.patch` and confirm it is nonempty. This gives a precise baseline for distinguishing this work from the user's edits during final review.
- Live named severity counts can drift from a saved current-week row after label edits. A complete proportional mix is trustworthy only when the row's named counts equal the live named counts.

## Decision Log

- Decision: Use weekly new minus fixed as **net flow**, and never call it a measured open-backlog delta. Rationale: reopenings and query or label changes can affect open snapshots separately. Date/Author: 2026-12-17, Codex.
- Decision: Keep the current API and derive UI summaries in the browser. Rationale: the required counts already exist, and a UI refresh should not add persistence or GitHub operations. Date/Author: 2026-12-17, Codex.
- Decision: Keep full movement/component and severity-history data accessible through disclosure controls. Rationale: the first screen needs fewer marks, while historical investigation remains available. Date/Author: 2026-12-17, Codex.

## Outcomes & Retrospective

The first screen now leads with the open backlog and signed weekly net flow, then shows paired recent new/fixed bars, a two-week pressure summary, current severity composition, and primary-component insight. Older movement/component and severity history remain available through disclosure controls. Component counts stay visible as labeled tiles on phones, and the issue list overlays the charts as a modal drawer.

The browser check on the initialized backup showed 842 open, 47 new, 14 fixed, and +33 net flow for the current week; the two-week summary showed 90 new and 33 fixed. Full history and Component mix scrolled to the latest week. At 390px, all four component metrics were visible and document width matched the viewport. The modal keyboard check confirmed background inertness, a Tab loop within the drawer, and Escape returning focus to the component button. Node tests cover fallback when live and saved severity counts differ and focus recovery when data closes the drawer. The isolated review database and config were deleted after the server stopped.

Verification: `node --test pkg/issuestats/web/index.test.cjs` (41 passed), `go test ./...` (all packages passed), `make build-issuestats` (passed), and `git diff --check` (clean). Integrated read-only review found no material defects. Existing working-tree edits were preserved; the final diff against HEAD includes work that was already present in `index.html` and its tests before this dashboard change.

## Context and Orientation

`pkg/issuestats/server.go` embeds `pkg/issuestats/web/index.html` and serves `GET /api/summary`. `pkg/issuestats/summary.go` builds that response from SQLite. `index.html` contains the page's CSS, markup, and script. The current page renders three cards, a 16-week line chart plus tiny component bars, a five-line severity chart, a wide component table, and a drawer that reduces the main width. `index.test.cjs` runs the inline script in a small fake DOM, so it can verify rendered text, attributes, children, and event listeners without GitHub or a browser. `server_test.go` checks the page and API through `httptest`.

A `WeekSummary` contains `new_total`, `fixed_total`, and primary-component maps. The table's component counts use multi-membership and can exceed unique totals. `SeverityOpen` has current named counts; `SeverityWeek` has the unlabelled count for complete snapshots and an `estimated` flag for reconstructed past weeks. The current-week `SeverityWeek` must be complete before displaying a proportional mix.

## Chunk 1: Headline and movement

The first milestone replaces the visually even three-card row with a prominent open count and two supporting counts. It turns the crowded movement display into a recent grouped-bar view while preserving older weeks and component detail.

1. In `pkg/issuestats/web/index.test.cjs`, add focused tests using a summary with current and prior weekly rows. Assert signed net flow (`+33`, `−5`, and `0` cases), missing-open behavior, new/fixed comparisons with a previous row, and no comparison when only one row exists. Add tests that 16 weeks show eight on desktop, four at `window.innerWidth = 390`, and all after activating Full history; the two-week callout must use the last two event rows and respect severity filters. Prefer behavior assertions over CSS-string checks.
2. Run `node --test pkg/issuestats/web/index.test.cjs` and confirm the new tests fail for missing behavior, not harness errors.
3. In `index.html`, update the headline markup and `renderCards`. Keep `formatCount` and the current `open-note`. Add pure helpers for signed net flow and previous-week comparison. Show a value only when meaningful; avoid `NaN` for null counts. Use the configured `week_start` range already in the response.
4. Replace the default movement lines and tiny component bars with paired new/fixed SVG bars for the last eight weeks, or last four on a phone. A semantic Full history button toggles all weeks and `aria-expanded`; the full chart has a minimum per-week width and scrolls within its panel. Add a two-week summary using the last two `WeekSummary` rows. Keep a separate Component mix control that exposes the existing primary-component stacked bars and their tooltip values; keep safe DOM/SVG text insertion. Make `resize` recalculate visible weeks and geometry.
5. Re-run the Node tests and focused Go package test. Resolve failures caused by intentional chart replacement by updating their assertions to the new behavior; keep existing color, tooltip, and filter coverage where still applicable.

## Chunk 2: Severity, components, and drawer

The second milestone makes current composition and component pressure readable before the historical detail, and removes the phone/table and drawer compression problems.

1. Write failing Node tests for the current severity mix: named values plus no-severity sum to a complete current-week total only when named live and saved counts match; selection highlights one row without changing all-repo composition; a present current `SeverityWeek` with `open_by_severity: null` and `without_severity: null`, or one whose named counts differ from `severity_open`, suppresses the proportional bar and total with a clear note. Require matching `week_start` and both non-null fields for the complete state. Test a History button's `aria-expanded` and chart visibility, including estimated history. Test top-two primary new component insight (and zero/one-group cases). Keep the component table's existing count and issue-opening tests, and assert the row labels needed by the mobile view.
2. Run the new Node tests and confirm expected red failures.
3. In `index.html`, place current severity segments and labeled current counts at the top of the severity panel. Keep the existing `renderSeverity` chart behind the History control, using its current tooltip and gap/estimate notes. When a severity is selected, label the mix as all severities for selected repos and visibly emphasize the selected count. Derive no-severity and the denominator from the complete current `SeverityWeek`; use the defined incomplete fallback.
4. Move the current-week top-two primary-component insight into the severity panel. Keep all configured component rows in the table, but remove always-visible severity chips. Retain aggregate severity breakdowns in a tooltip on both row hover and keyboard focus of the component-name button, and in a screen-reader-accessible description associated with that button; keep per-issue severity in the drawer. Add `data-label` to numeric table cells and CSS that stacks each row into labeled metric tiles below 720px, without page-wide overflow. Keep unknown linked-PR values as em dashes.
5. Remove the `body.drawer-open main` width reduction. Add a click-to-close backdrop if needed; mark background content inert while the modal dialog is open, contain Tab/Shift+Tab focus in the drawer, and restore focus to the component button on Close, Escape, or backdrop click. Use an overlay drawer on desktop plus a bottom sheet on phones. Keep issue links safe and long titles readable.
6. Run Node tests and `go test ./pkg/issuestats ./cmd/issuestats`; fix only failures caused by this milestone. Use `git diff --check` to catch whitespace mistakes.

## Chunk 3: Browser and final verification

Use SQLite's online backup API rather than copying its WAL-mode file. Create an isolated temporary directory with `mktemp -d /tmp/issuestats-backlog-review.XXXXXX`, then run the following from the repository root, replacing `<temp-dir>` with the printed path:

    python3 - <<'PY'
    from pathlib import Path
    import re, sqlite3
    source = Path('/Users/jujiajia/.issuestats')
    target = Path('<temp-dir>')
    with sqlite3.connect(source / 'issuestats.db') as db, sqlite3.connect(target / 'issuestats.db') as copy:
        db.backup(copy)
    config = (source / 'issuestats.toml').read_text()
    config = re.sub(r'(?m)^db_path\s*=.*$', 'db_path = "' + str(target / 'issuestats.db') + '"', config)
    config = re.sub(r'(?m)^listen\s*=.*$', 'listen = "127.0.0.1:8765"', config)
    (target / 'issuestats.toml').write_text(config)
    PY
    go run ./cmd/issuestats serve -config <temp-dir>/issuestats.toml

Do not run sync or init. In the browser, confirm the 842/47/14 sample yields `+33 net flow`, 90 new and 33 fixed for the last two weeks, current severity counts of 340/238/147/82/35, and the top two primary new components at 25 and 15. Exercise Full history, Component mix, History, a repository filter, a severity filter, and the issue drawer. At 390px, inspect the top, charts, component rows, and bottom sheet; `document.documentElement.scrollWidth` must equal viewport width, and all four numeric component metrics (Open, Linked PR, New, Fixed) must be visible. Stop the test server first, then delete the isolated temporary directory, including SQLite `-wal` and `-shm` sidecars created by Serve.

Run from `/Users/jujiajia/code/frieren-clone`:

    node --test pkg/issuestats/web/index.test.cjs
    go test ./...
    make build-issuestats
    git diff --check
    git status --short

Expect zero failing Node tests, all Go packages `ok`, a successful build, and no whitespace warnings. Review the `index.html`, `index.test.cjs`, and this plan's diff against the pre-existing working-tree changes; leave unrelated edits untouched. Record actual test and browser observations in Progress and Outcomes before claiming completion.

## Validation and Acceptance

The first screen prioritizes `842 open` and `+33 net flow this week`; the recent chart shows readable paired bars and the two-week callout. Full history and component mix are keyboard-operable disclosures. The current severity mix explains both named and unlabelled counts; an incomplete snapshot does not claim a complete percentage. History preserves estimate/gap explanations. Every component metric appears on phones. Opening the issue list does not resize either chart, and closing it restores focus. The existing uninitialized, error, and unknown-count states remain legible.

## Idempotence and Recovery

Rendering replaces children in its target sections, so repeated filter changes or window resizes do not duplicate content. The chart toggles operate on the last loaded summary. If a test fails, correct the relevant renderer or its deliberately superseded assertion before proceeding. Use only a backup of the local SQLite database for browser verification; delete that backup after stopping the test server. Do not reset, overwrite wholesale, or commit the pre-existing working-tree edits.

## Artifacts and Notes

The static design reference lives under ignored `.superpowers/brainstorm/64324-1797480562/backlog-dashboard.html`. Its numbers came from the December 17 local snapshot. Record short verification output here once available.

## Interfaces and Dependencies

The page continues to call `GET /api/summary?repo=...&severity=...`. No new fields or packages are required. Small JavaScript helpers accept the `Summary`, `WeekSummary[]`, or `SeverityWeek[]` values already present. The renderers use `document.createElement`, `document.createElementNS`, `textContent`, and native buttons. Keep accessibility labels and the current safe-link guard in `issueAnchor`.

Plan revision note: Initial plan created after approval of the backlog-focused static mockup on 2026-12-17. It incorporates the spec review's incomplete-current-severity fallback and clarifies that the component insight belongs in the severity panel. A follow-up review clarified that aggregate component severity details must be available on keyboard focus of the component-name button. Plan review then added the real null-current-row test case, corrected the phone metric count, required a pre-edit file-scoped diff snapshot, and specified a WAL-safe online backup procedure. The 12:31 revision records completed Chunk 1 tests, implementation, and review fixes. The 12:42 revision records quality review requirements for live/saved severity disagreement, accessible component detail text, and modal keyboard behavior.
