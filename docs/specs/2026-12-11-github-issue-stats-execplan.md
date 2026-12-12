# Add the GitHub issue stats command

This ExecPlan is a living document. The sections `Progress`, `Surprises & Discoveries`, `Decision Log`, and `Outcomes & Retrospective` must be kept up to date as work proceeds.

The file `PLANS.md` at the repository root is checked in. This document is maintained in accordance with `PLANS.md`.

The approved behavior contract is `docs/specs/2026-12-11-github-issue-stats-design.md`. This plan repeats the contracts an implementer needs. If a later code change requires a behavior change, update both files and add a Decision Log entry here.

For agentic workers: implement with superpowers:subagent-driven-development when subagents are available, otherwise superpowers:executing-plans. Steps inside each chunk use checkbox syntax for tracking. Write a failing test, run it, then write the code that makes it pass.

Goal: a separate `issuestats` command stores GitHub issues for configured repos and serves a localhost page of open, new, and fixed bug counts by severity and component.

Architecture: `cmd/issuestats` only parses flags and calls `pkg/issuestats`. That package loads TOML, computes weeks, builds GitHub search strings, fetches issues, stores them in one SQLite file, and serves one HTML page from the stored rows. `init` and `sync` write the file. `serve` only reads it.

Tech stack: Go 1.23, module `github.com/D3Hunter/frieren-clone`, `github.com/BurntSushi/toml` (already required), `modernc.org/sqlite` (pure Go, no CGO), `go.uber.org/zap` through the existing `pkg/logging` package, and the standard `net/http` and `embed` packages.

## Purpose / Big Picture

A person tracking bugs across one or more GitHub repos can describe each repo with a GitHub issue search expression, run an initial snapshot of issues that are open today, and then scan forward week by week. Weeks start on Friday unless the config names another weekday. The browser page shows how many bugs are open, how many were created this week, how many were closed this week, and those new and fixed counts split by component and severity.

The Feishu bot in `cmd/frieren` stays as it is. `make build` still builds that bot. The new binary is `bin/issuestats`.

After the work, this is the visible check. From the repository root, with a real `GITHUB_TOKEN` and a config that names a repo whose current open set is small enough to finish quickly:

    export GITHUB_TOKEN=...
    go run ./cmd/issuestats init -config issuestats.example.toml
    go run ./cmd/issuestats sync -config issuestats.example.toml
    go run ./cmd/issuestats serve -config issuestats.example.toml

Opening `http://127.0.0.1:8080` shows the repo select, the severity select, open counts, and the new and fixed charts. `go test ./...` passes.

## Progress

- [x] (2026-12-11 10:50Z) Design spec approved at `docs/specs/2026-12-11-github-issue-stats-design.md`.
- [x] (2026-12-11 13:10Z) Chunk 1: config, week boundaries, query strings, and classification, with failing tests first.
- [x] (2026-12-11 13:20Z) Chunk 2: SQLite store, GitHub client, and init/sync.
- [x] (2026-12-11 13:40Z) Chunk 3: summary JSON, HTTP page, command entrypoint, example config, Makefile target, and gitignore.
- [x] (2026-12-11 13:40Z) `go test ./...` passes from the repository root.
- [x] (2026-12-11 13:25Z) A fixture database served locally shows the page sections named in Validation and Acceptance.

## Surprises & Discoveries

- Observation: `modernc.org/sqlite` v1.64.0 requires Go 1.26. This module is Go 1.23.2, so the driver is pinned to v1.34.5.
  Evidence: `go get modernc.org/sqlite` failed with a Go 1.26 requirement; `go get modernc.org/sqlite@v1.34.5` succeeded.

- Observation: `go test` must run with `GOTOOLCHAIN=local`. The default toolchain tries to download Go 1.25.12 and the proxy rejects that download.
  Evidence: `go test` without `GOTOOLCHAIN=local` exited while fetching `go1.25.12`.

## Decision Log

- Decision: The command is a new binary, `issuestats`, with subcommands `init`, `sync`, and `serve`. The page only reads SQLite. GitHub calls stay in `init` and `sync`.
  Rationale: The user chose a file database and a browser view, and chose to keep scanning separate from the page so a slow GitHub call does not take the page down.
  Date/Author: 2026-12-11, design conversation

- Decision: `init` stores issues that are open at init time. It does not walk weeks before that. `sync` records issues created in a week as new and issues closed in that week as fixed, from the init week through the current week.
  Rationale: The user chose a forward-only trend. Same-week create and close counts as both new and fixed.
  Date/Author: 2026-12-11, design conversation

- Decision: Each repo stores one GitHub issue search expression. The command adds `repo:`, `is:issue`, and the open, created, or closed window. The expression must not already contain those qualifiers.
  Rationale: The user asked for GitHub's own filter syntax instead of a homemade AND/OR label schema.
  Date/Author: 2026-12-11, design conversation

- Decision: The default week starts Friday 00:00 in `Asia/Shanghai` and runs until the next Friday. `week_start` and `timezone` are config fields. Once the database has settings, a different timezone or week start is refused.
  Rationale: The user asked for Friday as the default and for the start day to be configurable. Stored week keys are calendar dates, so changing the calendar later would mix two definitions.
  Date/Author: 2026-12-11, design conversation

- Decision: Severity and component come from per-repo label lists. The page shows one open figure per severity, including `other`, and splits new and fixed by component, with a severity split inside each component row. Weekly charts are stacked by component.
  Rationale: The user wants bug tracking by minor, moderate, major, and other, and wants the new and fixed area decomposed by component labels.
  Date/Author: 2026-12-11, design conversation

- Decision: Plan files for this repository live under `docs/specs`, not `docs/superpowers/plans`.
  Rationale: `AGENTS.md` overrides the writing-plans default output location.
  Date/Author: 2026-12-11, repository rule

## Outcomes & Retrospective

`issuestats init`, `sync`, and `serve` are implemented. `go test ./...` passes. A fixture database served at `127.0.0.1:18080` showed the repo and severity selects, the open figures, the component table with the severity split, and both weekly stacks. Filtering to `major` narrowed the table and stacks while the severity open figures stayed unfiltered. An uninitialized repo showed `issuestats init -config` and hid the charts. A null open count rendered as an em dash with the sentence that the open count appears after init or sync runs during the current week.

## Context and Orientation

The repository is a Go module, `github.com/D3Hunter/frieren-clone`, rooted at the working tree that contains this file. Today the only command is `cmd/frieren`, a Feishu bot. Shared packages live under `pkg/`. Logging is `pkg/logging.New` with `Options{Level, Format, OutputPath}`. Passing `OutputPath: "stderr"` logs to standard error. Config files elsewhere use `github.com/BurntSushi/toml`. There is no SQLite driver yet. `Makefile` builds the bot as `bin/frieren`. Do not change `make build` or `make run`.

Terms used here:

A week is the half-open interval from the configured weekday at 00:00 in the configured timezone, through the same weekday seven days later. The stored week key is that start date, `YYYY-MM-DD`, in that timezone. The default start weekday is Friday.

New means the issue's `created_at` falls inside the week. Fixed means `closed_at` falls inside the week. Both can be true for one issue.

An open snapshot is the set of issues the open search returned for the current week, plus `week_stats.open_count`. Zero is a real snapshot. A missing stats row or a null `open_count` means nobody observed the open set that week.

Severity is one label from that repo's `severity_labels`, first match in list order, or `other`. Components are every label from that repo's `component_labels` that the issue has, or the single component `other`. Comparison is case-insensitive. Totals count an issue once. Component rows count it once per component. New and fixed are separate totals.

The GitHub search API is `GET https://api.github.com/search/issues`. It returns at most 1000 hits for one query. Larger sets must be split by date. The token is the environment variable `GITHUB_TOKEN` and is never logged.

## Interfaces and Dependencies

Add `modernc.org/sqlite` with `go get modernc.org/sqlite`. Open it through `database/sql` with driver name `sqlite`. After open, execute `PRAGMA journal_mode=WAL` and `PRAGMA busy_timeout=5000`.

In `pkg/issuestats/doc.go`, a package comment starts with `Package issuestats`.

In `pkg/issuestats/config.go`:

    type RepoConfig struct {
        Name             string   `toml:"name"`
        Query            string   `toml:"query"`
        SeverityLabels   []string `toml:"severity_labels"`
        ComponentLabels  []string `toml:"component_labels"`
    }

    type Config struct {
        Timezone  string       `toml:"timezone"`
        WeekStart string       `toml:"week_start"`
        DBPath    string       `toml:"db_path"`
        Listen    string       `toml:"listen"`
        Repos     []RepoConfig `toml:"repo"`
        Location  *time.Location `toml:"-"`
        Weekday   time.Weekday   `toml:"-"`
    }

    func LoadConfig(path string) (Config, error)

`LoadConfig` applies the defaults from the design spec, then validates. Weekday names match case-insensitively and are stored in `Config.Weekday`. `Config.WeekStart` is rewritten to the canonical English name, `Friday` for the default.

In `pkg/issuestats/week.go`:

    type Week struct {
        Start time.Time // inclusive, in Location
        End   time.Time // exclusive
        Key   string    // Start formatted 2006-01-02 in Location
    }

    func WeekContaining(t time.Time, loc *time.Location, start time.Weekday) Week
    func WeeksFrom(first, through Week) []Week

In `pkg/issuestats/query.go`:

    func ValidateUserQuery(query string) error
    func OpenQuery(repo, userQuery string) string
    func CreatedQuery(repo, userQuery string, week Week) string
    func ClosedQuery(repo, userQuery string, week Week) string

`CreatedQuery` and `ClosedQuery` use the padded UTC dates from the design spec.

In `pkg/issuestats/classify.go`:

    func Severity(labels, severityLabels []string) string
    func Components(labels, componentLabels []string) []string

`Components` returns the matching configured names in list order, or `[]string{"other"}` when none match.

In `pkg/issuestats/github.go`:

    type Issue struct {
        Number    int
        Title     string
        URL       string
        State     string
        CreatedAt time.Time
        ClosedAt  *time.Time
        Labels    []string
    }

    type SearchClient interface {
        SearchIssues(ctx context.Context, query string) ([]Issue, error)
    }

    type GitHubClient struct { /* token, http client, now func, logger */ }

    func NewGitHubClient(token string, httpClient *http.Client, now func() time.Time, logger *zap.Logger) *GitHubClient
    func (c *GitHubClient) SearchIssues(ctx context.Context, query string) ([]Issue, error)

In `pkg/issuestats/store.go`, `Open(path string) (*SQLiteStore, error)` creates the schema if needed. `Within(ctx, fn func(tx *Tx) error) error` commits when `fn` returns nil and rolls back otherwise. The transaction methods used by sync are `UpsertRepo`, `Settings`, `SaveSettings`, `InitializedAt`, `MarkInitialized`, `UpsertIssues`, `ReplaceWeekEvents`, `ReplaceSnapshot`, `PutWeekStats`, and `WeekScanned`. Read methods used by the server are `LoadIssues`, `LoadEvents`, `LoadSnapshots`, and `LoadStats`.

In `pkg/issuestats/sync.go`:

    func Init(ctx context.Context, cfg Config, client SearchClient, store *SQLiteStore, now time.Time, logger *zap.Logger) error
    func Sync(ctx context.Context, cfg Config, client SearchClient, store *SQLiteStore, now time.Time, rebuild bool, logger *zap.Logger) error

In `pkg/issuestats/summary.go`:

    func Summarize(cfg Config, repoFilter, severityFilter string, now time.Time, rows StoredRows) (Summary, error)

`Summary` matches the JSON object in the design spec, including `repos` for every configured repo. Use `json` tags. Pointer fields (`*int`) represent JSON null for open counts.

In `pkg/issuestats/server.go`:

    func NewHandler(cfg Config, configPath string, store *SQLiteStore, now func() time.Time) http.Handler
    func Serve(ctx context.Context, cfg Config, configPath string, logger *zap.Logger) error

`web/index.html` is embedded and served at `GET /`. `NewHandler` accepts a nil store when the database file is absent. `Serve` checks `cfg.DBPath` itself: a missing file still listens and uses a nil store; an existing file is opened, and a settings mismatch returns before `Listen`.

Every exported type, function, and method has a doc comment that starts with its name. A branch that exists because of a GitHub quirk or a guard gets a comment that says why. Examples: the 1000-hit split, the forbidden-qualifier check, and the refusal to rewrite a past week's snapshot.

Logging: for each repo, `logger.With(zap.String("repo", name))` is reused across that repo's weeks. Week fields go on the log call.

## Chunk 1: Config, weeks, queries, and classification

This chunk creates pure functions and their tests. No database and no network. At the end, `go test ./pkg/issuestats -count=1` passes and covers only these files.

Files to create:

- `pkg/issuestats/doc.go`
- `pkg/issuestats/config.go`
- `pkg/issuestats/config_test.go`
- `pkg/issuestats/week.go`
- `pkg/issuestats/week_test.go`
- `pkg/issuestats/query.go`
- `pkg/issuestats/query_test.go`
- `pkg/issuestats/classify.go`
- `pkg/issuestats/classify_test.go`

- [x] Step 1. Write `config_test.go` first. One table test loads a temp TOML file. Cases:

    - Empty file yields timezone `Asia/Shanghai`, week start Friday, db path `~/.issuestats/issuestats.db` expanded to the home directory, listen `127.0.0.1:8080`, and an error because there is no repo.
    - `week_start = "Monday"` loads `time.Monday` and canonical `Monday`. `week_start = "friday"` loads `time.Friday` and canonical `Friday`.
    - An unknown IANA timezone is rejected. `listen = "not-an-address"` is rejected. A query that is empty after trimming is rejected.
    - Repo names `a/`, `/b`, `a/b `, and `a/b/c` are rejected. A name with no slash is rejected.
    - A repo `owner/name` with query `label:type/bug` loads.
    - Queries `is:open`, `-is:closed`, `(created:2020-01-01..2020-01-02`, `repo:a/b`, and `CLOSED:` are rejected. `label:closed` and `label:created-at` are accepted.
    - The same label in `severity_labels` and `component_labels`, ignoring case, is rejected. A label repeated inside one list, ignoring case, is rejected.
    - A repeated repo name is rejected.

    Run from the repository root:

        go test ./pkg/issuestats -count=1 -run TestLoadConfig

    Expected before implementation: fail to compile, or fail because `LoadConfig` does not exist.

- [x] Step 2. Implement `LoadConfig` so that test passes. Parse with `toml.Unmarshal`. Defaults apply when the field is empty. Validation failures name the field in the error string. Run the same test and expect `ok`.

- [x] Step 3. Write `week_test.go`. Use `Asia/Shanghai`.

    - `2026-12-10 23:59:59` belongs to the week whose key is `2026-12-04` when the start weekday is Friday.
    - `2026-12-11 00:00:00` belongs to the week whose key is `2026-12-11`.
    - The same instant with Monday as the start weekday belongs to the week whose key is `2026-12-07`.
    - `WeeksFrom` an init week of `2026-12-11` through the week of `2026-12-25` returns exactly `2026-12-11`, `2026-12-18`, `2026-12-25`.

    Run `go test ./pkg/issuestats -count=1 -run TestWeek` and expect failure, then implement `WeekContaining` and `WeeksFrom` and expect `ok`.

    `WeekContaining` converts `t` into `loc`, then walks backward at most six days to the configured weekday, and sets the clock to 00:00:00. `End` is `Start.AddDate(0, 0, 7)`.

- [x] Step 4. Write `query_test.go`.

    - `OpenQuery("pingcap/tidb", "label:type/bug")` equals `repo:pingcap/tidb is:issue is:open label:type/bug`.
    - For the Friday week starting `2026-12-11` 00:00 in `Asia/Shanghai`, `CreatedQuery` equals `repo:pingcap/tidb is:issue created:2026-12-09..2026-12-18 label:type/bug`.
    - `ClosedQuery` for that same week equals `repo:pingcap/tidb is:issue closed:2026-12-09..2026-12-18 label:type/bug`.
    - `repo:` and `is:issue` each appear once.

    Run `go test ./pkg/issuestats -count=1 -run TestQuery`, expect failure, implement, expect `ok`.

- [x] Step 5. Write `classify_test.go`.

    - Labels `major`, `sql` against severity list `minor`, `moderate`, `major` return severity `major`.
    - Issue label `Major` against configured `major` returns the configured spelling `major`.
    - Labels `minor`, `major` return `minor` because `minor` is first.
    - No severity label returns `other`. An empty severity list returns `other`.
    - Component list `sql`, `storage` and labels `SQL`, `storage`, `status/open` return `sql`, `storage` in configured order. The returned names use the configured spelling.
    - No component label returns only `other`.

    Run `go test ./pkg/issuestats -count=1 -run TestClassify`, expect failure, implement, expect `ok`.

- [x] Step 6. Run `go test ./pkg/issuestats -count=1`. Expected: all tests in the package pass. `gofmt` the files.

## Chunk 2: Store, GitHub client, and sync

This chunk adds the database, the HTTP client, and the two write commands as library functions. `cmd/issuestats` is still absent. Tests use a temporary database file and `httptest`. No test calls the real GitHub API.

Files to create:

- `pkg/issuestats/store.go`
- `pkg/issuestats/store_test.go`
- `pkg/issuestats/github.go`
- `pkg/issuestats/github_test.go`
- `pkg/issuestats/sync.go`
- `pkg/issuestats/sync_test.go`

- [x] Step 1. Add the driver from the repository root:

        go get modernc.org/sqlite

    Expected: `go.mod` and `go.sum` gain `modernc.org/sqlite`. Do not upgrade unrelated modules.

- [x] Step 2. Write store tests against a temp file path from `t.TempDir()`.

    - `Open` creates the tables from the design spec, including `settings`.
    - `SaveSettings` then `Settings` round-trips timezone and week start.
    - `UpsertIssues` then a second upsert changes the title and labels.
    - `ReplaceWeekEvents` stores both `new` and `fixed` for one issue number, and a second replace removes a kind that was not in the new set.
    - `PutWeekStats` with a nil open count writes SQL NULL for `open_count` on a `week_stats` row that still has `new_count`, `fixed_count`, and `scanned_at`. A later read reports the open count as not present. `PutWeekStats` with `open_count` 0 leaves a stats row whose open count is zero rather than null.
    - `Within` that returns an error does not keep the issue inserted inside that callback.

    Run `go test ./pkg/issuestats -count=1 -run TestStore`. Expected: fail. Implement `store.go` so it passes.

    Schema SQL is the SQL in the design spec section 8. Store times as RFC3339 UTC. Store labels as a JSON array.

- [x] Step 3. Write GitHub client tests with `httptest.NewServer`.

    - A query returns two pages and the client concatenates them. The request has `Authorization: Bearer test-token`, `Accept: application/vnd.github+json`, `User-Agent: issuestats`, and `X-GitHub-Api-Version: 2022-11-28`. An item with a `pull_request` object is dropped.
    - The request uses `per_page=100`. When `total_count` is greater than 1000, the client does not request `page=2` for that query.
    - `total_count` 1001 on `created:2026-12-01..2026-12-10` causes two follow-up queries whose date ranges share no day and cover every day of the original range. Duplicate issue numbers are returned once. A half that still reports more than 1000 is split again.
    - The same half-split applies to a `closed:A..B` qualifier.
    - `total_count` 1001 on a one-day range returns an error that contains the repo, the qualifier, and the day.
    - An open query with no date and `total_count` 1001 gains a `created:` qualifier and is split.
    - `401` returns immediately. `422` returns immediately and the error contains GitHub's message and the query string.
    - `403` or `429` with no `Retry-After` and `X-RateLimit-Remaining: 0` waits until `X-RateLimit-Reset`. Three `429` responses that exhaust the wait budget return an error.
    - `502` and `503` retry twice. The injected wait function records delays of one second and then two seconds.
    - The test logger's output does not contain the token. Inject the wait through a function field defaulting to `time.Sleep`, and the test replaces it with a function that records the delay and returns immediately. Do not sleep for a real rate-limit window.

    Run `go test ./pkg/issuestats -count=1 -run TestGitHub`. Expected: fail. Implement `SearchIssues` so it passes.

    The split rule: midpoint day `M` of `A..B` yields `A..M` and the next day through `B`. When `M` is `B`, return the single-day error. A query with no `created:` or `closed:` range, when over 1000, is searched again with `created:1970-01-01..{UTC date of now plus one day}` and then split. Parse `created_at` and `closed_at` as RFC3339. A null `closed_at` becomes a nil pointer.

- [x] Step 4. Write sync tests with a fake `SearchClient` that records queries and returns scripted issues. Use timezone `Asia/Shanghai` and week start Friday. Fix `now` at `2026-12-11 15:00:00 +08:00`, so the current week key is `2026-12-11`.

    - `Init` requests only the open query, writes issues with their labels, writes `open_count` equal to the result length, and writes settings before any repo row. An empty open result writes `open_count` 0 and no snapshot rows. A second `Init` replaces the snapshot, keeps a pre-seeded `week_events` row, and does not change that week's `new_count`, `fixed_count`, `scanned_at`, or `initialized_at`.
    - An issue whose `created_at` falls in the 24-hour search pad but outside `[start, end)` produces no event row.
    - `Sync` before `Init` returns an error. When two configured repos are uninitialized, the error names both, and the client records no search.
    - After init at that `now`, `Sync` requests created and closed for week `2026-12-11` and the open query again. The week walk is `WeeksFrom` of the week containing `initialized_at` through the week containing `now`. An issue created and closed inside the week produces two event rows. An issue returned only by the open query is upserted with its labels and appears in the snapshot. A second `Sync` in that same week runs the open search again.
    - Move `now` to `2026-12-18 15:00:00 +08:00` and sync again. The new current week is searched. The previous week is not searched when `scanned_at` is set. Filling a missed past week writes new and fixed counts and leaves `open_count` null. `Sync` with `rebuild` true searches `2026-12-11` again and does not change that week's snapshot numbers.
    - A created search that returns an error leaves that week without `scanned_at`. A stats row committed for an earlier week in the same run is still present. Use two weeks and fail the second.
    - `Init` or `Sync` with a config whose timezone or week start differs from stored settings returns an error that contains both values and does not call the client.

    Run `go test ./pkg/issuestats -count=1 -run 'TestInit|TestSync'`. Expected: fail. Implement `Init` and `Sync` so they pass.

    `Init` saves settings in its own `Within` before the repo loop when the keys are absent. When the keys exist and differ, return the error before any search. `Sync` checks every configured repo for `initialized_at` before any search. For each week, skip a past week with `scanned_at` set unless `rebuild` is true. Always scan the week that contains `now`. The current week also runs `OpenQuery`, upserts those issues, and replaces the snapshot. A past week does not call `ReplaceSnapshot`. Commit each repo-week in one `Within`. On error, return immediately.

- [x] Step 5. Run `go test ./pkg/issuestats -count=1`. Expected: pass. `gofmt` the new files.

## Chunk 3: Summary, page, and command

This chunk makes the command runnable. The page is one embedded HTML file. Charts are drawn by a script in that file from `/api/summary`. The script does not load anything from the network.

Files to create or edit:

- `pkg/issuestats/summary.go`
- `pkg/issuestats/summary_test.go`
- `pkg/issuestats/server.go`
- `pkg/issuestats/server_test.go`
- `pkg/issuestats/web/index.html`
- `cmd/issuestats/main.go`
- `cmd/issuestats/main_test.go`
- `issuestats.example.toml`
- `Makefile` (add `build-issuestats` only)
- `.gitignore` (add the three database file names)

- [x] Step 1. Write `summary_test.go` with in-memory rows, no HTTP.

    Build two repos. Repo A has severity labels `minor`, `moderate`, `major` and component labels `sql`, `storage`. Repo B has severity label `critical` and component label `planner`. Current week key `2026-12-11`.

    - An issue with labels `major`, `sql`, `storage` that has both event kinds is severity `major`, appears in both component rows, increments `new_this_week` by 1 and `fixed_this_week` by 1, and increments both stacks.
    - Repo A's severity list classifies that issue. Repo B's list is not consulted for it.
    - Filter `severity=major` narrows the component counts and the stacks. `severity_open` still lists every display-list name, including `other` and `critical` when both repos are selected, and those open counts stay unfiltered.
    - `open_count` 0 produces `existing_open` 0. A missing stats row, and a stats row whose `open_count` is null, each make `existing_open`, every `severity_open[].open`, and every `components[].open` null. One selected repo with a snapshot and one without produces null for those open fields, not a partial sum. A snapshot that exists and a severity filter that matches nobody produces `0`.
    - A week before a repo's init week contributes no events from that repo.
    - `repos` lists every configured repo and its initialized flag, including a repo with no `initialized_at`.
    - A snapshot number with no issue row returns an error.

    Run `go test ./pkg/issuestats -count=1 -run TestSummarize`. Expected: fail. Implement `Summarize` so it passes. Follow the null rules and the display-list order in the design spec sections 11 through 13.

- [x] Step 2. Write `server_test.go` using `httptest`.

    - A nil store stands in for a missing database file. `GET /api/summary` returns 200, the body contains `"initialized": false`, and `repos` contains the configured name. This test does not create a database file.
    - With one initialized repo and a request for a different configured repo that is not initialized, the body is `"initialized": false` and `repos_needing_init` contains only the requested name.
    - `repo=all` with one initialized repo and one uninitialized repo returns `"initialized": true`, lists only the uninitialized repo in `repos_needing_init`, and lists every configured repo in `repos`.
    - `GET /api/summary?repo=nope` returns 400.
    - `GET /api/summary?severity=nope` returns 400.
    - Omitting `severity` behaves as `all`.
    - A seeded store returns the same counts as `Summarize` for `repo=all`.
    - `GET /` returns 200 and the body contains `All repos`, `All severities`, `New by week`, and `Fixed by week`.

    Run `go test ./pkg/issuestats -count=1 -run TestServer`. Expected: fail. Implement `server.go` and `web/index.html` so it passes.

    The page reads `/api/summary` when a select changes. Open numbers that are null render as an em dash and the sentence `open count appears after init or sync runs during the current week`. Uninitialized responses show the init command with the config path and do not draw the charts. Stack colors follow component order, with `other` last, and the same component uses the same color on both charts. No CDN and no sync button.

- [x] Step 3. Write `cmd/issuestats/main.go`.

    Subcommands are `init`, `sync`, and `serve`. Each flag set has `-config`, default `issuestats.toml`. `sync` also has `-rebuild`. Unknown subcommand or a bad flag exits 2. Config, token, GitHub, and database errors exit 1.

    The logger is:

        logging.New(logging.Options{Level: "info", Format: "text", OutputPath: "stderr"})

    `init` and `sync` require `GITHUB_TOKEN` and construct `NewGitHubClient`. `serve` does not read the token.

    `Serve` listens when the database file is missing or when the file exists and its settings match the config. A missing file does not get created. The handler uses a nil store, `GET /api/summary` is HTTP 200, and the body contains `"initialized": false`. When the file exists and `settings` timezone or week start disagrees with the config, `Serve` returns an error before `Listen`. The error contains both the stored value and the configured value. `Run` returns 1 in that case.

    Put `Run(args []string, getenv func(string) string, logger *zap.Logger) int` in `cmd/issuestats/main.go`. Test it from `cmd/issuestats/main_test.go`: an unknown subcommand returns 2, and init without `GITHUB_TOKEN` returns 1. Do not bind a port in those two cases. The missing-file HTTP behavior is the `httptest` case in step 2, which uses a nil store and does not create a file. A separate `Serve` test opens a temp database whose stored timezone disagrees with the config and expects an error without accepting a connection.

    Run:

        go test ./cmd/issuestats ./pkg/issuestats -count=1

    Expected: pass after implementation.

- [x] Step 4. Add `issuestats.example.toml` with the sample in the design spec, using `owner/name` and `label:type/bug`. Add Makefile target `build-issuestats` that runs `go build -o bin/issuestats ./cmd/issuestats`. Leave the existing `build` and `run` targets pointed at `cmd/frieren`. Append these lines to `.gitignore` if they are not already there:

        issuestats.db
        issuestats.db-wal
        issuestats.db-shm

- [x] Step 5. From the repository root, run:

        gofmt -w cmd/issuestats pkg/issuestats
        go test ./...

    Expected: every package `ok`. Fix any package this work broke before continuing. Do not change Feishu behavior to make a test pass.

## Concrete Steps

Working directory for every command is the repository root, the directory that contains `go.mod` and this file.

    go test ./pkg/issuestats -count=1 -run TestLoadConfig

Before `LoadConfig` exists, the expected result is a compile failure that names `LoadConfig`. After chunk 1 step 2, the expected result is `ok` and the package path `github.com/D3Hunter/frieren-clone/pkg/issuestats`.

    go get modernc.org/sqlite
    go test ./pkg/issuestats -count=1

After chunk 2, that test command prints `ok`.

    go test ./...

After chunk 3, every line is `ok`. A failure in an unrelated package is in scope to fix only when this change caused it.

Manual acceptance, after substituting a real token and a real public repo into a copy of the example config:

    export GITHUB_TOKEN=...
    go run ./cmd/issuestats init -config /tmp/issuestats.toml
    go run ./cmd/issuestats sync -config /tmp/issuestats.toml
    go run ./cmd/issuestats serve -config /tmp/issuestats.toml

The init log line contains the repo name and `open_count`. The sync log line contains `week_start`, `new_count`, and `fixed_count`. Serve logs `127.0.0.1:8080`. A browser request to that address returns the page. `curl -sS http://127.0.0.1:8080/api/summary` returns JSON with `"initialized": true` after a successful init.

## Validation and Acceptance

`go test ./...` exits 0.

`issuestats init` on a repo with two open issues matching the query writes `open_count` 2 for the current Friday week and does not create a `week_events` row.

`issuestats sync` in that same week creates `new` and `fixed` rows from GitHub timestamps. An issue opened and closed during the week has both kinds. Running `sync` a second time does not duplicate those rows.

The page at `http://127.0.0.1:8080` shows a repo select, a severity select, one open figure per configured severity plus `other`, the three current-week totals, a component table whose new and fixed cells show the minor / moderate / major / other split, and two stacked charts titled for new by week and fixed by week.

`serve` with no database file returns HTTP 200 for `/api/summary` and the body contains `"initialized": false`.

`sync` without a prior `init` exits 1 and prints the repo name.

A config with `week_start` changed after a successful init exits 1 and prints both the stored weekday and the configured weekday.

## Idempotence and Recovery

`go test ./...`, `gofmt`, and `go get modernc.org/sqlite` can be repeated. A second `go get` of the same module does not change source behavior.

`init` can be repeated. It replaces the current week's snapshot and keeps week events. `sync` can be repeated. It refreshes the current week and skips a finished past week. `sync -rebuild` recomputes past new and fixed counts and leaves past snapshots in place.

A failed week rolls back that week only. Run `sync` again to continue. The database file can be deleted to start over, which also clears the timezone lock.

`make build` remains the Feishu bot. `make build-issuestats` only writes `bin/issuestats`. `bin/` is already gitignored.

## Artifacts and Notes

The design spec's sample summary JSON is the shape `Summarize` must produce. Tests should assert the counts and nulls, not the whitespace of the encoding.

A minimal example config, saved as `issuestats.example.toml`:

    timezone = "Asia/Shanghai"
    week_start = "Friday"
    db_path = "~/.issuestats/issuestats.db"
    listen = "127.0.0.1:8080"

    [[repo]]
    name = "owner/name"
    query = 'label:type/bug'
    severity_labels = ["minor", "moderate", "major"]
    component_labels = ["sql", "storage", "planner"]

## Revision note

2026-12-11 10:50Z: Initial ExecPlan written from the approved design spec. No implementation has run, so Progress shows only the design spec as complete.

2026-12-11 11:05Z: Chunk 3 now says a missing database file still listens and serves the uninitialized JSON, and does not create the file. A settings mismatch returns before listen. Chunks 1 and 2 gained the exact query strings and the extra test assertions from plan review.
