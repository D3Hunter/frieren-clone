package issuestats

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestStoreMigratesLegacyOwnership(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = legacy.Exec(`
CREATE TABLE repos (id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE, query TEXT NOT NULL);
CREATE TABLE issues (repo_id INTEGER NOT NULL, number INTEGER NOT NULL, title TEXT NOT NULL, url TEXT NOT NULL, state TEXT NOT NULL, created_at TEXT NOT NULL, closed_at TEXT, labels_json TEXT NOT NULL, PRIMARY KEY(repo_id, number));
CREATE TABLE week_stats (repo_id INTEGER NOT NULL, week_start TEXT NOT NULL, new_count INTEGER NOT NULL, fixed_count INTEGER NOT NULL, open_count INTEGER, scanned_at TEXT, severity_recorded INTEGER NOT NULL DEFAULT 0, linked_pr_recorded INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(repo_id, week_start));
INSERT INTO repos VALUES (1, 'owner/name', 'label:bug');
INSERT INTO issues VALUES (1, 7, 'old', 'https://example.test/7', 'open', '2026-12-11T00:00:00Z', NULL, '[]');
INSERT INTO week_stats VALUES (1, '2026-12-11', 1, 0, 1, NULL, 1, 1);`)
	if err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		store, err := Open(path)
		if err != nil {
			t.Fatalf("open %d: %v", attempt, err)
		}
		issues := loadIssues(t, store, 1)
		if len(issues) != 1 || issues[0].Assignees != nil || issues[0].PRAuthor != nil {
			t.Fatalf("legacy issues = %+v", issues)
		}
		stats := loadStats(t, store, 1, "2026-12-11")
		if stats.OwnershipRecorded || !stats.SeverityRecorded || !stats.LinkedPRRecorded {
			t.Fatalf("legacy stats = %+v", stats)
		}
		rows, err := store.LoadRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := rows.Issues["owner/name"]; len(got) != 1 || got[0].Assignees != nil || got[0].PRAuthor != nil {
			t.Fatalf("loaded legacy issues = %+v", got)
		}
		if got := rows.Stats["owner/name"]; len(got) != 1 || got[0].OwnershipRecorded {
			t.Fatalf("loaded legacy stats = %+v", got)
		}
		var assignees, authors sql.NullString
		var marker int
		if err := store.db.QueryRow(`SELECT assignees_json, pr_authors_json FROM issues WHERE repo_id = 1 AND number = 7`).Scan(&assignees, &authors); err != nil {
			t.Fatal(err)
		}
		if err := store.db.QueryRow(`SELECT ownership_recorded FROM week_stats WHERE repo_id = 1`).Scan(&marker); err != nil {
			t.Fatal(err)
		}
		if assignees.Valid || authors.Valid || marker != 0 {
			t.Fatalf("legacy owner columns = %v %v, marker = %d", assignees, authors, marker)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStoreOwnershipRoundTrip(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openTestStore(t)
	created := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	issue := func(number int, assignees, authors []GitHubUser) Issue {
		return Issue{Number: number, Title: "issue", URL: "https://example.test/issue", State: "open", CreatedAt: created, Assignees: assignees, PRAuthor: authors}
	}
	want := []Issue{
		issue(1, nil, nil),
		issue(2, []GitHubUser{}, []GitHubUser{}),
		issue(3, []GitHubUser{{Login: "alice", AvatarURL: "https://example.test/alice.png"}}, []GitHubUser{{Login: "bob", AvatarURL: "https://example.test/bob.png"}}),
	}
	var repoID int64
	if err := store.Within(ctx, func(tx *Tx) error {
		var err error
		repoID, err = tx.UpsertRepo(ctx, "owner/name", "label:bug")
		if err != nil {
			return err
		}
		return tx.UpsertIssues(ctx, repoID, want)
	}); err != nil {
		t.Fatal(err)
	}
	loaded := loadIssues(t, store, repoID)
	if len(loaded) != len(want) {
		t.Fatalf("repo issues = %+v", loaded)
	}
	for i := range want {
		if !reflect.DeepEqual(loaded[i].Assignees, want[i].Assignees) || !reflect.DeepEqual(loaded[i].PRAuthor, want[i].PRAuthor) {
			t.Fatalf("issue %d owners = %+v %+v", i, loaded[i].Assignees, loaded[i].PRAuthor)
		}
	}
	rows, err := store.LoadRows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := rows.Issues["owner/name"]
	if len(got) != len(want) {
		t.Fatalf("loaded issues = %+v", got)
	}
	for i := range want {
		if !reflect.DeepEqual(got[i].Assignees, want[i].Assignees) || !reflect.DeepEqual(got[i].PRAuthor, want[i].PRAuthor) {
			t.Fatalf("loaded issue %d owners = %+v %+v", i, got[i].Assignees, got[i].PRAuthor)
		}
	}
	for _, tc := range []struct {
		number    int
		assignees sql.NullString
		authors   sql.NullString
	}{
		{number: 1},
		{number: 2, assignees: sql.NullString{String: "[]", Valid: true}, authors: sql.NullString{String: "[]", Valid: true}},
		{number: 3, assignees: sql.NullString{String: `[{"login":"alice","avatar_url":"https://example.test/alice.png"}]`, Valid: true}, authors: sql.NullString{String: `[{"login":"bob","avatar_url":"https://example.test/bob.png"}]`, Valid: true}},
	} {
		var assignees, authors sql.NullString
		if err := store.db.QueryRow(`SELECT assignees_json, pr_authors_json FROM issues WHERE repo_id = ? AND number = ?`, repoID, tc.number).Scan(&assignees, &authors); err != nil {
			t.Fatal(err)
		}
		if assignees != tc.assignees || authors != tc.authors {
			t.Fatalf("issue %d stored owners = %v %v", tc.number, assignees, authors)
		}
	}
}

func TestStoreOwnershipUpsertUnknownPreservesAndEmptyClears(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openTestStore(t)
	created := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	issue := Issue{Number: 7, Title: "issue", URL: "https://example.test/7", State: "open", CreatedAt: created,
		Assignees: []GitHubUser{{Login: "alice"}}, PRAuthor: []GitHubUser{{Login: "bob"}}}
	var repoID int64
	if err := store.Within(ctx, func(tx *Tx) error {
		var err error
		repoID, err = tx.UpsertRepo(ctx, "owner/name", "label:bug")
		if err != nil {
			return err
		}
		return tx.UpsertIssues(ctx, repoID, []Issue{issue})
	}); err != nil {
		t.Fatal(err)
	}
	issue.Title = "updated"
	issue.Assignees = nil
	issue.PRAuthor = nil
	if err := store.Within(ctx, func(tx *Tx) error { return tx.UpsertIssues(ctx, repoID, []Issue{issue}) }); err != nil {
		t.Fatal(err)
	}
	got := loadIssues(t, store, repoID)
	if len(got) != 1 || got[0].Title != "updated" || !reflect.DeepEqual(got[0].Assignees, []GitHubUser{{Login: "alice"}}) || !reflect.DeepEqual(got[0].PRAuthor, []GitHubUser{{Login: "bob"}}) {
		t.Fatalf("unknown update owners = %+v", got)
	}
	issue.Assignees = []GitHubUser{}
	issue.PRAuthor = []GitHubUser{}
	if err := store.Within(ctx, func(tx *Tx) error { return tx.UpsertIssues(ctx, repoID, []Issue{issue}) }); err != nil {
		t.Fatal(err)
	}
	got = loadIssues(t, store, repoID)
	if len(got) != 1 || got[0].Assignees == nil || len(got[0].Assignees) != 0 || got[0].PRAuthor == nil || len(got[0].PRAuthor) != 0 {
		t.Fatalf("explicit empty update owners = %+v", got)
	}
}

func TestStoreOwnershipRecordedRoundTrip(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openTestStore(t)
	var repoID int64
	if err := store.Within(ctx, func(tx *Tx) error {
		var err error
		repoID, err = tx.UpsertRepo(ctx, "owner/name", "label:bug")
		if err != nil {
			return err
		}
		return tx.PutWeekStats(ctx, repoID, WeekStats{WeekStart: "2026-12-11", OwnershipRecorded: true})
	}); err != nil {
		t.Fatal(err)
	}
	if got := loadStats(t, store, repoID, "2026-12-11"); !got.OwnershipRecorded {
		t.Fatalf("GetWeekStats = %+v", got)
	}
	rows, err := store.LoadRows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := rows.Stats["owner/name"]; len(got) != 1 || !got[0].OwnershipRecorded {
		t.Fatalf("LoadRows stats = %+v", got)
	}
	if err := store.Within(ctx, func(tx *Tx) error {
		return tx.PutWeekStats(ctx, repoID, WeekStats{WeekStart: "2026-12-11", OwnershipRecorded: false})
	}); err != nil {
		t.Fatal(err)
	}
	if got := loadStats(t, store, repoID, "2026-12-11"); got.OwnershipRecorded {
		t.Fatalf("cleared GetWeekStats = %+v", got)
	}
}

func TestStore(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openTestStore(t)
	assertTables(t, store)

	if err := store.Within(ctx, func(tx *Tx) error {
		return tx.SaveSettings(ctx, "Asia/Shanghai", "Friday")
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	var timezone, weekStart string
	var ok bool
	if err := store.Within(ctx, func(tx *Tx) error {
		var err error
		timezone, weekStart, ok, err = tx.Settings(ctx)
		return err
	}); err != nil || !ok || timezone != "Asia/Shanghai" || weekStart != "Friday" {
		t.Fatalf("settings = %q %q ok=%v err=%v", timezone, weekStart, ok, err)
	}

	var repoID int64
	created := time.Date(2026, 12, 11, 2, 0, 0, 0, time.UTC)
	if err := store.Within(ctx, func(tx *Tx) error {
		var err error
		repoID, err = tx.UpsertRepo(ctx, "owner/name", "label:type/bug")
		if err != nil {
			return err
		}
		return tx.UpsertIssues(ctx, repoID, []Issue{{
			Number: 1, Title: "first", URL: "https://example.test/1", State: "open", CreatedAt: created, Labels: []string{"sql"},
		}})
	}); err != nil {
		t.Fatalf("insert issue: %v", err)
	}
	if err := store.Within(ctx, func(tx *Tx) error {
		return tx.UpsertIssues(ctx, repoID, []Issue{{
			Number: 1, Title: "renamed", URL: "https://example.test/1", State: "closed", CreatedAt: created, Labels: []string{"storage"},
		}})
	}); err != nil {
		t.Fatalf("update issue: %v", err)
	}
	issues := loadIssues(t, store, repoID)
	if len(issues) != 1 || issues[0].Title != "renamed" || issues[0].Labels[0] != "storage" || issues[0].State != "closed" {
		t.Fatalf("issues = %+v", issues)
	}

	if err := store.Within(ctx, func(tx *Tx) error {
		return tx.ReplaceWeekEvents(ctx, repoID, "2026-12-11", []WeekEvent{{Number: 7, Kind: "new"}, {Number: 7, Kind: "fixed"}})
	}); err != nil {
		t.Fatalf("events: %v", err)
	}
	if got := loadEvents(t, store, repoID, "2026-12-11"); len(got) != 2 {
		t.Fatalf("events = %+v", got)
	}
	if err := store.Within(ctx, func(tx *Tx) error {
		return tx.ReplaceWeekEvents(ctx, repoID, "2026-12-11", []WeekEvent{{Number: 7, Kind: "new"}})
	}); err != nil {
		t.Fatalf("replace events: %v", err)
	}
	gotEvents := loadEvents(t, store, repoID, "2026-12-11")
	if len(gotEvents) != 1 || gotEvents[0].Kind != "new" {
		t.Fatalf("events after replace = %+v", gotEvents)
	}

	scanned := time.Date(2026, 12, 11, 3, 0, 0, 0, time.UTC)
	if err := store.Within(ctx, func(tx *Tx) error {
		return tx.PutWeekStats(ctx, repoID, WeekStats{WeekStart: "2026-12-11", NewCount: 2, FixedCount: 1, ScannedAt: &scanned})
	}); err != nil {
		t.Fatalf("null open: %v", err)
	}
	stats := loadStats(t, store, repoID, "2026-12-11")
	if stats.OpenCount != nil || stats.NewCount != 2 || stats.FixedCount != 1 || stats.ScannedAt == nil {
		t.Fatalf("null open stats = %+v", stats)
	}
	zero := 0
	if err := store.Within(ctx, func(tx *Tx) error {
		return tx.PutWeekStats(ctx, repoID, WeekStats{WeekStart: "2026-12-11", NewCount: 2, FixedCount: 1, OpenCount: &zero, ScannedAt: &scanned})
	}); err != nil {
		t.Fatalf("zero open: %v", err)
	}
	stats = loadStats(t, store, repoID, "2026-12-11")
	if stats.OpenCount == nil || *stats.OpenCount != 0 {
		t.Fatalf("zero open stats = %+v", stats)
	}

	if err := store.Within(ctx, func(tx *Tx) error {
		return tx.ReplaceSnapshot(ctx, repoID, "2026-12-11", []int{1, 2})
	}); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if err := store.Within(ctx, func(tx *Tx) error {
		return tx.ReplaceSnapshot(ctx, repoID, "2026-12-11", []int{2})
	}); err != nil {
		t.Fatalf("replace snapshot: %v", err)
	}
	if got := loadSnapshot(t, store, repoID, "2026-12-11"); len(got) != 1 || got[0] != 2 {
		t.Fatalf("snapshot = %v", got)
	}

	err := store.Within(ctx, func(tx *Tx) error {
		id, err := tx.UpsertRepo(ctx, "owner/other", "label:type/bug")
		if err != nil {
			return err
		}
		if err := tx.UpsertIssues(ctx, id, []Issue{{
			Number: 9, Title: "rolled", URL: "https://example.test/9", State: "open", CreatedAt: created, Labels: []string{"sql"},
		}}); err != nil {
			return err
		}
		return errors.New("boom")
	})
	if err == nil {
		t.Fatal("expected rollback error")
	}
	if _, ok := findRepo(t, store, "owner/other"); ok {
		t.Fatal("rolled back repo was stored")
	}
}

func TestOpenCreatesParentDir(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "nested", "stats.db")
	store, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("database file: %v", err)
	}
}

func openTestStore(t *testing.T) *SQLiteStore {
	t.Helper()
	store, err := Open(filepath.Join(t.TempDir(), "stats.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func assertTables(t *testing.T, store *SQLiteStore) {
	t.Helper()
	rows, err := store.db.Query(`SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		t.Fatalf("tables: %v", err)
	}
	defer rows.Close()
	got := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan: %v", err)
		}
		got[name] = true
	}
	for _, name := range []string{"repos", "issues", "week_events", "week_snapshots", "week_stats", "repo_sync", "settings"} {
		if !got[name] {
			t.Fatalf("missing table %s in %v", name, got)
		}
	}
}

func loadIssues(t *testing.T, store *SQLiteStore, repoID int64) []Issue {
	t.Helper()
	var issues []Issue
	err := store.Within(context.Background(), func(tx *Tx) error {
		var err error
		issues, err = tx.IssuesByRepo(context.Background(), repoID)
		return err
	})
	if err != nil {
		t.Fatalf("load issues: %v", err)
	}
	return issues
}

func loadEvents(t *testing.T, store *SQLiteStore, repoID int64, week string) []WeekEvent {
	t.Helper()
	var events []WeekEvent
	err := store.Within(context.Background(), func(tx *Tx) error {
		var err error
		events, err = tx.WeekEvents(context.Background(), repoID, week)
		return err
	})
	if err != nil {
		t.Fatalf("load events: %v", err)
	}
	return events
}

func loadStats(t *testing.T, store *SQLiteStore, repoID int64, week string) WeekStats {
	t.Helper()
	var stats WeekStats
	var ok bool
	err := store.Within(context.Background(), func(tx *Tx) error {
		var err error
		stats, ok, err = tx.GetWeekStats(context.Background(), repoID, week)
		return err
	})
	if err != nil || !ok {
		t.Fatalf("stats ok=%v err=%v", ok, err)
	}
	return stats
}

func loadSnapshot(t *testing.T, store *SQLiteStore, repoID int64, week string) []int {
	t.Helper()
	var numbers []int
	err := store.Within(context.Background(), func(tx *Tx) error {
		var err error
		numbers, err = tx.SnapshotNumbers(context.Background(), repoID, week)
		return err
	})
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	return numbers
}

func findRepo(t *testing.T, store *SQLiteStore, name string) (int64, bool) {
	t.Helper()
	var id int64
	var ok bool
	err := store.Within(context.Background(), func(tx *Tx) error {
		var err error
		id, ok, err = tx.RepoID(context.Background(), name)
		return err
	})
	if err != nil {
		t.Fatalf("repo id: %v", err)
	}
	return id, ok
}
