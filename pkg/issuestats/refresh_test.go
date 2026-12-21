package issuestats

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
)

// TestRefreshRetriesInitialization checks that a failed first week never strands a repository.
func TestRefreshRetriesInitialization(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cfg := testConfig(t, mustLoc(t))
	now := time.Date(2026, 12, 15, 15, 0, 0, 0, cfg.Location)
	store := openTestStore(t)
	other := RepoConfig{Name: "owner/other", Query: "label:type/bug"}
	cfg.Repos = append(cfg.Repos, other)
	var failedQuery string
	client := &fakeSearch{fn: func(q string) ([]Issue, error) {
		if strings.Contains(q, "repo:owner/name") && strings.Contains(q, "created:") && failedQuery == "" {
			failedQuery = q
			return nil, errSearch
		}
		return nil, nil
	}}
	if err := refresh(ctx, cfg, client, store, now, zap.NewNop()); !errors.Is(err, errSearch) {
		t.Fatalf("first refresh = %v", err)
	}
	id, _ := findRepo(t, store, "owner/name")
	if _, ok := initializedTime(t, store, id); ok {
		t.Fatal("incomplete repository marked ready")
	}
	otherID, _ := findRepo(t, store, other.Name)
	if at, ok := initializedTime(t, store, otherID); !ok || !at.Equal(now) {
		t.Fatalf("healthy repo did not initialize independently: %v", at)
	}
	client.queries = nil
	later := now.Add(5 * time.Minute)
	if err := refresh(ctx, cfg, client, store, later, zap.NewNop()); err != nil {
		t.Fatal(err)
	}
	if !containsQuery(client.queries, failedQuery) {
		t.Fatal("first week never retried")
	}
	if at, ok := initializedTime(t, store, id); !ok || !at.Equal(later) {
		t.Fatalf("retry initialization = %v", at)
	}
	if stats := loadStats(t, store, otherID, "2026-12-11"); stats.ScannedAt == nil || !stats.ScannedAt.Equal(later) {
		t.Fatalf("healthy repo did not sync: %+v", stats)
	}
	client.queries = nil
	if err := refresh(ctx, cfg, client, store, later.Add(5*time.Minute), zap.NewNop()); err != nil {
		t.Fatal(err)
	}
	// Each ready repository needs exactly created, closed, open and linked searches.
	if len(client.queries) != 8 {
		t.Fatalf("expected incremental queries, got %v", client.queries)
	}
}

// TestSearchCancelDuringRateLimit verifies that rotation can interrupt a long REST retry.
func TestSearchCancelDuringRateLimit(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	client := testGitHubClient(t, srv.URL, time.Now())
	waiting, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	client.wait = func(time.Duration) { close(waiting); <-release }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := client.SearchIssues(ctx, "repo:owner/name")
		done <- err
	}()
	select {
	case <-waiting:
		cancel()
	case <-time.After(2 * time.Second):
		t.Fatal("retry did not start")
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("retry ignored cancellation")
	}
}
