package issuestats

import (
	"context"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
)

func TestInitSnapshotSeverity(t *testing.T) {
	ctx := context.Background()
	loc := mustLoc(t)
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, loc)
	store := openTestStore(t)
	cfg := testConfig(t, loc)
	client := &fakeSearch{fn: func(string) ([]Issue, error) {
		return []Issue{openIssue(1, now, []string{"severity/major"})}, nil
	}}
	if err := Init(ctx, cfg, client, store, now, zap.NewNop()); err != nil {
		t.Fatal(err)
	}
	assertSavedSeverity(t, store, "2026-12-11", "severity/major")
	client.fn = func(string) ([]Issue, error) { return nil, nil }
	if err := Init(ctx, cfg, client, store, now, zap.NewNop()); err != nil {
		t.Fatal(err)
	}
	assertSavedSeverity(t, store, "2026-12-11")
}

func TestSyncSnapshotSeverity(t *testing.T) {
	ctx := context.Background()
	loc := mustLoc(t)
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, loc)
	store := openTestStore(t)
	cfg := testConfig(t, loc)
	client := &fakeSearch{fn: func(string) ([]Issue, error) {
		return []Issue{openIssue(1, now, []string{"severity/major"})}, nil
	}}
	if err := Init(ctx, cfg, client, store, now, zap.NewNop()); err != nil {
		t.Fatal(err)
	}
	openSeverity := "severity/minor"
	client.fn = func(query string) ([]Issue, error) {
		if strings.Contains(query, "is:open") {
			return []Issue{openIssue(1, now, []string{openSeverity}), openIssue(2, now, nil)}, nil
		}
		return nil, nil
	}
	if err := Sync(ctx, cfg, client, store, now, false, zap.NewNop()); err != nil {
		t.Fatal(err)
	}
	assertSavedSeverity(t, store, "2026-12-11", "severity/minor", "")
	openSeverity = "severity/critical"
	if err := Sync(ctx, cfg, client, store, now, false, zap.NewNop()); err != nil {
		t.Fatal(err)
	}
	assertSavedSeverity(t, store, "2026-12-11", "severity/critical", "")
	later := now.AddDate(0, 0, 7)
	if err := Sync(ctx, cfg, client, store, later, true, zap.NewNop()); err != nil {
		t.Fatal(err)
	}
	assertSavedSeverity(t, store, "2026-12-11", "severity/critical", "")
}

func assertSavedSeverity(t *testing.T, store *SQLiteStore, week string, severities ...string) {
	t.Helper()
	rows, err := store.LoadRows(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var got []StoredSnapshot
	for _, snap := range rows.Snapshots["owner/name"] {
		if snap.WeekStart == week {
			got = append(got, snap)
		}
	}
	if len(got) != len(severities) {
		t.Fatalf("%s snapshots = %+v, want %v", week, got, severities)
	}
	for i, want := range severities {
		if got[i].Severity == nil || *got[i].Severity != want {
			t.Fatalf("%s snapshot %d severity = %+v, want %q", week, i, got[i].Severity, want)
		}
	}
	repoID, ok := findRepo(t, store, "owner/name")
	if !ok {
		t.Fatal("repo missing")
	}
	if stats := loadStats(t, store, repoID, week); !stats.SeverityRecorded {
		t.Fatalf("%s severity marker = false", week)
	}
}
