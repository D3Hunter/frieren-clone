package issuestats

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func TestGitHub(t *testing.T) {
	t.Parallel()
	t.Run("decodes assignees and records known empty", func(t *testing.T) {
		t.Parallel()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			one := issueJSON(1, "assigned", nil)
			one["assignees"] = []map[string]string{
				{"login": "alice", "avatar_url": "https://avatars.githubusercontent.com/u/1"},
				{"login": "bob", "avatar_url": "https://avatars.githubusercontent.com/u/2"},
			}
			two := issueJSON(2, "unassigned", nil)
			two["assignees"] = []any{}
			writeJSON(w, map[string]any{"total_count": 2, "items": []any{one, two}})
		}))
		defer server.Close()
		client := testGitHubClient(t, server.URL, time.Now())
		issues, err := client.SearchIssues(context.Background(), "repo:acme/widgets is:issue")
		if err != nil {
			t.Fatal(err)
		}
		want := []GitHubUser{{Login: "alice", AvatarURL: "https://avatars.githubusercontent.com/u/1"}, {Login: "bob", AvatarURL: "https://avatars.githubusercontent.com/u/2"}}
		if len(issues) != 2 || !reflect.DeepEqual(issues[0].Assignees, want) || issues[1].Assignees == nil || len(issues[1].Assignees) != 0 {
			t.Fatalf("assignees = %+v", issues)
		}
	})
	t.Run("missing and null assignees stay unknown", func(t *testing.T) {
		t.Parallel()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			missing := issueJSON(1, "missing", nil)
			null := issueJSON(2, "null", nil)
			null["assignees"] = nil
			writeJSON(w, map[string]any{"total_count": 2, "items": []any{missing, null}})
		}))
		defer server.Close()
		client := testGitHubClient(t, server.URL, time.Now())
		issues, err := client.SearchIssues(context.Background(), "repo:acme/widgets is:issue")
		if err != nil {
			t.Fatal(err)
		}
		if len(issues) != 2 || issues[0].Assignees != nil || issues[1].Assignees != nil {
			t.Fatalf("unknown assignees = %+v", issues)
		}
	})

	t.Run("pages and drops pull requests", func(t *testing.T) {
		t.Parallel()
		var requests []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests = append(requests, r.URL.String())
			assertGitHubHeaders(t, r)
			if r.URL.Query().Get("per_page") != "100" {
				t.Errorf("per_page = %s", r.URL.Query().Get("per_page"))
			}
			page := r.URL.Query().Get("page")
			if page == "1" {
				writeJSON(w, map[string]any{
					"total_count": 3,
					"items": []map[string]any{
						issueJSON(1, "one", nil),
						{"number": 2, "title": "pr", "html_url": "https://example.test/2", "state": "open", "created_at": "2026-12-11T00:00:00Z", "pull_request": map[string]any{}},
					},
				})
				return
			}
			writeJSON(w, map[string]any{"total_count": 3, "items": []map[string]any{issueJSON(3, "three", nil)}})
		}))
		defer server.Close()
		client := testGitHubClient(t, server.URL, time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC))
		issues, err := client.SearchIssues(context.Background(), "repo:acme/widgets is:issue is:open label:bug")
		if err != nil {
			t.Fatalf("search: %v", err)
		}
		if len(issues) != 2 || issues[0].Number != 1 || issues[1].Number != 3 {
			t.Fatalf("issues = %+v", issues)
		}
		if len(requests) != 2 {
			t.Fatalf("requests = %v", requests)
		}
	})

	t.Run("splits created range without reading page 2", func(t *testing.T) {
		t.Parallel()
		assertSplit(t, "created")
	})

	t.Run("splits closed range", func(t *testing.T) {
		t.Parallel()
		assertSplit(t, "closed")
	})

	t.Run("single day over 1000 fails", func(t *testing.T) {
		t.Parallel()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("page") != "1" {
				t.Errorf("page = %s", r.URL.Query().Get("page"))
			}
			writeJSON(w, map[string]any{"total_count": 1001, "items": []map[string]any{issueJSON(1, "one", nil)}})
		}))
		defer server.Close()
		client := testGitHubClient(t, server.URL, time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC))
		_, err := client.SearchIssues(context.Background(), "repo:acme/widgets is:issue created:2026-12-03..2026-12-03 label:bug")
		if err == nil || !strings.Contains(err.Error(), "acme/widgets") || !strings.Contains(err.Error(), "created") || !strings.Contains(err.Error(), "2026-12-03") {
			t.Fatalf("error = %v", err)
		}
	})

	t.Run("open query over 1000 gains a created range and splits", func(t *testing.T) {
		t.Parallel()
		var queries []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			query := r.URL.Query().Get("q")
			queries = append(queries, query)
			from, to := rangeDates(query, "created")
			total := 1
			if from == "" || inclusiveDays(from, to) > 1000 {
				total = 1001
			}
			writeJSON(w, map[string]any{"total_count": total, "items": []map[string]any{issueJSON(1, "one", nil)}})
		}))
		defer server.Close()
		client := testGitHubClient(t, server.URL, time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC))
		if _, err := client.SearchIssues(context.Background(), "repo:acme/widgets is:issue is:open label:bug"); err != nil {
			t.Fatalf("search: %v", err)
		}
		if len(queries) < 3 || !strings.Contains(queries[1], "created:1970-01-01..") {
			t.Fatalf("queries = %v", queries)
		}
	})

	t.Run("401 returns immediately", func(t *testing.T) {
		t.Parallel()
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer server.Close()
		client := testGitHubClient(t, server.URL, time.Now())
		if _, err := client.SearchIssues(context.Background(), "repo:acme/widgets is:issue is:open"); err == nil || calls != 1 {
			t.Fatalf("err=%v calls=%d", err, calls)
		}
	})

	t.Run("422 includes message and query", func(t *testing.T) {
		t.Parallel()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"message":"Validation Failed"}`))
		}))
		defer server.Close()
		client := testGitHubClient(t, server.URL, time.Now())
		query := "repo:acme/widgets is:issue is:open label:bug"
		_, err := client.SearchIssues(context.Background(), query)
		if err == nil || !strings.Contains(err.Error(), "Validation Failed") || !strings.Contains(err.Error(), query) {
			t.Fatalf("error = %v", err)
		}
	})

	t.Run("429 waits until reset and then exhausts", func(t *testing.T) {
		t.Parallel()
		now := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
		var waits []time.Duration
		var calls int
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			if calls == 1 {
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.Header().Set("X-RateLimit-Reset", strconvReset(now.Add(5*time.Second)))
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer server.Close()
		client := testGitHubClient(t, server.URL, now)
		client.wait = func(d time.Duration) { waits = append(waits, d) }
		_, err := client.SearchIssues(context.Background(), "repo:acme/widgets is:issue is:open")
		if err == nil {
			t.Fatal("expected rate limit error")
		}
		if len(waits) != 3 || waits[0] != 5*time.Second {
			t.Fatalf("waits = %v calls = %d", waits, calls)
		}
	})

	t.Run("reset boundary waits before retry", func(t *testing.T) {
		t.Parallel()
		now := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
		var waits []time.Duration
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			if calls == 1 {
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.Header().Set("X-RateLimit-Reset", strconvReset(now))
				w.WriteHeader(http.StatusForbidden)
				return
			}
			writeJSON(w, map[string]any{"total_count": 0, "items": []any{}})
		}))
		defer server.Close()
		client := testGitHubClient(t, server.URL, now)
		client.wait = func(d time.Duration) { waits = append(waits, d) }
		if _, err := client.SearchIssues(context.Background(), "repo:acme/widgets is:issue is:open"); err != nil {
			t.Fatal(err)
		}
		if calls != 2 || len(waits) != 1 || waits[0] != time.Second {
			t.Fatalf("calls = %d, waits = %v", calls, waits)
		}
	})

	t.Run("502 and 503 retry twice", func(t *testing.T) {
		t.Parallel()
		var waits []time.Duration
		var calls int
		var logs []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			if calls == 1 {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			if calls == 2 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			writeJSON(w, map[string]any{"total_count": 1, "items": []map[string]any{issueJSON(1, "one", nil)}})
		}))
		defer server.Close()
		client := testGitHubClient(t, server.URL, time.Now())
		client.logger = zap.New(zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()), zapcore.AddSync(&logBuffer{lines: &logs}), zapcore.DebugLevel))
		client.wait = func(d time.Duration) { waits = append(waits, d) }
		if _, err := client.SearchIssues(context.Background(), "repo:acme/widgets is:issue is:open"); err != nil {
			t.Fatalf("search: %v", err)
		}
		if len(waits) != 2 || waits[0] != time.Second || waits[1] != 2*time.Second {
			t.Fatalf("waits = %v", waits)
		}
		joined := strings.Join(logs, "\n")
		if strings.Contains(joined, "test-token") {
			t.Fatalf("log contains token: %s", joined)
		}
	})
}

func TestGitHubUserJSON(t *testing.T) {
	encoded, err := json.Marshal(GitHubUser{Login: "alice", AvatarURL: "https://avatars.githubusercontent.com/u/1"})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"login":"alice","avatar_url":"https://avatars.githubusercontent.com/u/1"}`
	if string(encoded) != want {
		t.Fatalf("user JSON = %s; want %s", encoded, want)
	}
}

func assertSplit(t *testing.T, kind string) {
	t.Helper()
	var queries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") != "1" {
			t.Errorf("page = %s for %s", r.URL.Query().Get("page"), r.URL.Query().Get("q"))
		}
		query := r.URL.Query().Get("q")
		queries = append(queries, query)
		from, to := rangeDates(query, kind)
		total := 1
		if from != "" && inclusiveDays(from, to) > 2 {
			total = 1001
		}
		writeJSON(w, map[string]any{"total_count": total, "items": []map[string]any{issueJSON(1, "one", nil)}})
	}))
	defer server.Close()
	client := testGitHubClient(t, server.URL, time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC))
	issues, err := client.SearchIssues(context.Background(), "repo:acme/widgets is:issue "+kind+":2026-12-01..2026-12-10 label:bug")
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(issues) != 1 {
		t.Fatalf("deduped issues = %+v queries=%v", issues, queries)
	}
	seen := map[string]bool{}
	for _, query := range queries {
		from, to := rangeDates(query, kind)
		if from == "" || inclusiveDays(from, to) > 2 {
			continue
		}
		for day := parseDay(t, from); !day.After(parseDay(t, to)); day = day.AddDate(0, 0, 1) {
			key := day.Format("2006-01-02")
			if seen[key] {
				t.Fatalf("day %s covered twice", key)
			}
			seen[key] = true
		}
	}
	for day := parseDay(t, "2026-12-01"); !day.After(parseDay(t, "2026-12-10")); day = day.AddDate(0, 0, 1) {
		if !seen[day.Format("2006-01-02")] {
			t.Fatalf("missing %s in %v", day.Format("2006-01-02"), queries)
		}
	}
}

func testGitHubClient(t *testing.T, baseURL string, now time.Time) *GitHubClient {
	t.Helper()
	client := NewGitHubClient("test-token", serverClient(), func() time.Time { return now }, zap.NewNop())
	client.baseURL = baseURL
	return client
}

func serverClient() *http.Client {
	return &http.Client{}
}

func assertGitHubHeaders(t *testing.T, r *http.Request) {
	t.Helper()
	if r.Header.Get("Authorization") != "Bearer test-token" {
		t.Errorf("authorization = %s", r.Header.Get("Authorization"))
	}
	if r.Header.Get("Accept") != "application/vnd.github+json" {
		t.Errorf("accept = %s", r.Header.Get("Accept"))
	}
	if r.Header.Get("User-Agent") != "issuestats" {
		t.Errorf("user agent = %s", r.Header.Get("User-Agent"))
	}
	if r.Header.Get("X-GitHub-Api-Version") != "2022-11-28" {
		t.Errorf("api version = %s", r.Header.Get("X-GitHub-Api-Version"))
	}
}

func issueJSON(number int, title string, closed any) map[string]any {
	item := map[string]any{
		"number":     number,
		"title":      title,
		"html_url":   "https://example.test/" + title,
		"state":      "open",
		"created_at": "2026-12-11T02:00:00Z",
		"labels":     []map[string]string{{"name": "bug"}},
	}
	if closed != nil {
		item["closed_at"] = closed
	}
	return item
}

func writeJSON(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}

func rangeDates(query, kind string) (string, string) {
	match := rangeQualifier.FindStringSubmatch(query)
	if match == nil || match[1] != kind {
		return "", ""
	}
	return match[2], match[3]
}

func inclusiveDays(from, to string) int {
	start, _ := time.Parse("2006-01-02", from)
	end, _ := time.Parse("2006-01-02", to)
	return int(end.Sub(start).Hours()/24) + 1
}

func parseDay(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse("2006-01-02", value)
	if err != nil {
		t.Fatalf("day %s: %v", value, err)
	}
	return parsed
}

func strconvReset(t time.Time) string {
	return strconv.FormatInt(t.Unix(), 10)
}

type logBuffer struct {
	lines *[]string
}

func (b *logBuffer) Write(p []byte) (int, error) {
	*b.lines = append(*b.lines, string(p))
	return len(p), nil
}

func (b *logBuffer) Sync() error { return nil }

var _ io.Writer = (*logBuffer)(nil)
