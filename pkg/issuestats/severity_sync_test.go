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

func TestSyncRelabelKeepsPastMovementAndSeverity(t *testing.T) {
	ctx := context.Background()
	loc := mustLoc(t)
	first := time.Date(2026, 12, 11, 15, 0, 0, 0, loc)
	second := first.AddDate(0, 0, 7)
	store := openTestStore(t)
	cfg := testConfig(t, loc)
	cfg.Repos[0].SeverityLabels = []string{"severity/minor", "severity/major"}
	cfg.Repos[0].ComponentLabels = []string{"component/sql", "component/storage"}
	labels := []string{"severity/minor", "component/sql"}
	client := &fakeSearch{fn: func(query string) ([]Issue, error) {
		if strings.Contains(query, "is:open") || strings.Contains(query, "created:2026-12-09") {
			return []Issue{openIssue(1, first, labels)}, nil
		}
		return nil, nil
	}}
	if err := Init(ctx, cfg, client, store, first, zap.NewNop()); err != nil {
		t.Fatal(err)
	}
	if err := Sync(ctx, cfg, client, store, first, false, zap.NewNop()); err != nil {
		t.Fatal(err)
	}
	labels = []string{"severity/major", "component/storage"}
	if err := Sync(ctx, cfg, client, store, second, true, zap.NewNop()); err != nil {
		t.Fatal(err)
	}
	rows, err := store.LoadRows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// The old labels must remain discoverable even after configuration drops them.
	summaryCfg := cfg
	summaryCfg.Repos = append([]RepoConfig(nil), cfg.Repos...)
	summaryCfg.Repos[0].SeverityLabels = []string{"severity/major"}
	summaryCfg.Repos[0].ComponentLabels = []string{"component/storage"}
	summary, err := Summarize(summaryCfg, "all", "all", second, rows)
	if err != nil {
		t.Fatal(err)
	}
	old := weekRow(t, summary, "2026-12-11")
	if old.NewTotal != 1 || old.NewByComponent["component/sql"] != 1 || old.NewByComponent["component/storage"] != 0 {
		t.Fatalf("past movement changed after relabel: %+v", old)
	}
	pastSeverity := summary.SeverityWeeks[len(summary.SeverityWeeks)-2]
	if got := pastSeverity.OpenBySeverity["severity/minor"]; got != 1 {
		t.Fatalf("past open severity changed after relabel: %+v", pastSeverity)
	}
	latestSeverity := summary.SeverityWeeks[len(summary.SeverityWeeks)-1]
	if got := latestSeverity.OpenBySeverity["severity/major"]; got != 1 {
		t.Fatalf("later open severity did not change: %+v", latestSeverity)
	}
	minor, err := Summarize(summaryCfg, "all", "severity/minor", second, rows)
	if err != nil {
		t.Fatal(err)
	}
	if got := weekRow(t, minor, "2026-12-11"); got.NewTotal != 1 || got.NewByComponent["component/sql"] != 1 {
		t.Fatalf("past severity filter changed after relabel: %+v", got)
	}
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
