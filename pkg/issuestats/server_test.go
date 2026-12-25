package issuestats

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
)

func TestServer(t *testing.T) {
	t.Parallel()
	cfg, rows, now := summaryFixture()
	handler := NewHandler(cfg, "/tmp/issuestats.toml", nil, func() time.Time { return now })

	body, code := get(handler, "/api/summary")
	if code != http.StatusOK || !strings.Contains(body, `"initialized":false`) || !strings.Contains(body, `"owner/a"`) {
		t.Fatalf("missing database %d %s", code, body)
	}

	body, code = get(handler, "/api/summary?repo=nope")
	if code != http.StatusBadRequest {
		t.Fatalf("unknown repo %d %s", code, body)
	}
	body, code = get(handler, "/api/summary?severity=nope")
	if code != http.StatusBadRequest {
		t.Fatalf("unknown severity %d %s", code, body)
	}

	page, code := get(handler, "/")
	if code != http.StatusOK {
		t.Fatalf("page %d", code)
	}
	for _, match := range regexp.MustCompile(`getElementById\("([^"]+)"\)`).FindAllStringSubmatch(page, -1) {
		if !strings.Contains(page, `id="`+match[1]+`"`) {
			t.Fatalf("page script refers to missing element %q", match[1])
		}
	}
	for _, text := range []string{
		"All repos", "All severities", "Weekly movement", "Open bugs by severity",
		"new-chart", "component-chart", "severity-chart", "component-key", "trend-grid", "Components",
		"open count appears after the first sync of the week",
		"No open issue history for this range", "No movement data for this range",
		"createElementNS", "aria-label", "<button", "issue-close",
	} {
		if !strings.Contains(page, text) {
			t.Fatalf("page missing %q", text)
		}
	}
	pageWithoutSVGNamespace := strings.ReplaceAll(page, "http://www.w3.org/2000/svg", "")
	if strings.Contains(pageWithoutSVGNamespace, "https://") || strings.Contains(pageWithoutSVGNamespace, "http://") || strings.Contains(page, "<script src=") {
		t.Fatalf("page has an external URL or script")
	}
	if strings.Contains(page, "Math.round(max * fraction)") || !strings.Contains(page, "stroke-dasharray") {
		t.Fatal("chart lacks distinct integer ticks or severity line patterns")
	}
	for _, text := range []string{"No component", "function componentColor(name)", "componentColor(row.component)", "componentColor(name)", "Past weeks are estimates", "No complete data for "} {
		if !strings.Contains(page, text) {
			t.Fatalf("page missing dashboard contract %q", text)
		}
	}
	if strings.Contains(page, "palette[index % palette.length]") {
		t.Fatal("component color still depends on display order")
	}

	store := openTestStore(t)
	mixed := cfg
	mixed.Repos = cfg.Repos[:2]
	mixedRows := cloneRows(rows)
	mixedRows.Initialized = map[string]time.Time{"owner/a": rows.Initialized["owner/a"]}
	writeRows(t, store, mixed, mixedRows)
	mixedHandler := NewHandler(mixed, "issuestats.toml", store, func() time.Time { return now })

	body, code = get(mixedHandler, "/api/summary?repo=owner/b")
	if code != http.StatusOK || !strings.Contains(body, `"initialized":false`) || !strings.Contains(body, `"repos_needing_init":["owner/b"]`) {
		t.Fatalf("one uninitialized repo %d %s", code, body)
	}
	var single UninitializedBody
	if err := json.Unmarshal([]byte(body), &single); err != nil {
		t.Fatal(err)
	}
	if len(single.Repos) != 2 {
		t.Fatalf("repos = %+v", single.Repos)
	}

	body, code = get(mixedHandler, "/api/summary?repo=all")
	if code != http.StatusOK {
		t.Fatalf("all %d %s", code, body)
	}
	var all Summary
	if err := json.Unmarshal([]byte(body), &all); err != nil {
		t.Fatal(err)
	}
	if !all.Initialized || len(all.ReposNeedingInit) != 1 || all.ReposNeedingInit[0] != "owner/b" || len(all.Repos) != 2 {
		t.Fatalf("mixed = %+v", all)
	}

	full := openTestStore(t)
	writeRows(t, full, cfg, rows)
	fullHandler := NewHandler(cfg, "issuestats.toml", full, func() time.Time { return now })
	for _, week := range []string{"2026-12-05", "2026-12-18", "2026-11-27"} {
		body, code = get(fullHandler, "/api/summary?week="+week)
		if code != http.StatusBadRequest || !strings.Contains(body, "invalid week") {
			t.Fatalf("invalid week %s: %d %s", week, code, body)
		}
	}
	omitted, code := get(fullHandler, "/api/summary?repo=all")
	explicit, explicitCode := get(fullHandler, "/api/summary?repo=all&severity=all")
	if code != http.StatusOK || explicitCode != http.StatusOK {
		t.Fatalf("omitted severity %d %d\n%s\n%s", code, explicitCode, omitted, explicit)
	}
	var omittedSummary, explicitSummary Summary
	if err := json.Unmarshal([]byte(omitted), &omittedSummary); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(explicit), &explicitSummary); err != nil {
		t.Fatal(err)
	}
	if omittedSummary.Severity != "all" || explicitSummary.Severity != "all" || omittedSummary.NewThisWeek != explicitSummary.NewThisWeek || omittedSummary.FixedThisWeek != explicitSummary.FixedThisWeek {
		t.Fatalf("omitted %+v explicit %+v", omittedSummary, explicitSummary)
	}
	loaded, err := full.LoadRows(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want, err := Summarize(cfg, "all", "", now, loaded)
	if err != nil {
		t.Fatal(err)
	}
	var got Summary
	if err := json.Unmarshal([]byte(omitted), &got); err != nil {
		t.Fatal(err)
	}
	if got.NewThisWeek != want.NewThisWeek || got.FixedThisWeek != want.FixedThisWeek || got.ExistingOpen == nil || want.ExistingOpen == nil || *got.ExistingOpen != *want.ExistingOpen {
		t.Fatalf("http %+v want new %d fixed %d open %v", got, want.NewThisWeek, want.FixedThisWeek, want.ExistingOpen)
	}
	if !strings.Contains(omitted, `"new_total":2`) || !strings.Contains(omitted, `"fixed_total":1`) ||
		!strings.Contains(omitted, `"new_by_primary_component"`) || !strings.Contains(omitted, `"fixed_by_primary_component"`) ||
		!strings.Contains(omitted, `"severity_weeks"`) || !strings.Contains(omitted, `"open_by_severity":null,"without_severity":null`) {
		t.Fatalf("summary chart JSON fields missing: %s", omitted)
	}
}

// TestConfiguredToken checks that the first GitHub request is an authenticated issue search.
func TestConfiguredToken(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t, mustLoc(t))
	cfg.DBPath = filepath.Join(t.TempDir(), "stats.db")
	cfg.Listen = "127.0.0.1:0"
	cfg.GitHubToken = "github_pat_example"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search/issues" || r.Header.Get("Authorization") != "Bearer "+cfg.GitHubToken {
			t.Error("expected an issue search with the configured token")
		}
		cancel()
	}))
	defer github.Close()
	err := serve(ctx, cfg, "config.toml", zap.NewNop(), func(token string) *GitHubClient {
		client := NewGitHubClient(token, github.Client(), nil, nil)
		client.baseURL = github.URL
		return client
	})
	if err != nil {
		t.Fatal(err)
	}
	if ctx.Err() != context.Canceled {
		t.Fatal("configured token did not start collection")
	}
}

func TestServeSettingsMismatch(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "issuestats.db")
	store, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Within(context.Background(), func(tx *Tx) error {
		return tx.SaveSettings(context.Background(), "UTC", "Monday")
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	loc := mustLoc(t)
	cfg := Config{
		Timezone: "Asia/Shanghai", WeekStart: "Friday", Weekday: time.Friday, Location: loc,
		DBPath: dbPath, Listen: "127.0.0.1:0",
		Repos: []RepoConfig{{Name: "owner/name", Query: "label:type/bug"}},
	}
	done := make(chan error, 1)
	go func() {
		done <- Serve(context.Background(), cfg, "issuestats.toml", zap.NewNop())
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "UTC") || !strings.Contains(err.Error(), "Asia/Shanghai") || !strings.Contains(err.Error(), "Monday") || !strings.Contains(err.Error(), "Friday") {
			t.Fatalf("mismatch error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("serve blocked instead of rejecting the stored calendar")
	}
}

func get(handler http.Handler, path string) (string, int) {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Body.String(), rec.Code
}

func writeRows(t *testing.T, store *SQLiteStore, cfg Config, rows StoredRows) {
	t.Helper()
	err := store.Within(context.Background(), func(tx *Tx) error {
		for _, repo := range cfg.Repos {
			id, err := tx.UpsertRepo(context.Background(), repo.Name, repo.Query)
			if err != nil {
				return err
			}
			if err := tx.UpsertIssues(context.Background(), id, rows.Issues[repo.Name]); err != nil {
				return err
			}
			byWeek := map[string][]WeekEvent{}
			for _, event := range rows.Events[repo.Name] {
				byWeek[event.WeekStart] = append(byWeek[event.WeekStart], WeekEvent{Number: event.Number, Kind: event.Kind})
			}
			for week, events := range byWeek {
				if err := tx.ReplaceWeekEvents(context.Background(), id, week, events); err != nil {
					return err
				}
			}
			numbers := map[string][]int{}
			for _, snap := range rows.Snapshots[repo.Name] {
				numbers[snap.WeekStart] = append(numbers[snap.WeekStart], snap.Number)
			}
			for week, list := range numbers {
				if err := tx.ReplaceSnapshot(context.Background(), id, week, list); err != nil {
					return err
				}
			}
			for _, stats := range rows.Stats[repo.Name] {
				if err := tx.PutWeekStats(context.Background(), id, stats); err != nil {
					return err
				}
			}
			if at, ok := rows.Initialized[repo.Name]; ok {
				if err := tx.MarkInitialized(context.Background(), id, at); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("write rows: %v", err)
	}
}
