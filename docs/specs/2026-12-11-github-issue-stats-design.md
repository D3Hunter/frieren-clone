# GitHub Issue Stats Design

**Date:** 2026-12-11
**Project:** `frieren-clone`
**Goal:** Add a separate command that stores GitHub issues for configured repos and shows weekly new, fixed, and open bug counts by severity and component in a browser.

This document is the approved design. Implementation planning should follow it. The command does not talk to the Feishu bot.

## 1. What the user can do

After implementation, a person can:

1. Put a GitHub token in the `GITHUB_TOKEN` environment variable and describe repos in a TOML file.
2. Run `issuestats init -config issuestats.toml` to store issues that are open at that moment and backfill weekly new and fixed movement for the current calendar month and three preceding months.
3. Run `issuestats sync -config issuestats.toml` to keep recording, week by week, issues created and closed.
4. Run `issuestats serve -config issuestats.toml` and open `http://127.0.0.1:8080` to see current open counts, a component breakdown, and weekly new and fixed stacks.

`make build` and `make run` keep building and running the Feishu bot in `cmd/frieren`. The new binary is built with `make build-issuestats`, which runs `go build -o bin/issuestats ./cmd/issuestats`.

## 2. Scope

### In scope

- A new `cmd/issuestats` binary with `init`, `sync`, and `serve`.
- TOML config for timezone, week start, database path, listen address, and one or more repos.
- One GitHub issue-search expression per repo. The command adds the repo, issue type, and the open, created, or closed window.
- A SQLite file as the database, opened in WAL mode so `serve` can read while `sync` writes.
- Weekly buckets whose start weekday defaults to Friday and is configurable.
- Severity and component breakdown from configured label lists.
- One localhost web page and one JSON summary endpoint.

### Out of scope

- Any change to Feishu messages, MCP commands, or `cmd/frieren` behavior.
- A timer inside `serve`. A person or cron runs `sync`.
- Weeks before the four-month init history window.
- A historical open-count line chart. Open snapshots are stored per week. The page shows open numbers for the current week.
- Signing in to the web page. The default listen address is loopback, and the server does not check credentials.
- GitHub App authentication. The only credential is `GITHUB_TOKEN`.
- Creating, closing, or relabeling issues.

## 3. Architecture

`cmd/issuestats` parses the subcommand and `-config` flag, builds a logger, and calls into `pkg/issuestats`. It contains no GitHub or SQL logic.

`pkg/issuestats` is one package with these files. Each file has one job.

| File | Job |
| --- | --- |
| `config.go` | Load and validate TOML. |
| `week.go` | Turn a timestamp into the week that contains it. |
| `query.go` | Build the GitHub search string for init and for one week. |
| `github.go` | Call the GitHub issue search API and return every matching issue, or an error. |
| `store.go` | Create and read the SQLite file. |
| `sync.go` | Run init and the week scan against a search client and a store. |
| `classify.go` | Assign a severity and components from labels and the current config. |
| `summary.go` | Build the page's numbers from stored rows and the current config. |
| `server.go` | Serve the HTML page and `GET /api/summary`. |
| `web/index.html` | The page. Embedded into the binary with `embed`. |

`github.go` implements this interface, and tests of `sync.go` use a fake:

```go
// SearchClient returns every issue matching one GitHub issue-search query.
type SearchClient interface {
    SearchIssues(ctx context.Context, query string) ([]Issue, error)
}
```

`SearchIssues` hides pagination and the 1000-result split. Callers either receive a complete slice or an error. They never see a partial page.

`store.go` exposes a `SQLiteStore` with `Within(ctx, fn)`, which runs `fn` inside one transaction. `sync.go` saves one repo-week inside one `Within` call. `summary.go` only reads. `server.go` calls the store and then `Summarize`. It does not classify issues itself.

The logger comes from `pkg/logging` with level `info`, format `text`, and output `stderr`. Scan logs for one repo use `logger.With(zap.String("repo", name))` and reuse that logger for every week of that repo. Per-week fields (`week_start`, `new_count`, `fixed_count`, `open_count`, `elapsed`, `err`, `query`) go on the individual log call.

Exported types and functions follow the repository doc-comment rule: the comment starts with the exported name.

## 4. Config

`issuestats.example.toml` at the repository root is a copy-paste example. The real token is not in that file.

```toml
timezone = "Asia/Shanghai"
week_start = "Friday"
db_path = "~/.issuestats/issuestats.db"
listen = "127.0.0.1:8080"

[[repo]]
name = "owner/name"
query = 'label:type/bug'
severity_labels = ["minor", "moderate", "major"]
component_labels = ["sql", "storage", "planner"]
```

Defaults when a field is omitted:

| Field | Default |
| --- | --- |
| `timezone` | `Asia/Shanghai` |
| `week_start` | `Friday` |
| `db_path` | `~/.issuestats/issuestats.db` |
| `listen` | `127.0.0.1:8080` |
| `-config` | `issuestats.toml` |
| `severity_labels` | empty |
| `component_labels` | empty |

A `db_path` that starts with `~/` is expanded to the current user's home directory. Any other relative path is relative to the process working directory. `init` and `sync` create the parent directory when it is missing. `serve` still does not create the database file. `GITHUB_TOKEN` is read from the environment by `init` and `sync`. `serve` does not read the token.

`Load` rejects the file before any GitHub call when:

- `timezone` is not an IANA name accepted by `time.LoadLocation`.
- `week_start` is not a weekday name. Names are matched case-insensitively and stored as `Monday` through `Sunday`.
- `listen` is not `host:port`.
- There is no `[[repo]]` entry.
- Two repos have the same `name`.
- `name` does not contain exactly one `/`, or either side is empty or contains whitespace.
- `query` is empty after trimming.
- A whitespace-delimited query token, after stripping a leading `-` or `(`, starts with `repo:`, `is:open`, `is:closed`, `created:`, or `closed:`. The check is case-insensitive. `label:closed` and `label:created-at` stay allowed because the token starts with `label:`.
- The same repo lists one label in both `severity_labels` and `component_labels`. Label comparison is case-insensitive.
- A label is repeated inside one list.

An empty severity list means every issue has severity `other`. An empty component list means every issue has component `other`.

`.gitignore` gains `issuestats.db`, `issuestats.db-wal`, and `issuestats.db-shm`.

## 5. Weeks

A week is a half-open interval in the configured timezone: `[start, start+7 days)`. `start` is the latest `week_start` weekday at 00:00:00 that is less than or equal to the timestamp. A timestamp that falls exactly on Friday 00:00:00 belongs to the week that starts at that instant.

The stored week key is `start` formatted as `2006-01-02` in that timezone. The current week is the week that contains the clock time of the command.

`init` records `initialized_at` in UTC. It scans from the week containing the first day of the current calendar month minus three months through the current week. The first weekly bucket may begin before that month. `sync` walks from the earliest saved stats week, or the init week when there is no earlier one, through the current week.

## 6. GitHub queries

For repo `owner/name` and configured expression `{query}`:

- Open snapshot: `repo:owner/name is:issue is:open {query}`
- Created candidates for a week: `repo:owner/name is:issue created:{from}..{to} {query}`
- Closed candidates for a week: `repo:owner/name is:issue closed:{from}..{to} {query}`

`{from}` and `{to}` are inclusive calendar dates. They cover the week expanded by 24 hours on both sides, then converted to UTC dates:

- `from` is the UTC date of `start - 24h`.
- `to` is the UTC date of `end + 24h`.

The search window is only a candidate fetch. An issue is `new` for a week when its `created_at` falls inside `[start, end)`. An issue is `fixed` for a week when its `closed_at` is non-null and falls inside `[start, end)`. The same issue is both when both timestamps fall inside the week. Timestamps are interpreted in the configured timezone for that comparison.

Pull requests are dropped. A search item with a `pull_request` field is not an issue.

## 7. GitHub client

The client sends:

```text
GET https://api.github.com/search/issues?q={query}&per_page=100&page={n}
Authorization: Bearer {GITHUB_TOKEN}
Accept: application/vnd.github+json
X-GitHub-Api-Version: 2022-11-28
User-Agent: issuestats
```

Each kept item stores `number`, `title`, `html_url`, `state`, `created_at`, `closed_at`, and `labels[].name`.

If `total_count` is less than or equal to 1000, the client follows `page` until the items are exhausted.

If `total_count` is greater than 1000, the client does not read past the first page of that response. It splits the date range in half and searches both halves.

- When the query already has `created:A..B` or `closed:A..B`, that qualifier is replaced by the two halves. The other words in the query stay.
- When the query has no date range, which is the open snapshot, the client adds `created:1970-01-01..{utc date of now plus one day}` and splits that range.
- The midpoint is the calendar day halfway between the two ends. A range that is already a single calendar day and still reports more than 1000 hits returns an error. The error names the repo, the qualifier, and the day.
- The two halves partition the original inclusive date range. They share no calendar day and omit no day. For `created:A..B` with midpoint day `M`, the halves are `created:A..M` and `created:{the day after M}..B`. When `M` is `B`, the range is one day and the client returns the error above. Issue numbers that appear in more than one response are kept once.

Retry policy:

- `401` and `422` are returned immediately. The `422` error includes GitHub's message and the query string.
- `403` and `429` wait for `Retry-After` when it is present, otherwise until `X-RateLimit-Reset` when `X-RateLimit-Remaining` is `0`. The client waits at most three times, then returns an error.
- `502` and `503` are retried twice, waiting one second and then two seconds.
- The token and the `Authorization` header are never written to the log. The query string may be logged.

A missing `GITHUB_TOKEN` fails in `init` and `sync` before a request is sent. The message says to set `GITHUB_TOKEN`.

## 8. Database

The driver is `modernc.org/sqlite`, which builds without CGO. On open, the store runs `PRAGMA journal_mode=WAL` and `PRAGMA busy_timeout=5000`.

```sql
CREATE TABLE repos (
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL UNIQUE,
  query TEXT NOT NULL
);

CREATE TABLE issues (
  repo_id INTEGER NOT NULL,
  number INTEGER NOT NULL,
  title TEXT NOT NULL,
  url TEXT NOT NULL,
  state TEXT NOT NULL,
  created_at TEXT NOT NULL,
  closed_at TEXT,
  labels_json TEXT NOT NULL,
  PRIMARY KEY (repo_id, number)
);

CREATE TABLE week_events (
  repo_id INTEGER NOT NULL,
  week_start TEXT NOT NULL,
  number INTEGER NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('new', 'fixed')),
  PRIMARY KEY (repo_id, week_start, number, kind)
);

CREATE TABLE week_snapshots (
  repo_id INTEGER NOT NULL,
  week_start TEXT NOT NULL,
  number INTEGER NOT NULL,
  PRIMARY KEY (repo_id, week_start, number)
);

CREATE TABLE week_stats (
  repo_id INTEGER NOT NULL,
  week_start TEXT NOT NULL,
  new_count INTEGER NOT NULL,
  fixed_count INTEGER NOT NULL,
  open_count INTEGER,
  scanned_at TEXT,
  PRIMARY KEY (repo_id, week_start)
);

CREATE TABLE repo_sync (
  repo_id INTEGER PRIMARY KEY REFERENCES repos(id),
  initialized_at TEXT NOT NULL
);

CREATE TABLE settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
```

Times in SQLite are RFC3339 UTC. `labels_json` is a JSON array of label name strings. `open_count` is null when that week has new and fixed events but no open snapshot. `open_count = 0` is a real snapshot of an empty open set, and it is different from a null `open_count`. An empty snapshot has a `week_stats` row and no `week_snapshots` rows.

The first successful `init` writes `settings` keys `timezone` and `week_start` in their own transaction before it upserts any repo or issue. A later failure does not leave repo rows without that calendar lock. A retry uses the keys already stored. Once those keys exist, `init`, `sync`, and `serve` refuse to run when the config disagrees. The error prints the stored values and the config values. Week keys stay in the calendar they were written with. Deleting the database file is how an operator starts again with a different timezone or week start.

`serve` does not create the database file. A missing file is the uninitialized page in section 13. The settings comparison runs only when those keys are already present.

Removing a repo from the config leaves its rows in the file. `serve` shows only repos still listed in the config.

## 9. Init

`init` loads config, requires the token, opens the database, and processes repos in file order.

For each repo it:

1. Upserts the `repos` row by name and refreshes the stored query text.
2. Runs the open-snapshot search.
3. In one transaction, upserts those issues, including labels, state, and timestamps, replaces `week_snapshots` for the current week with exactly those issue numbers, and sets `week_stats.open_count` to that count. A snapshot number is never written without its `issues` row in the same transaction. `new_count` and `fixed_count` stay at their previous values, or `0` when the stats row is new. `scanned_at` is left unchanged by init. Zero open issues still write the `week_stats` row with `open_count = 0`.
4. Inserts `repo_sync.initialized_at` only when that repo has no init time yet.
5. Scans the four-month weekly history for created and closed issues, using each issue's own `created_at` or `closed_at` to assign it to a week. Past weeks get movement events and counts, but no inferred open snapshot. The current week also gets movement events and a fresh open snapshot. A retry skips past weeks already scanned and scans the current week only if it has not yet been scanned.

Running `init` again refreshes the open issues and the current week's snapshot. It does not delete `week_events`. Issues that were stored earlier and are absent from the new open result keep their last stored state. They drop out of the current snapshot because the snapshot is replaced, so they are not counted as open.

## 10. Sync

`sync` requires the token. Before it searches, it checks every configured repo. If any repo has no `initialized_at`, the command exits non-zero and names each missing repo. It does not scan the repos that are already initialized.

For each initialized repo, `sync` walks weeks from the earliest saved stats week (or the init week if there is no earlier one) through the current week.

- A past week is skipped only when its `week_stats.scanned_at` is at or after the week's end. A scan made while that week was current is partial and is refreshed on a later `sync` after the week ends.
- `sync -rebuild` scans completed past weeks again.
- The current week is scanned on every `sync`, including when `-rebuild` is absent, because the week is still in progress.

For a week that is scanned, inside one transaction:

1. Search created candidates and closed candidates.
2. Keep issues whose own timestamps fall in the week, as defined in section 6.
3. Upsert those issues. The closed search updates `state` and `closed_at` from the payload.
4. Replace `week_events` for that repo and week. One issue can have a `new` row and a `fixed` row.
5. Set `new_count`, `fixed_count`, and `scanned_at`.
6. When the week is the current week, run the open-snapshot search. Upsert every returned issue, including labels, state, and timestamps, then replace `week_snapshots` with exactly those issue numbers and set `open_count` to that count. An issue that is open now, including one reopened after `init` or one that newly matches the query, gets an `issues` row here even if it was not created or closed during this week. A snapshot number is never written without its `issues` row in the same transaction. Zero open issues set `open_count = 0` and delete the week's snapshot rows.
7. When the week is a past week, leave any existing snapshot and `open_count` as they were. A past week filled in late gets new and fixed counts. Its `open_count` stays null when no snapshot was taken while that week was current. `sync` does not turn that null into `0`.

A search, split, or database error rolls that transaction back, logs the repo, week, and query, and exits non-zero. Weeks committed earlier in the same run stay committed. Later weeks are not started.

An issue closed and then reopened during the current week disappears from the fixed set on the next `sync`, because the current week's events are replaced from the latest `closed_at`. A past week last scanned before its end is refreshed once on a later `sync`; completed past weeks are left as stored. `sync -rebuild` recomputes past weeks from the timestamps GitHub returns at rebuild time, but keeps the saved labels of events already recorded for those weeks.

## 11. Classification

Current open counts use the issue's latest stored labels. Each new or fixed event saves the labels observed for that event, and historical movement uses those saved labels. A later issue relabel changes later open snapshots and events, without moving earlier trend bars. The database migration freezes existing events with the latest labels available at migration time; labels from before that observation cannot be reconstructed. Classification still uses the `severity_labels` and `component_labels` of that issue's own repo when the summary is built, so editing those lists can change the page without a rescan. Another repo's lists are not used.

Label comparison is case-insensitive.

Severity is one value. Walk that repo's `severity_labels` in list order and take the first label the issue has. If none match, use the issue's first `severity/` label. An issue with no severity label is left unlabeled and is not placed in a bucket named `other`.

Components are a set. The issue is in every configured `component_labels` entry it has, then in every other `component/` label it has. An issue with no component label is listed under its `sig/` labels. An issue with neither is omitted from the component rows. There is no `other` component.

Labels that are in neither list do not create severities or components. A status label stays off the page.

Totals count an issue once inside a single total. A component row counts it once for each of its components. Two component labels put the issue in two rows and in `new_this_week` or `fixed_this_week` once. An issue that is both new and fixed in the same week increments both the new total and the fixed total, both component columns, and both weekly stacks. The word "once" does not collapse new and fixed into a single count.

## 12. Summary numbers

`Summarize` is a pure function of the config, the selected repos, the stored issues, week events, snapshots, the severity filter, and the current time. The HTTP layer does not reimplement these rules.

Selected repos are the configured repos. `repo=all` or an empty `repo` selects every configured repo. One repo name selects that repo. A selected repo that has no `initialized_at` is not summed. When the selection includes no initialized repo, `Summarize` is not called and the HTTP layer returns the uninitialized body in section 13.

The severity display list is the union of the selected initialized repos' `severity_labels`, then any other `severity/` label present on their issues. Names are compared case-insensitively. The first spelling wins. Order is repo config order, then each repo's list order, then the extra labels alphabetically. Configured names stay even when the count is zero. An extra label is omitted when every count is zero.

The severity filter accepts `all` and any name in that display list. An omitted or empty severity means `all`. Matching is case-insensitive. Any other value is rejected by the HTTP layer before `Summarize`. A label that exists only on a repo outside the selection is rejected.

The severity open figures always use the full selected initialized set, ignoring the severity filter, so the mix stays visible. There is one figure per display-list entry. Every other number respects the filter. `all` includes every severity.

A repo has a current-week open snapshot when its `week_stats` row for the current week exists and `open_count` is not null. `open_count = 0` is a snapshot. A missing row or a null `open_count` means the open count was not observed. `Summarize` returns an error if a `week_snapshots` number has no `issues` row. `init` and `sync` prevent that by writing both in one transaction.

Open numbers use the current week's snapshot only.

- For one repo with a snapshot, `existing_open` is the number of snapshotted issues that match the severity filter. The filtered count can be `0` while `open_count` is greater than `0`. That `0` is a number, not null.
- For one repo without a snapshot, `existing_open` is null.
- For several repos, `existing_open` is the sum of the per-repo filtered counts when every selected initialized repo has a snapshot. If any of them lacks a snapshot, `existing_open` is null. The page shows those open figures as unavailable rather than a partial sum.
- The component `open` column uses the same snapshot and the same null rule.
- `severity_open` uses the same snapshot. When the snapshot is present, every display-list count is a number, including zeros. When the snapshot is unavailable, every `severity_open` value is null.

`new` and `fixed` come from `week_events` joined to issues, after the severity filter and component classification. They are present for a week even when `open_count` is null. An issue with both a `new` row and a `fixed` row increments both.

The current-week cards `new_this_week` and `fixed_this_week` are the totals for the current week. Each card counts an issue once. An issue that is both new and fixed increments both cards.

The component table has one row per configured `component_labels` entry and does not show rows for other observed labels. A configured `sig/` label is included when it appears in that list. Names are compared case-insensitively and the first spelling wins. Membership is repo config order, then each repo's list order. The rows are then ordered by open count, largest first. A null open count sorts after every number, including zero. Equal counts keep the membership order. Configured rows stay present when the count is zero. Each row has:

- `open`
- `new` and `fixed` totals for the current week
- `new_by_severity` and `fixed_by_severity` with one key per severity display-list entry, in that order

Weekly stacks cover every week from the earliest selected stats or init week through the current week. Each week has `new_by_component` and `fixed_by_component`. A repo contributes nothing before its own first stats or init week. Components with a zero count are still present so the stack colors stay stable.

## 13. HTTP page

`serve` binds `listen`, opens the database read-only in the sense that it only runs reads, and does not call GitHub. SQLite still uses the WAL settings from section 8 so a reader waits up to five seconds for a writer.

`GET /` returns the embedded page with status 200.

`GET /api/summary?repo={name|all}&severity={all|label|other}` returns JSON. An omitted `repo` means `all`. An omitted `severity` means `all`. Unknown `repo` or `severity` returns 400 with a short text body.

When the selection includes no initialized repo, the status is 200 and the body is only:

```json
{"initialized": false, "repo": "owner/name", "repos_needing_init": ["owner/name"], "repos": [{"name": "owner/name", "initialized": false}]}
```

`repo` is `all` when the selection is all repos. `repos_needing_init` lists every selected repo that has no `initialized_at`. This is the body for a missing database file, for a database where no configured repo is initialized, and for a request that names one uninitialized repo while other configured repos are already initialized. The page shows `issuestats init -config {path}` using the config path the process was started with. It does not draw charts. Both JSON bodies include `repos`, every configured repo in file order, each with its `initialized` flag. The page builds the repo select from that array, including repos that are not part of the current selection.

When at least one selected repo is initialized, the JSON body is:

```json
{
  "initialized": true,
  "repo": "all",
  "severity": "all",
  "week_start": "2026-12-11",
  "repos_needing_init": [],
  "repos": [
    {"name": "owner/name", "initialized": true}
  ],
  "existing_open": 128,
  "new_this_week": 14,
  "fixed_this_week": 9,
  "severity_open": [
    {"severity": "minor", "open": 70},
    {"severity": "moderate", "open": 38},
    {"severity": "major", "open": 14},
    {"severity": "other", "open": 6}
  ],
  "components": [
    {
      "component": "sql",
      "open": 40,
      "new": 5,
      "fixed": 2,
      "new_by_severity": {"minor": 2, "moderate": 2, "major": 1, "other": 0},
      "fixed_by_severity": {"minor": 1, "moderate": 1, "major": 0, "other": 0}
    }
  ],
  "weeks": [
    {
      "week_start": "2026-11-13",
      "new_by_component": {"sql": 4, "storage": 3, "planner": 2, "other": 2},
      "fixed_by_component": {"sql": 3, "storage": 2, "planner": 2, "other": 1}
    }
  ]
}
```

`existing_open`, each `severity_open[].open`, and each `components[].open` are JSON `null` when the current-week snapshot is unavailable. Counts are JSON numbers otherwise, including zero.

When `repo=all` and at least one selected repo is initialized, `initialized` is true and `repos_needing_init` lists the selected repos that still need `init`. The page shows that list above the charts. Sums skip those repos.

The page has:

- A repo select: `All repos`, then each configured repo.
- A severity select: `All severities`, then the severity display list from section 12. Choosing a repo rebuilds that list. If the current severity is no longer in the list, the page sets the severity to `all` and fetches again.
- One open figure per severity display-list entry. The example config shows minor, moderate, major, and other. An empty severity list shows only other.
- Three current-week figures: existing open, new, fixed.
- A component table for the current week with the severity split inside new and fixed. Rows are ordered by open count, largest first.
- An issue list for the clicked component. It opens in a fixed side panel and does not move the page, so another component row or chart slice can be clicked while the list stays put. Each row shows the issue number, title, and a link to the stored GitHub URL. Issues are ordered by issue number descending. The panel can show that component's open snapshot, issues new this week, or issues fixed this week.
- A stacked bar chart of new issues by week and component.
- A stacked bar chart of fixed issues by week and component.

Changing either select fetches `/api/summary` again. There is no sync button. The chart script is in the embedded page and uses no external network. Stack colors follow component order. The same component keeps the same color on both charts. Hovering a bar or a table row lists that row's counts.

When open numbers are null, those cells render as an em dash and the page says that the open count appears after `init` or `sync` runs during the current week.

## 14. Failures

| Situation | Result |
| --- | --- |
| Bad config | Exit before GitHub or database writes. Name the field. |
| Missing token on `init` or `sync` | Exit before GitHub. |
| `sync` with an uninitialized repo | Exit before GitHub. Name every such repo. |
| GitHub `401` or `422` | Exit. Include the status and, for `422`, the query. |
| Rate limit after three waits | Roll back the current week and exit. |
| Single day still over 1000 hits | Roll back that week and exit. Name the repo, qualifier, and day. |
| Database error mid-week | Roll back that week and exit. |
| `serve` cannot bind | Exit and include the listen address. |
| Config timezone or week start differs from `settings` | Exit 1 before GitHub. Print both values. |
| `serve` selection has no initialized repo | HTTP 200 uninitialized body from section 13. |
| Unknown summary query | HTTP 400. |
| Snapshot number without an `issues` row | HTTP 500. |

Exit code `2` is reserved for usage mistakes: unknown subcommand or a bad flag. Config, GitHub, and database failures exit `1`.

## 15. Tests

`go test ./...` covers the new package and the existing packages.

Config tests: defaults, Friday and a custom weekday, rejection of each forbidden query prefix, rejection of a label listed as both severity and component, rejection of a duplicated repo name, and acceptance of `label:closed`.

Week tests: a timestamp just before Friday 00:00 in `Asia/Shanghai` belongs to the previous week; exactly Friday 00:00 starts the new week; a configured Monday start moves the boundary; the stored key is the start date in that timezone.

Query tests: the open, created, and closed strings contain `repo:` and `is:issue` once; the user expression is appended unchanged; the created range covers the 24-hour pad.

Client tests use `httptest`. They check bearer auth, pagination, dropping pull requests, splitting when `total_count` is 1001, failing a single day that is still over 1000, and three rate-limit waits followed by an error. They also check that a retry log does not contain the token.

Store tests use a temporary database file. They upsert an issue, replace a week's events, store both `new` and `fixed` for one number, replace a snapshot, and roll back a failed `Within`.

Sync tests use a fake `SearchClient`. They show that:

- `init` stores the open issues, including labels, and the current-week snapshot, and backfills created and closed events for four calendar months.
- `init` of an empty open set writes `open_count = 0` and no snapshot rows.
- The current-week open search during `sync` upserts labels for an issue that was not created or closed in that week, and every snapshot number has an `issues` row.
- A second `init` replaces the snapshot and keeps existing week events.
- `sync` records new and fixed, including one issue that is both.
- `sync` does not request a week before the first saved stats or init week.
- A later `sync` revisits a past week whose `scanned_at` is before its end, then skips it on subsequent runs and still searches the current week.
- `sync -rebuild` searches that past week again and does not replace its snapshot.
- A failed search leaves the week without `scanned_at`, and the previous week remains.
- `sync` on a repo with no `initialized_at` returns before any search.

Summary tests use rows in memory, no HTTP. They show that:

- The first matching severity on the issue's own repo wins. The other repo's severity list is ignored.
- A missing severity stays unlabeled. The component table shows only configured labels, including a `sig/` label when explicitly configured; an unconfigured `component/` label does not create a table row.
- An issue with `sql` and `storage` is in both component rows and once in `new_this_week`.
- An issue that is both new and fixed increments both cards and both stacks.
- A severity filter of `major` narrows the table and the weekly stacks, while `severity_open` still lists the whole display list.
- `existing_open` is `0` when the current week has `open_count = 0`.
- `existing_open` is null when the current week has no `week_stats` row or a null `open_count`, including when one of two selected repos is in that state.
- A filtered severity with no matching open issues is `0`, not null, when the snapshot exists.
- A week before a repo's init week adds nothing from that repo.

Server tests use `httptest`. They check the uninitialized JSON for a database with no initialized repo, the same shape when the request names one uninitialized repo while another repo is initialized, a 400 for an unknown repo or severity, a default of `all` when `severity` is omitted, and a 200 summary that matches `Summarize` for the same rows.

A test also refuses `init`, `sync`, and `serve` when `settings.timezone` or `settings.week_start` disagrees with the config.

The embedded page is checked by a test that the HTML contains the repo select, the severity select, and both chart headings. Visual layout is also checked by starting `serve` against a fixture database and loading `/` during implementation.

## 16. Command examples

```text
export GITHUB_TOKEN=...
issuestats init -config issuestats.toml
issuestats sync -config issuestats.toml
issuestats sync -config issuestats.toml -rebuild
issuestats serve -config issuestats.toml
```

`init` logs one line per repo with `repo` and `open_count`. `sync` logs one line per scanned week with `repo`, `week_start`, `new_count`, `fixed_count`, and `open_count` when a snapshot was written. `serve` logs the listen address when it binds.
