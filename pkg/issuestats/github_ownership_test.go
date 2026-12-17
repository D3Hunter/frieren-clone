package issuestats

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestLinkedPRAuthor(t *testing.T) {
	t.Run("closing references produce ordered distinct authors and known empty", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			query := readGraphQLQuery(t, r)
			for _, part := range []string{"closedByPullRequestsReferences(first: 100, includeClosedPrs: true, excludeUserLinked: true)", "i0: issue(number: 12)", "i1: issue(number: 13)"} {
				if !strings.Contains(query, part) {
					t.Errorf("query missing %q: %s", part, query)
				}
			}
			writeJSON(w, map[string]any{"data": map[string]any{"repository": map[string]any{
				"i0": graphIssue(false, "", []any{
					graphPR(30, "bob"), graphPR(20, "alice"), graphPR(25, "bob"),
					map[string]any{"number": 10, "author": nil},
				}),
				"i1": graphIssue(false, "", []any{}),
			}}})
		}))
		defer server.Close()
		client := testGitHubClient(t, server.URL, time.Now())
		got, err := client.LinkedPRAuthor(context.Background(), "acme/widgets", []int{12, 13})
		if err != nil {
			t.Fatal(err)
		}
		want := []GitHubUser{{Login: "alice", AvatarURL: "https://avatars.githubusercontent.com/alice"}, {Login: "bob", AvatarURL: "https://avatars.githubusercontent.com/bob"}}
		if !reflect.DeepEqual(got[12], want) || got[13] == nil || len(got[13]) != 0 || len(got) != 2 {
			t.Fatalf("authors = %+v", got)
		}
	})

	t.Run("paginates an issue with quoted cursor and repo", func(t *testing.T) {
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			query := readGraphQLQuery(t, r)
			if !strings.Contains(query, `repository(owner: "weird\"owner", name: "widgets")`) {
				t.Errorf("unsafe repo quote: %s", query)
			}
			if calls == 1 {
				writeJSON(w, map[string]any{"data": map[string]any{"repository": map[string]any{"i0": graphIssue(true, `next"page`, []any{graphPR(9, "zed")})}}})
				return
			}
			if !strings.Contains(query, `after: "next\"page"`) {
				t.Errorf("missing quoted cursor: %s", query)
			}
			writeJSON(w, map[string]any{"data": map[string]any{"repository": map[string]any{"i0": graphIssue(false, "", []any{graphPR(2, "amy")})}}})
		}))
		defer server.Close()
		client := testGitHubClient(t, server.URL, time.Now())
		got, err := client.LinkedPRAuthor(context.Background(), `weird"owner/widgets`, []int{4})
		if err != nil || calls != 2 || len(got[4]) != 2 || got[4][0].Login != "amy" || got[4][1].Login != "zed" {
			t.Fatalf("authors=%+v calls=%d err=%v", got, calls, err)
		}
	})

	t.Run("batches at most twenty issues", func(t *testing.T) {
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			query := readGraphQLQuery(t, r)
			aliases := strings.Count(query, ": issue(number:")
			if aliases > 20 || aliases == 0 {
				t.Errorf("aliases=%d query=%s", aliases, query)
			}
			data := map[string]any{}
			for i := 0; i < aliases; i++ {
				data[fmt.Sprintf("i%d", i)] = graphIssue(false, "", []any{})
			}
			writeJSON(w, map[string]any{"data": map[string]any{"repository": data}})
		}))
		defer server.Close()
		client := testGitHubClient(t, server.URL, time.Now())
		numbers := make([]int, 21)
		for i := range numbers {
			numbers[i] = i + 1
		}
		got, err := client.LinkedPRAuthor(context.Background(), "acme/widgets", numbers)
		if err != nil || calls != 2 || len(got) != 21 {
			t.Fatalf("authors=%+v calls=%d err=%v", got, calls, err)
		}
		for _, number := range numbers {
			if got[number] == nil {
				t.Fatalf("issue %d has nil authors", number)
			}
		}
	})

	t.Run("errors are not partial results", func(t *testing.T) {
		cases := map[string]func(http.ResponseWriter){
			"http": func(w http.ResponseWriter) { w.WriteHeader(http.StatusForbidden) },
			"graphql": func(w http.ResponseWriter) {
				writeJSON(w, map[string]any{"errors": []any{map[string]any{"message": "denied"}}})
			},
			"decode": func(w http.ResponseWriter) { _, _ = w.Write([]byte("{")) },
			"cursor": func(w http.ResponseWriter) {
				writeJSON(w, map[string]any{"data": map[string]any{"repository": map[string]any{"i0": graphIssue(true, "", []any{})}}})
			},
		}
		for name, reply := range cases {
			t.Run(name, func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					readGraphQLQuery(t, r)
					reply(w)
				}))
				defer server.Close()
				client := testGitHubClient(t, server.URL, time.Now())
				got, err := client.LinkedPRAuthor(context.Background(), "acme/widgets", []int{1})
				if err == nil || got != nil {
					t.Fatalf("authors=%+v err=%v", got, err)
				}
			})
		}
	})
}

func TestClosingQueryQuotesJSONStrings(t *testing.T) {
	query := closingQuery("a\x01b", "r\x02s", []int{7}, map[int]string{7: "c\x03d"})
	for _, part := range []string{
		`repository(owner: "a\u0001b", name: "r\u0002s")`,
		`after: "c\u0003d"`,
	} {
		if !strings.Contains(query, part) {
			t.Errorf("query missing JSON-quoted %q: %s", part, query)
		}
	}
}

func TestLinkedPRAuthorRetries(t *testing.T) {
	t.Run("403 rate limit uses retry after", func(t *testing.T) {
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			if calls == 1 {
				w.Header().Set("Retry-After", "2")
				w.WriteHeader(http.StatusForbidden)
				return
			}
			writeJSON(w, map[string]any{"data": map[string]any{"repository": map[string]any{"i0": graphIssue(false, "", []any{})}}})
		}))
		defer server.Close()
		client := testGitHubClient(t, server.URL, time.Now())
		var waits []time.Duration
		client.wait = func(d time.Duration) { waits = append(waits, d) }
		got, err := client.LinkedPRAuthor(context.Background(), "acme/widgets", []int{1})
		if err != nil || calls != 2 || got[1] == nil || !reflect.DeepEqual(waits, []time.Duration{2 * time.Second}) {
			t.Fatalf("authors=%+v calls=%d waits=%v err=%v", got, calls, waits, err)
		}
	})

	t.Run("429 exhausts three attempt budget", func(t *testing.T) {
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer server.Close()
		client := testGitHubClient(t, server.URL, time.Now())
		var waits []time.Duration
		client.wait = func(d time.Duration) { waits = append(waits, d) }
		_, err := client.LinkedPRAuthor(context.Background(), "acme/widgets", []int{1})
		if err == nil || !strings.Contains(err.Error(), "rate limit") || calls != 3 || !reflect.DeepEqual(waits, []time.Duration{time.Second, time.Second}) {
			t.Fatalf("calls=%d waits=%v err=%v", calls, waits, err)
		}
	})

	t.Run("terminal rate limit does not wait for a long reset", func(t *testing.T) {
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			if calls == 3 {
				w.Header().Set("Retry-After", "3600")
			} else {
				w.Header().Set("Retry-After", "0")
			}
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer server.Close()
		client := testGitHubClient(t, server.URL, time.Now())
		var waits []time.Duration
		client.wait = func(d time.Duration) { waits = append(waits, d) }
		_, err := client.LinkedPRAuthor(context.Background(), "acme/widgets", []int{1})
		if err == nil || !strings.Contains(err.Error(), "rate limit") || calls != 3 || !reflect.DeepEqual(waits, []time.Duration{time.Second, time.Second}) {
			t.Fatalf("calls=%d waits=%v err=%v", calls, waits, err)
		}
	})

	t.Run("502 and 503 retry twice", func(t *testing.T) {
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			if calls <= 2 {
				w.WriteHeader([]int{http.StatusBadGateway, http.StatusServiceUnavailable}[calls-1])
				return
			}
			writeJSON(w, map[string]any{"data": map[string]any{"repository": map[string]any{"i0": graphIssue(false, "", []any{})}}})
		}))
		defer server.Close()
		client := testGitHubClient(t, server.URL, time.Now())
		var waits []time.Duration
		client.wait = func(d time.Duration) { waits = append(waits, d) }
		_, err := client.LinkedPRAuthor(context.Background(), "acme/widgets", []int{1})
		if err != nil || calls != 3 || !reflect.DeepEqual(waits, []time.Duration{time.Second, 2 * time.Second}) {
			t.Fatalf("calls=%d waits=%v err=%v", calls, waits, err)
		}
	})

	t.Run("HTTP 200 GraphQL rate limit type retries", func(t *testing.T) {
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			if calls == 1 {
				writeJSON(w, map[string]any{"errors": []any{map[string]any{"type": "RATE_LIMITED", "message": "blocked"}}})
				return
			}
			writeJSON(w, map[string]any{"data": map[string]any{"repository": map[string]any{"i0": graphIssue(false, "", []any{})}}})
		}))
		defer server.Close()
		client := testGitHubClient(t, server.URL, time.Now())
		var waits []time.Duration
		client.wait = func(d time.Duration) { waits = append(waits, d) }
		_, err := client.LinkedPRAuthor(context.Background(), "acme/widgets", []int{1})
		if err != nil || calls != 2 || !reflect.DeepEqual(waits, []time.Duration{time.Second}) {
			t.Fatalf("calls=%d waits=%v err=%v", calls, waits, err)
		}
	})

	t.Run("cancel during retry wait", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer server.Close()
		client := testGitHubClient(t, server.URL, time.Now())
		waitStarted := make(chan struct{})
		releaseWait := make(chan struct{})
		defer close(releaseWait)
		client.wait = func(time.Duration) { close(waitStarted); <-releaseWait }
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := client.LinkedPRAuthor(ctx, "acme/widgets", []int{1})
			done <- err
		}()
		select {
		case <-waitStarted:
		case err := <-done:
			t.Fatalf("returned before retry wait: %v", err)
		case <-time.After(time.Second):
			t.Fatal("retry wait did not start")
		}
		cancel()
		select {
		case err := <-done:
			if err == nil || !strings.Contains(err.Error(), context.Canceled.Error()) {
				t.Fatalf("canceled wait error = %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("canceled request stayed in retry wait")
		}
	})
}

func readGraphQLQuery(t *testing.T, r *http.Request) string {
	t.Helper()
	if r.Method != http.MethodPost || r.URL.Path != "/graphql" || r.Header.Get("Authorization") != "Bearer test-token" || r.Header.Get("Content-Type") != "application/json" {
		t.Errorf("request = %s %s headers=%v", r.Method, r.URL.Path, r.Header)
	}
	var body struct {
		Query string `json:"query"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		t.Errorf("decode request: %v", err)
	}
	return body.Query
}

func graphIssue(hasNext bool, cursor string, nodes []any) map[string]any {
	return map[string]any{"closedByPullRequestsReferences": map[string]any{
		"pageInfo": map[string]any{"hasNextPage": hasNext, "endCursor": cursor}, "nodes": nodes,
	}}
}

func graphPR(number int, login string) map[string]any {
	return map[string]any{"number": number, "author": map[string]any{"login": login, "avatarUrl": "https://avatars.githubusercontent.com/" + login}}
}
