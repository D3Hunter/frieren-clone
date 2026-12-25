# Browse prior issue stats weeks

This ExecPlan is a living document maintained under `PLANS.md`.

## Purpose / Big Picture

The dashboard currently opens on the active week. Add a Week control so a reader can choose an older recorded week and see its headline, open snapshot, component counts, severity, and issue lists. Historical ownership is shown as unavailable because owner identities were not saved with past snapshots. Returning to Current week follows future rotations.

## Progress

- [x] (2026-12-25 04:12Z) Traced the current-only summary and existing weekly history.
- [x] (2026-12-25 04:15Z) Added validated week selection to the API and summary builder.
- [x] (2026-12-25 04:18Z) Added a Week control and connected it to loading and card rendering.
- [x] (2026-12-25 04:21Z) Tested historical selection and ran Go and browser-script tests.

## Surprises & Discoveries

The API already returns weekly movement and severity history. Historical open snapshots are stored by week, but issue rows can have newer labels, so older component and issue metadata may reflect the latest issue row.

## Decision Log

- Decision: Keep the summary history through the actual current week while selecting a different week for detail fields. Rationale: the week menu remains complete and the charts still show the entire timeline. Date/Author: 2026-12-25, Codex.
- Decision: Use a `current` menu value and omit the `week` query parameter for it. Rationale: refresh follows rotations automatically. Date/Author: 2026-12-25, Codex.

## Outcomes & Retrospective

The Week menu opens on Current week and offers older dates. The API drives historical detail counts from the chosen week, while charts keep the whole history. All Go packages and 61 browser-script tests pass. Historical ownership is unavailable because old owner identities were not saved; open component membership may use newer issue labels.

## Context and Orientation

`pkg/issuestats/summary.go` combines saved SQLite rows into the JSON response. `pkg/issuestats/server.go` serves `/api/summary`. `pkg/issuestats/web/index.html` contains the dashboard markup and script. `pkg/issuestats/web/index.test.cjs` runs its script under Node; `pkg/issuestats/summary_test.go` and `server_test.go` test Go behavior. A week key is the configured week start date in `YYYY-MM-DD` form.

## Plan of Work

Add a builder entry point accepting an optional week key while retaining the existing `Summarize` signature for callers. Validate the key against the configured week boundary, initialization week, and current week. Use the chosen week for snapshot and event details and the actual current week for historical arrays. Pass the query from the server. Add a labeled menu in the dashboard header, populate it from returned weeks, and request the selected week on change. Update comparisons and week-specific labels. Include focused tests.

## Concrete Steps

From `/Users/jujiajia/code/frieren-clone`, edit the three production files above and the focused tests. Run `go test ./pkg/issuestats/...` and `node --test pkg/issuestats/web/index.test.cjs`; expect exit status zero. Then run `go test ./...` and expect all packages to pass.

## Validation and Acceptance

With saved history, opening the page displays Current week. Selecting a prior week changes the date range, counts, and issue lists to that week. Changing back restores current data. Invalid or future week keys receive HTTP 400. Selection remains stable across automatic refresh and repo or severity filters.

## Idempotence and Recovery

Edits and tests can be repeated. The endpoint is read-only and no database migration is required. If an edit fails partway through, rerun the tests after completing the remaining edits.

## Artifacts and Notes

`go test ./...` passed for every package. `node --test pkg/issuestats/web/index.test.cjs` passed 61 tests. An older fixture week returned one open issue and one new issue; malformed, unaligned, future, and pre-initialization keys were rejected.

## Interfaces and Dependencies

Add `SummarizeWeek(cfg Config, repoFilter, severityFilter, weekKey string, now time.Time, rows StoredRows) (Summary, error)` beside `Summarize`. It uses the existing week and summary types and no new dependencies.

Plan created to meet the repository ExecPlan rule for a cross-layer feature.

Plan updated after implementation and validation to record the historical ownership and label limits.
