package issuestats

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestStoreMigratesSeveritySnapshot(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = legacy.Exec(`
CREATE TABLE repos (id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE, query TEXT NOT NULL);
CREATE TABLE week_snapshots (repo_id INTEGER NOT NULL, week_start TEXT NOT NULL, number INTEGER NOT NULL, PRIMARY KEY(repo_id, week_start, number));
CREATE TABLE week_stats (repo_id INTEGER NOT NULL, week_start TEXT NOT NULL, new_count INTEGER NOT NULL, fixed_count INTEGER NOT NULL, open_count INTEGER, scanned_at TEXT, PRIMARY KEY(repo_id, week_start));
INSERT INTO repos VALUES (1, 'owner/name', 'label:bug');
INSERT INTO week_snapshots VALUES (1, '2026-12-11', 7);
INSERT INTO week_stats VALUES (1, '2026-12-11', 2, 1, 1, NULL);`)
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
		rows, err := store.LoadRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		snaps := rows.Snapshots["owner/name"]
		if len(snaps) != 1 || snaps[0].Number != 7 || snaps[0].Severity != nil || snaps[0].LinkedPR != nil {
			t.Fatalf("legacy snapshots = %+v", snaps)
		}
		stats := rows.Stats["owner/name"]
		if len(stats) != 1 || stats[0].SeverityRecorded || stats[0].LinkedPRRecorded {
			t.Fatalf("legacy stats = %+v", stats)
		}
		if got := loadStats(t, store, 1, "2026-12-11"); got.SeverityRecorded || got.LinkedPRRecorded {
			t.Fatalf("legacy GetWeekStats = %+v", got)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStoreMigratesAndFreezesLegacyEventLabels(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy-events.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = legacy.Exec(`
CREATE TABLE repos (id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE, query TEXT NOT NULL);
CREATE TABLE issues (repo_id INTEGER NOT NULL, number INTEGER NOT NULL, title TEXT NOT NULL, url TEXT NOT NULL, state TEXT NOT NULL, created_at TEXT NOT NULL, closed_at TEXT, labels_json TEXT NOT NULL, PRIMARY KEY(repo_id, number));
CREATE TABLE week_events (repo_id INTEGER NOT NULL, week_start TEXT NOT NULL, number INTEGER NOT NULL, kind TEXT NOT NULL, PRIMARY KEY(repo_id, week_start, number, kind));
INSERT INTO repos VALUES (1, 'owner/name', 'label:bug');
INSERT INTO issues VALUES (1, 7, 'old', 'https://example.test/7', 'open', '2026-12-11T00:00:00Z', NULL, '["severity/minor","component/sql"]');
INSERT INTO week_events VALUES (1, '2026-12-11', 7, 'new');`)
	if err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Within(ctx, func(tx *Tx) error {
		return tx.UpsertIssues(ctx, 1, []Issue{openIssue(7, time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC), []string{"severity/major", "component/storage"})})
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	rows, err := store.LoadRows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	events := rows.Events["owner/name"]
	if len(events) != 1 || !sameStrings(events[0].Labels, []string{"severity/minor", "component/sql"}) {
		t.Fatalf("legacy event labels changed: %+v", events)
	}
}

func TestStoreSnapshotSeverity(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	created := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	issues := []Issue{
		openIssue(1, created, []string{"severity/major"}),
		openIssue(2, created, []string{"component/sql"}),
	}
	var repoID int64
	if err := store.Within(ctx, func(tx *Tx) error {
		var err error
		repoID, err = tx.UpsertRepo(ctx, "owner/name", "label:bug")
		if err != nil {
			return err
		}
		if err = tx.UpsertIssues(ctx, repoID, issues); err != nil {
			return err
		}
		if err = tx.ReplaceSnapshotWithSeverity(ctx, repoID, "2026-12-11", issues, []string{"severity/major"}); err != nil {
			return err
		}
		return tx.PutWeekStats(ctx, repoID, WeekStats{WeekStart: "2026-12-11", OpenCount: intPtr(2), SeverityRecorded: true})
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Within(ctx, func(tx *Tx) error {
		return tx.UpsertIssues(ctx, repoID, []Issue{openIssue(1, created, []string{"severity/minor"})})
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := store.LoadRows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := rows.Snapshots["owner/name"]
	if len(got) != 2 || got[0].Severity == nil || *got[0].Severity != "severity/major" || got[1].Severity == nil || *got[1].Severity != "" {
		t.Fatalf("saved snapshot severities = %+v", got)
	}
	if stats := loadStats(t, store, repoID, "2026-12-11"); !stats.SeverityRecorded {
		t.Fatalf("severity marker = %+v", stats)
	}
	if err := store.Within(ctx, func(tx *Tx) error {
		if err := tx.ReplaceSnapshotWithSeverity(ctx, repoID, "2026-12-18", nil, []string{"severity/major"}); err != nil {
			return err
		}
		return tx.PutWeekStats(ctx, repoID, WeekStats{WeekStart: "2026-12-18", OpenCount: intPtr(0), SeverityRecorded: true})
	}); err != nil {
		t.Fatal(err)
	}
	rows, err = store.LoadRows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows.Snapshots["owner/name"]) != 2 || !loadStats(t, store, repoID, "2026-12-18").SeverityRecorded {
		t.Fatalf("empty snapshot marker or rows wrong: %+v %+v", rows.Snapshots["owner/name"], rows.Stats["owner/name"])
	}
}
