# Issue stats dashboard refresh

## Goal

Make the local `issuestats serve` page useful for a quick weekly review. The first screen shows open, new, and fixed totals, then two equal-width trend panels: weekly new and fixed movement with the existing component breakdown, and weekly open backlog by severity. A component table follows the trends and still opens the issue list. On narrow screens the trend panels stack.

The approved visual direction is warm ivory surfaces, dark plum text, plum for new, burnt orange for fixed, and a restrained set of distinct component and severity colors. The browser mockup used during design is in the ignored `.superpowers/brainstorm/` directory; this document defines the behavior independently of that mockup.

## Current system

`pkg/issuestats/web/index.html` is embedded by `pkg/issuestats/server.go`. Its script fetches `GET /api/summary` when the repo or severity filter changes. `pkg/issuestats/summary.go` builds the JSON from SQLite rows loaded by `pkg/issuestats/store.go`. `init` and `sync` in `pkg/issuestats/sync.go` write the database. The server only reads stored data.

The database currently saves issue numbers in `week_snapshots` and overwrites each issue's labels in `issues`. Therefore a past snapshot cannot reveal the severity label that an issue had when that snapshot was taken. Computing old severity history from the current issue row would silently rewrite history, so the new chart must not do that.

## Page design

The header keeps the repo and severity controls. Three compact totals remain directly below it. The next row contains two equal-width panels:

1. **Weekly movement.** The upper band has one line for unique new issues and one for unique fixed issues in each week. The lower band, aligned to the same weeks, has a new and a fixed stacked bar for each week. Each issue is assigned to exactly one bar segment: its first classified component, or "No component" if it has none. This makes each bar total equal its corresponding line value, including issues with multiple component labels. The existing component table keeps its multi-component membership counts. Component colors match the table and legend. Hover and keyboard focus reveal week, kind, component, and count. The chart is informational; the component table remains the entry point to the existing issue panel. This avoids presenting a primary-component segment count as if it matched the table's all-membership issue list.
2. **Open bugs by severity.** One line per severity shows the number of issues open in each weekly snapshot. Include a separate "No severity" series if any available week has a nonzero unlabeled count. The trend uses all severities for the selected repos even when the severity filter is set, so the user can compare severities; the selected severity is visually emphasized. A week with no trustworthy severity snapshot is a gap, not zero. The chart's accompanying text names the missing weeks or range so gaps are understandable without reading the graph. If there is no recorded history yet, show a short empty state that tells the user to run `issuestats init` or `issuestats sync` and that the trend starts with newly recorded snapshots.

The component table sits below both trends, followed by or alongside the current open-by-severity summary as space allows. It retains its existing counts and issue-list interaction. The issue list retains the Open, New, and Fixed selector. The interface uses clear focus states and buttons for interactive elements, responsive stacking, labels that remain understandable without color, and no external assets or frontend dependencies.

## Severity snapshot data

Extend `week_snapshots` with a nullable saved severity string. A null means this row predates the feature and its severity at snapshot time is unknown. An empty string means the issue had no severity label when the snapshot was written. Add a marker to `week_stats` that says a complete severity snapshot was recorded for that repo and week, including when the open count is zero. The migration is additive and leaves existing rows unknown.

When `init` or current-week `sync` saves open issue numbers, classify each issue with the repo's configured severity labels using the existing `Severity` function and save that result with the snapshot. Set the week marker in the same transaction. Repeated syncs within the current week replace that week's snapshot and marker. Syncing or rebuilding a past week preserves the original snapshot and marker. No GitHub history query or retrospective backfill is needed.

Add an ordered `severity_weeks` array to the initialized summary response. Each entry uses the same `week_start` as `weeks` and contains the open count by severity plus the no-severity count when the selected initialized repos have complete saved snapshots for that week. Otherwise the counts are null. A repo contributes only after its own init week; a missing snapshot for any repo that should contribute makes the aggregate week unavailable. A valid empty snapshot yields zero counts. A marked snapshot whose saved row count disagrees with `open_count` is corrupt and produces an error rather than a partial or false-zero trend. Build the severity name list from configured labels, current issue labels, and saved snapshot severity labels, with case-insensitive deduplication. A saved historical-only name stays in the trend legend and in the severity selector, even if filtering to it currently yields zero issues. Existing current-week summary fields keep their current behavior.

Add unique `new_total` and `fixed_total` counts to each `weeks` entry. Add `new_by_primary_component` and `fixed_by_primary_component` maps for the stacked bars. The first component returned by existing classification is the primary component. An empty-string map key represents "No component" in the response; the page displays that key as "No component". The totals and primary component maps respect the selected severity filter. Keep the existing `new_by_component` and `fixed_by_component` maps unchanged for compatibility and the component table's multi-membership behavior.

## Errors and compatibility

Existing databases migrate automatically on open. Legacy weeks remain gaps until new snapshots are recorded; the page explains this. A failed database read keeps the current HTTP error behavior. A failed fetch shows the existing page-level error. Null current open counts still show an em dash and the current guidance. The page renders without trends in the uninitialized state.

## Verification

Tests cover migration of a legacy database, saved severity surviving later issue-label changes, empty and missing snapshot weeks, mixed repo init dates, current-week replacement, and past-week preservation during rebuild. Summary tests verify the JSON data, unique weekly totals and primary-component stacks for issues with multiple or no component labels, historical-only severity names, and repo/severity selection rules. Page tests or a browser check verify the line-plus-stacked-bar chart, the side-by-side layout and mobile stacking, severity gaps and empty state, component selection, and no external assets. Run `go test ./...` and inspect the page with a fixture database at desktop and narrow widths.

## 2026-12-15 historical trend follow-up

The four-month init scan now supplies complete weekly movement rows. For a past week without a classified open snapshot, the summary estimates its week-end open set from stored issues: `created_at` is before the week end, and `closed_at` is absent or at/after the week end. This estimate is available only when that repo's week was fully scanned. It uses the issue's currently stored severity labels and sets `severity_weeks[].estimated = true`. Saved classified snapshots remain authoritative, and a missing scan stays a gap. The current week still requires a real open snapshot. Reopened intervals, removed query labels, and historical severity changes cannot be recovered from these timestamps, so the chart names the past values as estimates.

The New/Fixed key sits directly above the weekly line chart. The component key sits between that chart and the stacked bars. Hover or focus on a week's chart area or bar shows both movement totals with their component mix; the severity chart shows every severity value for that week, ordered from the highest line to the lowest. Severity series and both hover guides use solid lines, with distinct high-contrast severity colors. Line charts have no point dots or line hit targets, and the custom tooltip is the only hover text.

Both trend charts size their SVG geometry to the available panel width and redraw on window resize. Narrow panels keep every weekly hover area and bar, shrink the paired bars, and show fewer date labels so the charts need no horizontal scrolling.
