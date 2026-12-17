# Backlog-focused issue stats dashboard

## Goal

Make the first screen answer whether the bug backlog is under pressure. The existing local data already has current open, weekly new/fixed, severity, component, and linked-PR counts. This change is a presentation and interaction refresh; it does not add GitHub requests, database fields, or API fields.

## Approved direction

The approved static mockup is `.superpowers/brainstorm/64324-1797480562/backlog-dashboard.html`. It uses the December 17 local sample (842 open, 47 new, 14 fixed). The mockup is a visual reference, not an additional application. Reproduce its hierarchy and responsive behavior while keeping the existing warm palette, accessible controls, live selectors, tooltips, and issue drawer.

The headline shows open bugs prominently, followed by a signed **net flow this week** computed as `new_this_week - fixed_this_week`. The wording must distinguish net flow from a change in open snapshots: reopenings and query or label changes can make those values differ. New and fixed retain separate counts. Compared with the previous weekly event row, their cards say whether each count rose, fell, or stayed equal; the comparison is hidden if no previous week exists. A missing current open count remains an em dash with the existing initialization guidance.

The movement panel defaults to the last eight weekly rows and renders paired new/fixed bars with readable date labels. Its Full history control reveals all rows and can return to the recent view. It calls out the two-week totals and net flow when two weeks exist. The existing component mix remains reachable as a secondary detail within that panel, with the same primary-component semantics and tooltip access. On a narrow screen the recent view shows the last four weeks; Full history can scroll horizontally so week bars never collapse into unreadable slivers.

The severity panel leads with the **current severity mix**: a proportional segmented bar, labeled counts, and the no-severity count when known. The existing historical chart sits behind a History control and keeps its estimated-week labels, gap behavior, and selected-severity emphasis. The mix describes all severities for the selected repositories; the selected severity is highlighted. The headline and component counts continue to respect both repository and severity filters. This distinction must be visible in the panel copy when a severity filter is active. `severity_open` supplies named counts, while the current `severity_weeks` row supplies the no-severity count and total for a complete snapshot. If that row is unavailable, show the named counts without a proportional bar or claimed all-severity total, and explain that the complete current mix is unavailable until a current-week sync.

The component section keeps all configured components, open, linked-PR, new, and fixed values. Rows are compact on desktop; the per-severity chips move out of the always-visible table and remain available in a tooltip on the keyboard-focusable component-name button as well as row hover. The issue drawer continues to show each issue's severity. A short insight inside the severity panel identifies the top two **primary components** for current-week new bugs, with a clear primary-component qualifier. When there are fewer than two nonzero primary groups, it degrades to one or no insight. Component table counts still use multi-component membership and need not sum to the headline. On mobile each component becomes a two-column labeled summary, so no metric is hidden behind horizontal scrolling. The row/name continues to open the issue list. The mockup's “All components” label is illustrative; the live section shows every configured component and needs no link.

The issue drawer overlays the dashboard instead of reducing the main width. On a narrow screen it becomes a usable bottom sheet. Escape, Close, focus restoration, issue-set selection, and safe issue links retain their existing behavior. The page preserves empty, uninitialized, loading-error, unknown linked-PR, and legacy severity states.

## Technical approach

`pkg/issuestats/web/index.html` remains the only application file to change. Its current `GET /api/summary` response is sufficient. Small pure helpers calculate signed net flow, previous-week comparisons, visible recent weeks, current severity segments, and the primary-component insight. Chart and section renderers use DOM/SVG APIs and `textContent` for issue titles and label names. The controls use buttons with `aria-expanded`, keyboard focus, and visible labels. No external assets or dependencies are added.

`pkg/issuestats/web/index.test.cjs` exercises calculations and interaction states against representative summaries. `pkg/issuestats/server_test.go` continues to check embedded-page and HTTP behavior. Browser inspection uses a temporary SQLite backup of the existing data, so serving the review does not alter the user's database.

## Acceptance

With the local sample, the first screen shows 842 open, 47 new, 14 fixed, and `+33 net flow this week`; the latest eight weeks show distinct paired bars, and the full-history control exposes older rows. The severity mix totals 842 and its History control reveals the labeled historical series. The component insight uses 25 sql-infra and 15 ddl primary new bugs, totaling 40 of 47, while table counts retain their existing membership semantics. A 390px view has no document overflow or hidden metric. Opening the issue drawer does not shrink the charts. Existing filters, unknown states, and issue links continue to work.
