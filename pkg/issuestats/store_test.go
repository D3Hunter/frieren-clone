package issuestats

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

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
