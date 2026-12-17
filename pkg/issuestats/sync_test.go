package issuestats

import (
	"context"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
)

func TestInit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	loc := mustLoc(t)
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, loc)
	store := openTestStore(t)
	client := &fakeSearch{fn: func(query string) ([]Issue, error) {
		if strings.Contains(query, "created:") || strings.Contains(query, "closed:") {
			return nil, nil
		}
		return []Issue{openIssue(4, time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), []string{"sql"})}, nil
	}}
	cfg := testConfig(t, loc)
	if err := Init(ctx, cfg, client, store, now, zap.NewNop()); err != nil {
		t.Fatalf("init: %v", err)
	}
	if !strings.Contains(client.queries[0], "is:open") || !strings.Contains(client.queries[1], "linked:pr") ||
		!containsQuery(client.queries, "created:2026-08-26..2026-09-04") || !containsQuery(client.queries, "closed:2026-08-26..2026-09-04") {
		t.Fatalf("queries = %v", client.queries)
	}
	repoID, ok := findRepo(t, store, "owner/name")
	if !ok {
		t.Fatal("repo missing")
	}
	stats := loadStats(t, store, repoID, "2026-12-11")
	if stats.OpenCount == nil || *stats.OpenCount != 1 {
		t.Fatalf("open count = %+v", stats.OpenCount)
	}
	issues := loadIssues(t, store, repoID)
	if len(issues) != 1 || issues[0].Labels[0] != "sql" {
		t.Fatalf("issues = %+v", issues)
	}
	assertSettings(t, store, "Asia/Shanghai", "Friday")

	scanned := now.Add(time.Hour)
	if err := store.Within(ctx, func(tx *Tx) error {
		if err := tx.ReplaceWeekEvents(ctx, repoID, "2026-12-11", []WeekEvent{{Number: 4, Kind: "new"}}); err != nil {
			return err
		}
		return tx.PutWeekStats(ctx, repoID, WeekStats{WeekStart: "2026-12-11", NewCount: 4, FixedCount: 3, OpenCount: stats.OpenCount, ScannedAt: &scanned})
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	initialized, _ := initializedTime(t, store, repoID)
	client.queries = nil
	client.fn = func(string) ([]Issue, error) { return nil, nil }
	if err := Init(ctx, cfg, client, store, now.Add(2*time.Hour), zap.NewNop()); err != nil {
		t.Fatalf("second init: %v", err)
	}
	stats = loadStats(t, store, repoID, "2026-12-11")
	if stats.NewCount != 4 || stats.FixedCount != 3 || stats.ScannedAt == nil || stats.OpenCount == nil || *stats.OpenCount != 0 {
		t.Fatalf("stats after second init = %+v", stats)
	}
	if events := loadEvents(t, store, repoID, "2026-12-11"); len(events) != 1 {
		t.Fatalf("events = %+v", events)
	}
	if got, _ := initializedTime(t, store, repoID); !got.Equal(initialized) {
		t.Fatalf("initialized_at moved from %s to %s", initialized, got)
	}
	if loadSnapshot(t, store, repoID, "2026-12-11") != nil {
		t.Fatal("empty init left snapshot rows")
	}

	empty := openTestStore(t)
	failing := &fakeSearch{fn: func(string) ([]Issue, error) { return nil, errSearch }}
	if err := Init(ctx, cfg, failing, empty, now, zap.NewNop()); err == nil {
		t.Fatal("expected search error")
	}
	assertSettings(t, empty, "Asia/Shanghai", "Friday")
	if _, ok := findRepo(t, empty, "owner/name"); ok {
		t.Fatal("repo stored before a successful search")
	}

	changed := cfg
	changed.Timezone = "UTC"
	changed.WeekStart = "Monday"
	changed.Weekday = time.Monday
	client.queries = nil
	if err := Init(ctx, changed, client, store, now, zap.NewNop()); err == nil || !strings.Contains(err.Error(), "Asia/Shanghai") || !strings.Contains(err.Error(), "UTC") || !strings.Contains(err.Error(), "Friday") || !strings.Contains(err.Error(), "Monday") {
		t.Fatalf("calendar error = %v", err)
	}
	if len(client.queries) != 0 {
		t.Fatalf("client called on calendar mismatch: %v", client.queries)
	}
}

func TestSync(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	loc := mustLoc(t)
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, loc)
	store := openTestStore(t)
	cfg := testConfig(t, loc)
	client := &fakeSearch{fn: syncIssues(loc)}

	if err := Sync(ctx, cfg, client, store, now, false, zap.NewNop()); err == nil || !strings.Contains(err.Error(), "owner/name") {
		t.Fatalf("sync before init = %v", err)
	}
	if len(client.queries) != 0 {
		t.Fatalf("queries before init = %v", client.queries)
	}

	two := cfg
	two.Repos = []RepoConfig{{Name: "owner/a", Query: "label:type/bug"}, {Name: "owner/b", Query: "label:type/bug"}}
	if err := Sync(ctx, two, client, store, now, false, zap.NewNop()); err == nil || !strings.Contains(err.Error(), "owner/a") || !strings.Contains(err.Error(), "owner/b") {
		t.Fatalf("two missing = %v", err)
	}

	if err := Init(ctx, cfg, &fakeSearch{fn: func(string) ([]Issue, error) {
		return []Issue{openIssue(9, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), []string{"sql"})}, nil
	}}, store, now, zap.NewNop()); err != nil {
		t.Fatalf("init: %v", err)
	}
	client.queries = nil
	if err := Sync(ctx, cfg, client, store, now, false, zap.NewNop()); err != nil {
		t.Fatalf("sync: %v", err)
	}
	repoID, _ := findRepo(t, store, "owner/name")
	events := loadEvents(t, store, repoID, "2026-12-11")
	if !hasEvent(events, 7, "new") || !hasEvent(events, 7, "fixed") {
		t.Fatalf("events = %+v", events)
	}
	if !hasEvent(events, 8, "new") && containsNumber(events, 8) {
		t.Fatal("padded issue was stored")
	}
	if containsNumber(events, 8) {
		t.Fatalf("pad issue counted: %+v", events)
	}
	issues := loadIssues(t, store, repoID)
	if !hasIssue(issues, 9, "sql") {
		t.Fatalf("open issue labels = %+v", issues)
	}
	if snap := loadSnapshot(t, store, repoID, "2026-12-11"); len(snap) != 1 || snap[0] != 9 {
		t.Fatalf("snapshot = %v", snap)
	}
	before := append([]int(nil), loadSnapshot(t, store, repoID, "2026-12-11")...)

	client.queries = nil
	if err := Sync(ctx, cfg, client, store, now, false, zap.NewNop()); err != nil {
		t.Fatalf("second sync: %v", err)
	}
	if !containsQuery(client.queries, "is:open") {
		t.Fatalf("second sync queries = %v", client.queries)
	}

	later := time.Date(2026, 12, 25, 15, 0, 0, 0, loc)
	client.queries = nil
	if err := Sync(ctx, cfg, client, store, later, false, zap.NewNop()); err != nil {
		t.Fatalf("later sync: %v", err)
	}
	if containsQuery(client.queries, "created:2026-12-09..2026-12-18") {
		t.Fatalf("scanned week was searched again: %v", client.queries)
	}
	missed := loadStats(t, store, repoID, "2026-12-18")
	if missed.OpenCount != nil || missed.ScannedAt == nil {
		t.Fatalf("missed week stats = %+v", missed)
	}
	if !containsQuery(client.queries, "created:2026-12-16..2026-12-25") {
		t.Fatalf("missed week was not searched: %v", client.queries)
	}

	client.queries = nil
	if err := Sync(ctx, cfg, client, store, later, true, zap.NewNop()); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if !containsQuery(client.queries, "created:2026-12-09..2026-12-18") {
		t.Fatalf("rebuild queries = %v", client.queries)
	}
	if got := loadSnapshot(t, store, repoID, "2026-12-11"); !sameInts(got, before) {
		t.Fatalf("snapshot changed from %v to %v", before, got)
	}

	failingStore := openTestStore(t)
	if err := Init(ctx, cfg, &fakeSearch{fn: func(string) ([]Issue, error) { return nil, nil }}, failingStore, now, zap.NewNop()); err != nil {
		t.Fatalf("init for failure: %v", err)
	}
	failClient := &fakeSearch{fn: func(query string) ([]Issue, error) {
		if strings.Contains(query, "created:2026-12-16..2026-12-25") {
			return nil, errSearch
		}
		return nil, nil
	}}
	if err := Sync(ctx, cfg, failClient, failingStore, time.Date(2026, 12, 18, 15, 0, 0, 0, loc), false, zap.NewNop()); err == nil {
		t.Fatal("expected week search error")
	}
	failRepo, _ := findRepo(t, failingStore, "owner/name")
	first := loadStats(t, failingStore, failRepo, "2026-12-11")
	if first.ScannedAt == nil {
		t.Fatal("earlier week was not committed")
	}
	if _, ok := weekStatsOK(t, failingStore, failRepo, "2026-12-18"); ok {
		t.Fatal("failed week was marked scanned")
	}

	changed := cfg
	changed.WeekStart = "Monday"
	changed.Weekday = time.Monday
	client.queries = nil
	if err := Sync(ctx, changed, client, store, now, false, zap.NewNop()); err == nil || !strings.Contains(err.Error(), "Monday") || !strings.Contains(err.Error(), "Friday") {
		t.Fatalf("week start error = %v", err)
	}
	if len(client.queries) != 0 {
		t.Fatalf("client called: %v", client.queries)
	}
}

func syncIssues(loc *time.Location) func(string) ([]Issue, error) {
	pad := time.Date(2026, 12, 10, 12, 0, 0, 0, loc)
	created := time.Date(2026, 12, 11, 10, 0, 0, 0, loc)
	closed := time.Date(2026, 12, 11, 12, 0, 0, 0, loc)
	return func(query string) ([]Issue, error) {
		switch {
		case strings.Contains(query, "is:open"):
			return []Issue{openIssue(9, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), []string{"sql"})}, nil
		case strings.Contains(query, "created:"):
			return []Issue{
				{Number: 7, Title: "both", URL: "https://example.test/7", State: "closed", CreatedAt: created, ClosedAt: &closed, Labels: []string{"bug"}},
				{Number: 8, Title: "pad", URL: "https://example.test/8", State: "open", CreatedAt: pad, Labels: []string{"bug"}},
			}, nil
		case strings.Contains(query, "closed:"):
			return []Issue{{Number: 7, Title: "both", URL: "https://example.test/7", State: "closed", CreatedAt: created, ClosedAt: &closed, Labels: []string{"bug"}}}, nil
		default:
			return nil, nil
		}
	}
}

type fakeSearch struct {
	queries []string
	fn      func(string) ([]Issue, error)
}

func (f *fakeSearch) SearchIssues(_ context.Context, query string) ([]Issue, error) {
	f.queries = append(f.queries, query)
	return f.fn(query)
}

func (f *fakeSearch) LinkedPRAuthor(_ context.Context, _ string, numbers []int) (map[int][]GitHubUser, error) {
	authors := make(map[int][]GitHubUser, len(numbers))
	for _, number := range numbers {
		authors[number] = []GitHubUser{}
	}
	return authors, nil
}

var errSearch = errString("search failed")

type errString string

func (e errString) Error() string { return string(e) }

func testConfig(t *testing.T, loc *time.Location) Config {
	t.Helper()
	return Config{
		Timezone:  "Asia/Shanghai",
		WeekStart: "Friday",
		Weekday:   time.Friday,
		Location:  loc,
		DBPath:    "issuestats.db",
		Listen:    "127.0.0.1:8080",
		Repos:     []RepoConfig{{Name: "owner/name", Query: "label:type/bug", SeverityLabels: []string{"minor"}, ComponentLabels: []string{"sql"}}},
	}
}

func mustLoc(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func openIssue(number int, created time.Time, labels []string) Issue {
	return Issue{Number: number, Title: "open", URL: "https://example.test/open", State: "open", CreatedAt: created, Labels: labels}
}

func assertSettings(t *testing.T, store *SQLiteStore, timezone, weekStart string) {
	t.Helper()
	var gotTZ, gotWeek string
	var ok bool
	err := store.Within(context.Background(), func(tx *Tx) error {
		var err error
		gotTZ, gotWeek, ok, err = tx.Settings(context.Background())
		return err
	})
	if err != nil || !ok || gotTZ != timezone || gotWeek != weekStart {
		t.Fatalf("settings %q %q ok=%v err=%v", gotTZ, gotWeek, ok, err)
	}
}

func initializedTime(t *testing.T, store *SQLiteStore, repoID int64) (time.Time, bool) {
	t.Helper()
	var at time.Time
	var ok bool
	err := store.Within(context.Background(), func(tx *Tx) error {
		var err error
		at, ok, err = tx.InitializedAt(context.Background(), repoID)
		return err
	})
	if err != nil {
		t.Fatalf("initialized: %v", err)
	}
	return at, ok
}

func weekStatsOK(t *testing.T, store *SQLiteStore, repoID int64, week string) (WeekStats, bool) {
	t.Helper()
	var stats WeekStats
	var ok bool
	err := store.Within(context.Background(), func(tx *Tx) error {
		var err error
		stats, ok, err = tx.GetWeekStats(context.Background(), repoID, week)
		return err
	})
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	return stats, ok
}

func hasEvent(events []WeekEvent, number int, kind string) bool {
	for _, event := range events {
		if event.Number == number && event.Kind == kind {
			return true
		}
	}
	return false
}

func containsNumber(events []WeekEvent, number int) bool {
	for _, event := range events {
		if event.Number == number {
			return true
		}
	}
	return false
}

func hasIssue(issues []Issue, number int, label string) bool {
	for _, issue := range issues {
		if issue.Number == number {
			for _, got := range issue.Labels {
				if got == label {
					return true
				}
			}
		}
	}
	return false
}

func containsQuery(queries []string, part string) bool {
	for _, query := range queries {
		if strings.Contains(query, part) {
			return true
		}
	}
	return false
}

func sameInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
