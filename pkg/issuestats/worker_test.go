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

// TestTokenAPI checks that malformed and non-local requests leave the active token untouched.
func TestTokenAPI(t *testing.T) {
	t.Parallel()
	worker := &syncWorker{}
	handler := newHandler(testConfig(t, mustLoc(t)), nil, time.Now, worker)
	const body = `{"token":"replacement"}`
	worker.setToken("original")
	for _, tt := range []struct {
		name   string
		body   string
		status int
		change func(*http.Request)
	}{
		{"remote", body, 403, func(r *http.Request) { r.RemoteAddr = "192.0.2.3:1234" }},
		{"external host", body, 403, func(r *http.Request) { r.Host = "example.org" }},
		{"proxy", body, 403, func(r *http.Request) { r.Header.Set("X-Forwarded-For", "192.0.2.3") }},
		{"origin", body, 403, func(r *http.Request) { r.Header.Set("Origin", "https://example.org") }},
		{"wrong type", body, 415, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }},
		{"read", "", 405, func(r *http.Request) { r.Method = "GET" }},
		{"missing", "{}", 400, nil},
		{"empty", `{"token":"  "}`, 400, nil},
		{"bad header", `{"token":"replacement\nextra"}`, 400, nil},
		{"malformed", `{"token":"replacement"`, 400, nil},
		{"extra", body + body, 400, nil},
		{"oversized", body + strings.Repeat(" ", 8192), 400, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("PUT", "http://localhost/api/github-token", strings.NewReader(tt.body))
			req.RemoteAddr = "[::1]:1234"
			req.Header.Set("Content-Type", "application/json")
			if tt.change != nil {
				tt.change(req)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tt.status || strings.Contains(rec.Body.String(), "replacement") || strings.Contains(rec.Body.String(), "original") || worker.token != "original" {
				t.Fatalf("response %d, credential changed or exposed, or unexpected status", rec.Code)
			}
		})
	}
}

// TestTokenRotation exercises the local HTTP API, GitHub authentication, SQLite and cached reads.
func TestTokenRotation(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t, mustLoc(t))
	store := openTestStore(t)
	worker := &syncWorker{}
	handler := newHandler(cfg, store, time.Now, worker)
	summary := func(h http.Handler, initialized, waiting bool) {
		t.Helper()
		body, status := get(h, "/api/summary")
		if status != 200 || strings.Contains(body, `"initialized":true`) != initialized || strings.Contains(body, `"github_token_required":true`) != waiting || strings.Contains(body, "test-secret") {
			t.Fatalf("unexpected summary: %d %s", status, body)
		}
	}
	summary(handler, false, true)
	started := make(chan struct{}, 1)
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer test-secret-old":
			started <- struct{}{}
			<-r.Context().Done()
		case "Bearer test-secret-new":
			writeJSON(w, map[string]any{"total_count": 0, "items": []any{}})
		default:
			t.Error("unexpected GitHub credential")
			w.WriteHeader(401)
		}
	}))
	defer github.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	results := make(chan error, 2)
	go func() {
		defer close(done)
		worker.run(ctx, syncInterval, func(ctx context.Context, token string) {
			client := NewGitHubClient(token, github.Client(), nil, nil)
			client.baseURL = github.URL
			results <- refresh(ctx, cfg, client, store, time.Now(), zap.NewNop())
		})
	}()
	defer func() { cancel(); <-done }()
	put := func(value string) {
		t.Helper()
		req := httptest.NewRequest("PUT", "http://127.0.0.1/api/github-token", strings.NewReader(`{"token":"`+value+`"}`))
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
			t.Fatalf("token PUT = %d", rec.Code)
		}
	}
	put("test-secret-old")
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("token submission did not start a scan")
	}
	summary(handler, false, false)
	put("test-secret-new")
	for i, want := range []error{context.Canceled, nil} {
		select {
		case err := <-results:
			if !errors.Is(err, want) {
				t.Fatalf("scan %d: got %v, want %v", i, err, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("rotation failed to interrupt the old request and restart collection")
		}
	}
	summary(handler, true, false)
	summary(newHandler(cfg, store, time.Now, &syncWorker{}), true, true)
}

// TestSyncWorkerSchedule checks repeated scans and cancellation while a scan is active.
func TestSyncWorkerSchedule(t *testing.T) {
	t.Parallel()
	if syncInterval != 5*time.Minute {
		t.Fatalf("sync interval = %s", syncInterval)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	worker := &syncWorker{}
	worker.setToken("first")
	const interval = 20 * time.Millisecond
	done := make(chan struct{})
	times := make(chan time.Time, 2)
	go func() {
		defer close(done)
		count := 0
		worker.run(ctx, interval, func(pass context.Context, token string) {
			count++
			times <- time.Now()
			if count == 2 {
				<-pass.Done()
			}
		})
	}()
	deadline := time.After(2 * time.Second)
	var first time.Time
	for i := 0; i < 2; i++ {
		select {
		case at := <-times:
			if i == 0 {
				first = at
			} else if at.Sub(first) < interval/2 {
				t.Fatal("worker did not wait between scans")
			}
		case <-deadline:
			t.Fatal("missing periodic scan")
		}
	}
	cancel()
	select {
	case <-done:
	case <-deadline:
		t.Fatal("worker stayed active after shutdown")
	}
}
