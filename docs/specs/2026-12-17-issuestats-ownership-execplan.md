# Add issue ownership to issue stats

This ExecPlan is a living document. Keep `Progress`, `Surprises & Discoveries`, `Decision Log`, and `Outcomes & Retrospective` current while working. Follow `PLANS.md` in the repository root. Work directly on `main`, as `AGENTS.md` requires.

> **For agentic workers:** Use the approved design in `docs/specs/2026-12-17-issuestats-ownership-design.md`. Use test driven development and review each milestone before continuing.

**Goal:** Show GitHub issue assignees and linked PR author fallback in the issue drawer, and an open-bugs-by-owner panel on the main page.

**Architecture:** The existing REST issue search yields assignees. A new GraphQL batch lookup yields authors of closing-reference PRs. SQLite stores current known ownership on each issue and a completion marker for the current open snapshot. The summary aggregates ownership under the current repo and severity filters; the embedded web page renders the drawer and owner panel.

**Tech stack:** Go, GitHub REST and GraphQL, `modernc.org/sqlite`, embedded HTML/CSS/JavaScript, `go test`, Node's built-in test runner.

## Purpose / Big Picture

After this change, a person can see who owns each issue in the drawer and where the open backlog sits across people from the main dashboard. An issue assignee is the primary owner. If none exists, authors of GitHub PRs linked by closing references are shown as a clearly labeled fallback. The main panel distinguishes GitHub assigned, PR author fallback, and no owner, with a ranked top-five owner list. Existing databases show unknown ownership until `issuestats sync` refreshes the current week.

## Progress

- [x] (2026-12-17) Approved drawer A and dashboard B; reviewed design and baseline tests.
- [x] (2026-12-17 16:01 CST) Milestone 1: REST assignees and bounded GraphQL linked-PR-author lookup implemented, tested, and reviewed through commit `9152d74`.
- [x] (2026-12-17 16:15 CST) Milestone 2: Store migration and init/sync ownership refresh implemented, tested, and reviewed through commits `dfad40d` and `5da3e02`.
- [x] (2026-12-17 16:32 CST) Milestone 3: Filtered summary and ranked owners, dedicated panel, and drawer ownership lines implemented and reviewed through `6aa992b`, `fe3f8a6`, and `908a021`.
- [x] (2026-12-17 16:39 CST) Milestone 4: Full uncached Go and Node suites passed; a temporary SQLite fixture and browser inspection verified the panel, filtered counts, populated drawer, and 390px layout.

## Surprises & Discoveries

- GitHub GraphQL `closedByPullRequestsReferences` omits closed PRs unless `includeClosedPrs: true` is passed. Timeline cross references include unrelated PR mentions. Use `excludeUserLinked: true` to match the existing `linked:pr` closing-reference search.
- The current `Init` commits its first open snapshot before backfilling the current week. A failed later New/Fixed lookup may leave that valid open snapshot committed; a repeat `init` can complete the backfill.
- The initial GraphQL implementation used valid JSON quoting after a regression test exposed Go-only `\x` escapes. Its first quality review found that REST retries rate limits and transient server errors, while GraphQL initially did not; retries are needed before wiring GraphQL into scheduled sync.

## Decision Log

- Decision: Place each avatar and GitHub ID in one profile link, with an initials fallback when an avatar fails to load.
  Rationale: The final UI review found that the avatar itself was not clickable and a missing image could break the owner row.
  Date/Author: 2026-12-17, Codex.

- Decision: Use a dedicated owner panel after trends/severity and before Components, and ownership lines below issue titles.
  Rationale: The user selected dashboard B and drawer A on 2026-12-17.
  Date/Author: 2026-12-17, Codex.
- Decision: Keep PR authors distinct from GitHub issue assignees in both storage and UI.
  Rationale: A linked PR author is a fallback, not a GitHub assignment.
  Date/Author: 2026-12-17, Codex.
- Decision: Preserve non-null ownership columns when old historical issue data is upserted.
  Rationale: A historical rebuild must not erase current owner data before a later current-week lookup can fail.
  Date/Author: 2026-12-17, Codex.
- Decision: Apply the existing REST rate-limit and transient-server retry budget to GraphQL ownership lookups, and preserve unknown ownership if a REST issue payload omits its assignee field.
  Rationale: Scheduled sync should tolerate temporary GitHub failures while never turning missing data into a false unassigned count.
  Date/Author: 2026-12-17, Codex.

## Outcomes & Retrospective

Milestone 1 delivers GitHub identity retrieval with an explicit unknown-versus-empty assignee distinction and bounded GraphQL retries. Milestone 2 adds nullable owner arrays, a completion marker, and current-week refresh while preserving owners during historical scans. Milestone 3 adds filtered coverage, top-five owner ranking, the dedicated panel, and per-issue owner lines. Final verification passed with `go test ./... -count=1` across all packages, 53 Node web tests, and `git diff --check`. A browser against a temporary copy of the local database showed the owner panel between severity and Components, filtered counts, issue assignee and linked-PR fallback rows with avatars and profile links, and no horizontal overflow at 390px.

## Context and Orientation

`pkg/issuestats/github.go` holds the `Issue` type, `SearchClient` interface, and GitHub REST issue-search code. `pkg/issuestats/sync.go` runs `Init`, `Sync`, and `syncWeek`; it searches current open issues and current-week created/closed issues. `pkg/issuestats/store.go` migrates SQLite and reads/writes issues and weekly snapshots. `pkg/issuestats/summary.go` builds the JSON returned by `GET /api/summary`. `pkg/issuestats/web/index.html` contains the entire embedded dashboard; `index.test.cjs` tests its JavaScript with a lightweight DOM harness. `cmd/issuestats/main.go` wires the GitHub client to init and sync.

The current database has `issues` fields for title, state, dates, and labels. `week_snapshots.linked_pr` only says whether an open issue matched the `linked:pr` search; it contains no PR identity. Additive migration must preserve these rows and old unknown states. The user's local `~/.issuestats/issuestats.db` is not a test target. Use `t.TempDir()` databases and a temporary copy for visual inspection.

## Interfaces and Dependencies

Add `GitHubUser` with `Login` and `AvatarURL` to `github.go`, and `Issue.Assignees []GitHubUser` and `Issue.PRAuthor []GitHubUser`. A nil slice means unknown; a non-nil empty slice means known none. Extend `SearchClient` with a documented `LinkedPRAuthor(ctx context.Context, repo string, numbers []int) (map[int][]GitHubUser, error)` method. The real GitHub client implements it, and test fakes return a map. The method returns an entry for each requested number, including an empty slice for no linked PR author. It errors on HTTP, GraphQL, decoding, or pagination failure. GraphQL query construction quotes owner/repo strings, uses numeric issue aliases, and requests `closedByPullRequestsReferences(first: 100, includeClosedPrs: true, excludeUserLinked: true) { pageInfo { hasNextPage endCursor } nodes { number author { login avatarUrl } } }`. Batch at most 20 issue aliases per request. Continue an issue's connection if `hasNextPage`; deduplicate author logins in ascending PR number order. Never infer a link from `CrossReferencedEvent`.

Persist `issues.assignees_json` and `issues.pr_authors_json` as nullable text columns, and `week_stats.ownership_recorded` as an integer with default zero. On conflict, an incoming null ownership column leaves an existing non-null column intact; an incoming `[]` clears stale owners. `WeekStats.OwnershipRecorded` mirrors the marker. The marker is true only for a refreshed current open snapshot and remains unchanged when a past week is rebuilt. `Summary.Ownership` is null when any selected initialized repo lacks the marker for the current week; otherwise it contains mutually exclusive `github_assigned`, `pr_author_fallback`, and `no_owner` counts plus `top_owners`. `ListedIssue` carries both arrays, preserving null versus empty JSON semantics.

## Plan of Work

### Milestone 1: GitHub identity retrieval

Write a failing REST test in `pkg/issuestats/github_test.go` with two `assignees` values and verify `SearchIssues` returns both login/avatar pairs, including an explicit empty array on an unassigned issue. Run `go test ./pkg/issuestats -run TestGitHub -count=1` and confirm the new assertion fails because `Issue` has no assignees. Add the user type, REST JSON mapping, and `Issue` field in `github.go`; rerun the same command to green.

Write a failing GraphQL test with an `httptest.Server` handling `/graphql`. Require query arguments `includeClosedPrs: true` and `excludeUserLinked: true`, a closed PR author, a PR with a null author, and an issue with no PR. Verify the returned map has every requested issue and ordered, distinct authors. Add a second test with `hasNextPage: true` and a cursor, and one with GraphQL `errors` despite HTTP 200. Run each test before implementing its behavior; the first must fail due to the missing method. Implement `LinkedPRAuthor` in `github.go` or a focused new `github_ownership.go` to keep REST and GraphQL concerns readable. Reuse the client's token, HTTP client, base URL, and context. Apply the same bounded retry/delay behavior as REST for rate-limited and transient-server GraphQL responses, including a rate-limit error carried in HTTP 200; test retry success and exhaustion. A missing or null REST `assignees` property stays unknown, while an explicit empty array is known empty. Give `GitHubUser` JSON tags `login` and `avatar_url` for persistence and API output. Do not change REST search pagination. Run `go test ./pkg/issuestats -run 'TestGitHub|TestLinkedPRAuthor' -count=1` to confirm the milestone.

### Milestone 2: Store and refresh ownership

Add failing tests in `pkg/issuestats/store_test.go` for round-tripping nil versus empty and populated owner arrays, and for migration from an old schema where the new columns are absent. Assert that a historical upsert with nil owner slices preserves previously saved non-null values and that a fresh empty slice clears them. Add `ownership_recorded` to week-stat round trips. Run the focused tests and observe the expected missing-column/value failures. Implement additive `ensureColumn` calls, JSON encoding/decoding in `UpsertIssues`, `IssuesByRepo`, and `LoadRows`, and the new week-stat field in `store.go`. Run `go test ./pkg/issuestats -run 'TestStore|Test.*Ownership' -count=1`.

Add failing tests in `pkg/issuestats/sync_test.go` and `linked_pr_test.go` using an updated `fakeSearch` with a configurable `LinkedPRAuthor` method. Exercise an issue assignee taking precedence, an unassigned open linked issue getting PR authors, an unassigned current-week closed issue getting PR authors, a later sync replacing stale owners, and a GraphQL failure leaving the current week's prior snapshot/owner rows intact. Include the failure case where a past-week REST search reports changed assignees but the current-week GraphQL call fails: the old stored owners must remain untouched. Include a current open issue whose REST assignee field is absent/null: init/sync must error before replacing that current snapshot or its completion marker, and must not ask for PR authors or count it as unassigned. Include a current-week New/Fixed-only issue with absent/null assignees: its `syncWeek` transaction must fail before persisting it or asking for PR authors; during Init an earlier enriched open snapshot may remain committed. The fake must return empty results by default, without pretending a lookup happened for historical weeks; normalize ordinary fake issues to known-empty assignees only in tests that do not exercise the unknown case. Implement a small current-week enrichment helper in `sync.go`, called before each current snapshot write; `Init` enriches its initial open set before its first transaction, and `syncWeek` enriches current open plus current-week New/Fixed issues before its transaction. Only open issues in the `linked:pr` result need GraphQL if they have a known-empty assignee list; New/Fixed issues outside the open set can be queried directly only when their assignee list is known empty. Deduplicate requested issue numbers and set known-empty PR author arrays on fresh issues that have assignees or no linked PRs. For past-week `syncWeek` scans, explicitly replace REST assignee and PR-author slices with nil before `UpsertIssues` so historical writes update counts, titles, and labels without changing ownership; `COALESCE` in the upsert then preserves the saved non-null owner columns. Set `OwnershipRecorded` when current open ownership was successfully resolved, and preserve it on past-week rebuilds. Run `go test ./pkg/issuestats -run 'TestInit|TestSync|TestLinkedPR|Test.*Ownership' -count=1`.

### Milestone 3: JSON summary and web page

Write failing tests in `pkg/issuestats/summary_test.go` for current-week ownership categories under repo/severity filters, multi-owner overlap, merged identity counts, top-five tie order, zero open issues with a completion marker, and legacy/mixed-repo unknowns. Add `OwnershipSummary` and `OwnerCount` types in `summary.go`; add owner fields to `ListedIssue`; compute coverage from the same filtered current open snapshot used for `ExistingOpen`, counting each issue once by precedence, and rank distinct people by descending issue count then case-insensitive login. Keep the result null when any selected initialized repo has `OwnershipRecorded == false`. Run `go test ./pkg/issuestats -run 'TestSummarize|Test.*Ownership' -count=1`.

Write failing Node tests in `pkg/issuestats/web/index.test.cjs` for the owner panel's three counts/top owners and unknown state, and the drawer's assignee, PR fallback, unassigned, and legacy labels. Verify profile and avatar URLs are accepted only when safe, and that the rendered avatar has alt text. Extend the existing DOM harness only where needed for these behaviors. In `web/index.html`, add the panel after `.trend-grid` and before Components; render three counts and up to five owner rows with avatars and IDs, and a note about overlap. Add the ownership line under each issue title without changing the number column. Use `textContent` and DOM creation for user-supplied names; allow only `https://avatars.githubusercontent.com/` avatar URLs and valid GitHub logins for profile links, with a neutral avatar fallback. Keep the panel responsive at 390px. Run `node --test pkg/issuestats/web/index.test.cjs`.

### Milestone 4: End-to-end verification

Run `gofmt -w` only on changed Go files. Run `go test ./...`, `node --test pkg/issuestats/web/index.test.cjs`, and `git diff --check`; all must exit zero. Inspect the diff against this plan and the approved design. Create a temporary copy of the local SQLite file, populate illustrative ownership only in that copy, and serve it on a temporary localhost port. In a browser, verify the owner panel appears between trends and Components, filters update its numbers, the drawer shows IDs and avatars, and a 390px viewport has no horizontal document overflow. Stop the temporary server and remove only the temporary fixture. Do not run init/sync against the user's database as a test.

## Concrete Steps

Work from `/Users/jujiajia/code/frieren-clone` on `main`. At each milestone, write one failing behavior test, run it to see the expected failure, implement the minimum, then rerun the focused test. Use `go test ./pkg/issuestats -count=1` to catch package interactions after each Go milestone. The full final commands are:

    go test ./...
    node --test pkg/issuestats/web/index.test.cjs
    git diff --check

Expected output contains `ok github.com/D3Hunter/frieren-clone/pkg/issuestats`, Node reports zero failures, and `git diff --check` prints nothing. No command needs the user's real GitHub token; HTTP tests use `httptest.Server`.

For visual inspection, create a fixture with the user's existing config and a SQLite backup, touching only temporary files. The following commands run from `/Users/jujiajia/code/frieren-clone` and require no GitHub token:

    export ISSUE_VIS_TMP="$(mktemp -d)"
    python3 - "$ISSUE_VIS_TMP" <<'PY'
    import calendar, datetime, json, pathlib, re, sqlite3, sys, tomllib, zoneinfo
    out = pathlib.Path(sys.argv[1])
    source = pathlib.Path.home() / '.issuestats'
    live = sqlite3.connect(f'file:{source / "issuestats.db"}?mode=ro', uri=True)
    copy = sqlite3.connect(out / 'issuestats.db')
    live.backup(copy)
    live.close()
    for table, name, definition in [
        ('issues', 'assignees_json', 'TEXT'),
        ('issues', 'pr_authors_json', 'TEXT'),
        ('week_stats', 'ownership_recorded', 'INTEGER NOT NULL DEFAULT 0'),
    ]:
        if name not in [row[1] for row in copy.execute(f'PRAGMA table_info({table})')]:
            copy.execute(f'ALTER TABLE {table} ADD COLUMN {name} {definition}')
    config = (source / 'issuestats.toml').read_text()
    parsed = tomllib.loads(config)
    today = datetime.datetime.now(zoneinfo.ZoneInfo(parsed['timezone'])).date()
    start_day = list(calendar.day_name).index(parsed['week_start'])
    week = (today - datetime.timedelta(days=(today.weekday() - start_day) % 7)).isoformat()
    saved_week = copy.execute('SELECT MAX(week_start) FROM week_snapshots').fetchone()[0]
    if saved_week is None:
        raise SystemExit('need a saved open snapshot for visual fixture')
    if week != saved_week:
        copy.execute('DELETE FROM week_snapshots WHERE week_start = ?', (week,))
        copy.execute('INSERT INTO week_snapshots(repo_id, week_start, number, severity, linked_pr) SELECT repo_id, ?, number, severity, linked_pr FROM week_snapshots WHERE week_start = ?', (week, saved_week))
        copy.execute('DELETE FROM week_stats WHERE week_start = ?', (week,))
        copy.execute('INSERT INTO week_stats(repo_id, week_start, new_count, fixed_count, open_count, scanned_at, severity_recorded, linked_pr_recorded, ownership_recorded) SELECT repo_id, ?, 0, 0, open_count, ?, severity_recorded, linked_pr_recorded, 0 FROM week_stats WHERE week_start = ?', (week, datetime.datetime.now(datetime.timezone.utc).isoformat(), saved_week))
    copy.execute('UPDATE issues SET assignees_json = ?, pr_authors_json = ? WHERE EXISTS (SELECT 1 FROM week_snapshots s WHERE s.repo_id = issues.repo_id AND s.number = issues.number AND s.week_start = ?)', ('[]', '[]', week))
    rows = copy.execute('SELECT repo_id, number FROM week_snapshots WHERE week_start = ? ORDER BY repo_id, number LIMIT 2', (week,)).fetchall()
    if len(rows) < 2:
        raise SystemExit('need two open snapshot issues for visual fixture')
    avatar = 'https://avatars.githubusercontent.com/u/583231?v=4'
    copy.execute('UPDATE issues SET assignees_json = ? WHERE repo_id = ? AND number = ?', (json.dumps([{'login': 'octocat', 'avatar_url': avatar}]), *rows[0]))
    copy.execute('UPDATE issues SET pr_authors_json = ? WHERE repo_id = ? AND number = ?', (json.dumps([{'login': 'octocat', 'avatar_url': avatar}]), *rows[1]))
    copy.execute('UPDATE week_stats SET ownership_recorded = 1 WHERE week_start = ?', (week,))
    copy.commit()
    copy.close()
    config = re.sub(r'^db_path\s*=.*$', f'db_path = "{out / "issuestats.db"}"', config, flags=re.M)
    config = re.sub(r'^listen\s*=.*$', 'listen = "127.0.0.1:18080"', config, flags=re.M)
    (out / 'issuestats.toml').write_text(config)
    print('fixture week:', week, 'sample issues:', rows)
    PY
    go build -o "$ISSUE_VIS_TMP/issuestats" ./cmd/issuestats
    "$ISSUE_VIS_TMP/issuestats" serve -config "$ISSUE_VIS_TMP/issuestats.toml" > "$ISSUE_VIS_TMP/serve.log" 2>&1 &
    export ISSUE_VIS_PID=$!
    curl -fsS 'http://127.0.0.1:18080/api/summary' > "$ISSUE_VIS_TMP/summary.json"
    python3 - "$ISSUE_VIS_TMP/summary.json" <<'PY'
    import json, sys
    summary = json.load(open(sys.argv[1]))
    owner = summary['ownership']
    assert owner is not None, 'ownership still unavailable'
    assert owner['github_assigned'] + owner['pr_author_fallback'] + owner['no_owner'] == summary['existing_open']
    assert any(row['login'] == 'octocat' for row in owner['top_owners'])
    print('ownership fixture verified')
    PY

The fixture command prints the current calendar week and two issue keys. `curl` exits zero once the server is ready; if it races startup, retry the same `curl` after a moment. The Python assertion then prints `ownership fixture verified`; it fails if an unrelated server answers, the owner data is unknown, or the sample owner is absent. Open `http://127.0.0.1:18080/` and inspect the owner panel and drawer on desktop and at 390px. When done, run `kill "$ISSUE_VIS_PID"` and `rm -rf "$ISSUE_VIS_TMP"` only after checking that variable still points to the directory created above.

## Validation and Acceptance

With a synced current week, the main page shows mutually exclusive ownership coverage that sums to its filtered open count. Each top owner has an avatar, GitHub ID, and count; multiple assignees may make person counts overlap. The drawer shows all issue assignees, or distinct linked PR authors with the fallback label, or Unassigned. A migrated database shows an ownership sync prompt until a new current-week sync. A failed GraphQL lookup does not overwrite a prior current-week snapshot during `sync`. A second sync reflects changed owners. Desktop and mobile inspection show no clipped ownership content or horizontal document overflow.

## Idempotence and Recovery

Schema additions use `ensureColumn`, so opening an existing database repeatedly is safe. Init/sync can be retried after a GitHub failure. Current-week owner arrays replace prior known arrays when fresh data is available; historical upserts with null owner arrays preserve known values. A partially completed `init` may have a valid open snapshot but incomplete event backfill; rerun `init`. Browser verification uses a disposable copied database. No force push, branch creation, or worktree creation is part of this plan.

## Artifacts and Notes

Focused tests were run after each milestone. The final uncached Go suite, 53 Node tests, and diff check passed. A disposable SQLite copy served on localhost supplied browser evidence for desktop and 390px layouts; the real database was not modified. The static integration review found no critical or important defect, and its two minor avatar findings were fixed and tested.

## Revision note

Created 2026-12-17 to implement the user-approved ownership design. Revised 2026-12-17 after plan review to prevent historical scans from changing saved owners and to give exact disposable visual-fixture commands. Revised again 2026-12-17 to copy the latest snapshot into the actual current week when the saved data is older and assert the resulting ownership response. Revised again 2026-12-17 after Milestone 1 quality review to require REST-equivalent GraphQL retries, stable JSON user fields, and unknown handling for omitted assignees. Revised again 2026-12-17 to fail current-week enrichment before its transaction if REST omitted the assignee field, covering both open and New/Fixed-only issues. Updated progress 2026-12-17 after reviewed GitHub, store/sync, and summary/web milestones. Revised 2026-12-17 after final static review and browser verification to record avatar fixes and completed acceptance checks.
