package issuestats

import (
	"context"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
)

func TestInitBackfillsFourCalendarMonthsOfMovement(t *testing.T) {
	ctx := context.Background()
	loc := mustLoc(t)
	now := time.Date(2026, 12, 15, 15, 0, 0, 0, loc)
	cfg := testConfig(t, loc)
	store := openTestStore(t)
	septCreated := time.Date(2026, 9, 9, 12, 0, 0, 0, loc)
	septClosed := time.Date(2026, 9, 17, 12, 0, 0, 0, loc)
	novClosed := time.Date(2026, 11, 13, 12, 0, 0, 0, loc)
	oldClosed := time.Date(2026, 8, 20, 12, 0, 0, 0, loc)
	created := Issue{Number: 2, Title: "created in September", URL: "https://example.test/2", State: "closed", CreatedAt: septCreated, ClosedAt: &novClosed, Labels: []string{"sql"}}
	closed := Issue{Number: 3, Title: "closed in September", URL: "https://example.test/3", State: "closed", CreatedAt: time.Date(2025, 1, 1, 0, 0, 0, 0, loc), ClosedAt: &septClosed, Labels: []string{"sql"}}
	old := Issue{Number: 4, Title: "closed before history", URL: "https://example.test/4", State: "closed", CreatedAt: closed.CreatedAt, ClosedAt: &oldClosed, Labels: []string{"sql"}}
	client := &fakeSearch{fn: func(query string) ([]Issue, error) {
		switch {
		case strings.Contains(query, "linked:pr"):
			return nil, nil
		case strings.Contains(query, "is:open"):
			return []Issue{openIssue(1, closed.CreatedAt, []string{"sql"})}, nil
		case strings.Contains(query, "created:"):
			return []Issue{created}, nil
		case strings.Contains(query, "closed:"):
			return []Issue{created, closed, old}, nil
		default:
			t.Fatalf("unexpected query: %s", query)
			return nil, nil
		}
	}}
	if err := Init(ctx, cfg, client, store, now, zap.NewNop()); err != nil {
		t.Fatal(err)
	}
	repoID, _ := findRepo(t, store, "owner/name")
	if got := loadEvents(t, store, repoID, "2026-09-04"); !hasEvent(got, 2, "new") {
		t.Fatalf("September new events = %+v", got)
	}
	if got := loadEvents(t, store, repoID, "2026-09-11"); !hasEvent(got, 3, "fixed") {
		t.Fatalf("September fixed events = %+v", got)
	}
	if got := loadEvents(t, store, repoID, "2026-11-13"); !hasEvent(got, 2, "fixed") {
		t.Fatalf("November fixed events = %+v", got)
	}
	if got := loadEvents(t, store, repoID, "2026-08-14"); len(got) != 0 {
		t.Fatalf("event before four-month history = %+v", got)
	}
	if stats := loadStats(t, store, repoID, "2026-08-28"); stats.ScannedAt == nil || stats.OpenCount != nil {
		t.Fatalf("first history week = %+v", stats)
	}
	if stats := loadStats(t, store, repoID, "2026-12-11"); stats.ScannedAt == nil || stats.OpenCount == nil || *stats.OpenCount != 1 {
		t.Fatalf("current week = %+v", stats)
	}
	if got, _ := initializedTime(t, store, repoID); !got.Equal(now) {
		t.Fatalf("initialized_at = %s, want %s", got, now)
	}
	rows, err := store.LoadRows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	summary, err := Summarize(cfg, "all", "all", now, rows)
	if err != nil {
		t.Fatal(err)
	}
	if len(summary.Weeks) != 16 || summary.Weeks[0].WeekStart != "2026-08-28" || weekRow(t, summary, "2026-09-11").FixedTotal != 1 || weekRow(t, summary, "2026-11-13").FixedTotal != 1 {
		t.Fatalf("backfilled summary weeks = %+v", summary.Weeks)
	}
	if first := summary.SeverityWeeks[0]; !first.Estimated || first.WithoutSeverity == nil || *first.WithoutSeverity != 2 {
		t.Fatalf("historical open severity estimate = %+v", first)
	}
	client.queries = nil
	if err := Sync(ctx, cfg, client, store, now.AddDate(0, 0, 7), true, zap.NewNop()); err != nil {
		t.Fatal(err)
	}
	if !containsQuery(client.queries, "created:2026-08-26..2026-09-04") {
		t.Fatalf("rebuild skipped backfilled history: %v", client.queries)
	}
}

func TestInitResumesFailedHistoryWeek(t *testing.T) {
	ctx := context.Background()
	loc := mustLoc(t)
	now := time.Date(2026, 12, 15, 15, 0, 0, 0, loc)
	cfg := testConfig(t, loc)
	store := openTestStore(t)
	failed := false
	client := &fakeSearch{fn: func(query string) ([]Issue, error) {
		if strings.Contains(query, "closed:2026-09-02..2026-09-11") && !failed {
			failed = true
			return nil, errSearch
		}
		return nil, nil
	}}
	if err := Init(ctx, cfg, client, store, now, zap.NewNop()); err == nil {
		t.Fatal("expected weekly search failure")
	}
	repoID, _ := findRepo(t, store, "owner/name")
	if stats := loadStats(t, store, repoID, "2026-08-28"); stats.ScannedAt == nil {
		t.Fatalf("committed first week = %+v", stats)
	}
	if _, ok := weekStatsOK(t, store, repoID, "2026-09-04"); ok {
		t.Fatal("failed week was marked scanned")
	}
	client.queries = nil
	if err := Init(ctx, cfg, client, store, now, zap.NewNop()); err != nil {
		t.Fatalf("retry init: %v", err)
	}
	if containsQuery(client.queries, "created:2026-08-26..2026-09-04") || !containsQuery(client.queries, "closed:2026-09-02..2026-09-11") {
		t.Fatalf("retry queries = %v", client.queries)
	}
	if stats := loadStats(t, store, repoID, "2026-12-11"); stats.ScannedAt == nil {
		t.Fatalf("current week was not completed: %+v", stats)
	}
}
