# Show priority subsets in issue stats headline

This ExecPlan is a living document maintained according to `PLANS.md` at the repository root.

## Purpose / Big Picture

The first line of Issue stats should show how many Critical and Major bugs are inside each open, new, and fixed total. The user can see the priority workload immediately without interpreting independent-looking numbers. In the browser, each breakdown says “Includes” beside the chips on one line when space permits. The existing weekly net flow stays a separate calculation.

## Progress

- [x] (2026-12-17 Asia/Shanghai) Inspect current summary data and headline rendering; record the design.
- [x] (2026-12-17 Asia/Shanghai) Add a failing Go test for unique current-week severity event totals.
- [x] (2026-12-17 Asia/Shanghai) Add summary fields and count event severities.
- [x] (2026-12-17 Asia/Shanghai) Add failing browser-script tests for the three card breakdowns and filter handling.
- [x] (2026-12-17 Asia/Shanghai) Render and style the breakdowns in the headline cards.
- [x] (2026-12-17 Asia/Shanghai) Run Go and Node tests, inspect a browser preview, and review the diff.

## Surprises & Discoveries

- Component new/fixed counts can overlap when an issue has multiple components. Their severity maps cannot be summed into a headline subtotal.
- The issue drawer's `ListedIssue.Severity` uses current issue labels. The event's saved labels can differ, so the drawer list cannot safely calculate a historical weekly severity subtotal.

## Decision Log

- Decision: Add summary-level `new_by_severity` and `fixed_by_severity` maps, counted in `addWeekEvents` after duplicate events and severity filters are handled. Rationale: the counts then have the same semantics as the weekly headline totals. Date/Author: 2026-12-17 Codex.
- Decision: Show “Includes” breakdowns only with the All severities filter. Rationale: selected severity totals already represent one category and unfiltered chips would misstate the relationship. Date/Author: 2026-12-17 Codex.

## Outcomes & Retrospective

The headline places a short “Includes” label and the Critical and Major chips below each parent total. Current-week severity counts use event labels and count multi-component issues once. The net-flow line shows the new-minus-fixed arithmetic and has a visual divider. `go test ./...`, all 45 Node browser-script tests, `gofmt -d`, and `git diff --check` passed. The initial mock was checked at the narrow default view and at a 1180px viewport; the latter reported a three-column grid and no document overflow. The later copy change was checked in the running dashboard. The mock's weekly severity numbers are illustrative. Existing unrelated uncommitted work was preserved.

## Context and Orientation

Work directly on `main` in `/Users/jujiajia/code/frieren-clone`, as `AGENTS.md` requires. The worktree already has unrelated uncommitted changes; preserve them. `pkg/issuestats/summary.go` builds the JSON returned by `GET /api/summary`. `addWeekEvents` counts each new or fixed issue once per week and applies the current repo and severity selections. `pkg/issuestats/web/index.html` is the embedded page; `renderCards` builds the headline cards. `pkg/issuestats/summary_test.go` and `pkg/issuestats/web/index.test.cjs` test those paths. Do not read the Feishu command format spec because this change does not affect Feishu commands, MCP, topics, or sender formatting.

## Plan of Work

First add assertions to the existing summary fixture showing one Major and one Critical new issue, one Major fixed issue, and no double count from a multi-component issue. Add a targeted case where event labels differ from current labels, because the event's saved classification must drive weekly counts. Run the focused Go test and observe the new assertions fail. Add exported `Summary.NewBySeverity` and `Summary.FixedBySeverity` fields with Go doc comments only if a new top-level object is needed; fields need no comments. Initialize maps with configured severity keys and increment them for current-week events after duplicate suppression, at the same place as `NewThisWeek` and `FixedThisWeek`. Run the focused test until it passes.

Then add Node assertions against `renderCards`: each card says “Includes” beside Critical and Major counts under its parent total; no breakdown appears when the severity filter is active, or when open values are unknown; zero remains a valid count. Run the focused Node test and observe failure before editing the page. Add a small DOM helper that renders an accessible text label and two colored count chips. Keep the severity labels visible as text and avoid HTML string interpolation. Style the helper inside the existing KPI grid and preserve mobile wrapping. The open card gets its count from `severity_open`; new/fixed use their new summary maps. Keep `net-flow` as a distinct footer line.

## Concrete Steps

From `/Users/jujiajia/code/frieren-clone`:

    go test ./pkg/issuestats -run 'TestSummarize' -count=1
    node --test pkg/issuestats/web/index.test.cjs
    go test ./...

The first two commands should fail on the newly added assertions before implementation and pass afterward. The final command must pass after all edits. Open the browser mock at `http://localhost:50841/` and check the layout at desktop and mobile widths.

## Validation and Acceptance

With all severities selected and sample counts of 842 open, 47 new, and 14 fixed, each card says “Includes” before its Critical and Major chips. The label and chips share one line at normal widths. A selected severity hides the subset chips. A missing open count does not claim a known open subset. Net flow still reads as new minus fixed and is visually separate. Go tests prove weekly severity counts use saved event labels and count multi-component issues once. Node tests prove the displayed copy and filter behavior. `go test ./...` passes.

## Idempotence and Recovery

The change is additive to the JSON response. Re-running tests and opening the mock are safe. If a test fails, edit only the new fields or card renderer as needed; do not reset the existing dirty worktree.

## Artifacts and Notes

Design: `docs/specs/2026-12-17-issuestats-priority-headline-design.md`. The revised browser mock is `.superpowers/brainstorm/34989-1797485541/priority-subsets-v2.html`. It is a static preview, not application data.

## Interfaces and Dependencies

Use only the existing Go standard library and browser DOM APIs. The new JSON fields have the shape `new_by_severity: {"severity/critical": 2, "severity/major": 11}` and the same shape for `fixed_by_severity`; keys match `severity_open[].severity`. No new database fields, GitHub calls, or external frontend dependencies are needed.

## Revision note

On 2026-12-17, the plan was updated after implementation to record the red-green test evidence, the distinct net-flow arithmetic line, the revised mock path, and the final validation results. After browser feedback, the longer parent-total phrase was replaced with an inline “Includes” label, and the Node test was observed failing before the page was changed.
