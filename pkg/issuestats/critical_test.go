package issuestats

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"
)

// TestCriticalAlerts exercises the server's automatic init and incremental scans across restarts.
func TestCriticalAlerts(t *testing.T) {
	ctx := context.Background()
	cfg := testConfig(t, mustLoc(t))
	now := time.Date(2026, 12, 17, 23, 50, 0, 0, cfg.Location)
	path := filepath.Join(t.TempDir(), "issues.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	var mu sync.Mutex
	var messages []string
	fail := false
	const secret = "example-secret"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/hook" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("expected JSON POST to configured webhook")
		}
		var msg struct {
			Type      string          `json:"msg_type"`
			Card      json.RawMessage `json:"card"`
			Timestamp string          `json:"timestamp"`
			Sign      string          `json:"sign"`
		}
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
			t.Error(err)
		}
		if msg.Type != "interactive" || !strings.Contains(string(msg.Card), `"tag":"markdown"`) {
			t.Errorf("missing Markdown webhook card: %s", msg.Card)
		}
		stamp, err := strconv.ParseInt(msg.Timestamp, 10, 64)
		if err != nil || time.Since(time.Unix(stamp, 0)).Abs() > time.Minute || msg.Sign != webhookSignature(msg.Timestamp, secret) {
			t.Error("expected a current, signed webhook request")
		}
		mu.Lock()
		defer mu.Unlock()
		messages = append(messages, string(msg.Card))
		if fail {
			_, _ = w.Write([]byte(`{"code":10001,"msg":"failed"}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	defer server.Close()
	cfg.LarkWebhookURL = server.URL + "/hook"
	cfg.LarkWebhookSecret = secret
	critical := []string{"severity/CRITICAL"}
	open := []Issue{openIssue(1, now, critical), openIssue(2, now, []string{"severity/major"})}
	client := &fakeSearch{fn: func(q string) ([]Issue, error) {
		if q == OpenQuery(cfg.Repos[0].Name, cfg.Repos[0].Query) {
			return open, nil
		}
		return nil, nil
	}}
	scan := func(want int, reject bool) {
		t.Helper()
		mu.Lock()
		fail = reject
		mu.Unlock()
		if err := refresh(ctx, cfg, client, store, now, zap.NewNop()); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(messages) != want {
			t.Fatalf("got %d messages, want %d: %v", len(messages), want, messages)
		}
		now = now.Add(5 * time.Minute)
	}
	scan(0, false) // Init includes the current week.
	scan(0, false)
	open[1].Labels = critical
	open = append(open, openIssue(3, now, critical))
	scan(2, false) // First scan of a new week, one upgrade and one new issue.
	for i, ref := range []string{"owner/name#2", "owner/name#3"} {
		if !strings.Contains(messages[i], ref) || !strings.Contains(messages[i], open[i+1].URL) || !strings.Contains(messages[i], open[i+1].Title) {
			t.Fatalf("missing issue details in %s", messages[i])
		}
	}
	scan(2, false)
	open = append(open, openIssue(4, now, critical))
	scan(3, true)
	id, _ := findRepo(t, store, "owner/name")
	if got := loadSnapshot(t, store, id, "2026-12-18"); len(got) != 4 {
		t.Fatalf("snapshot after failure = %v", got)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	store = reopened
	scan(4, false)
	scan(4, false)
	open = append(open, openIssue(5, now, critical))
	scan(5, true)
	open[4].Labels = nil
	scan(5, false)
	open = nil
	scan(5, false)
	open = []Issue{openIssue(1, now, critical)}
	scan(6, false) // Reopened after a genuinely empty snapshot.
	cfg.LarkWebhookURL = ""
	open = append(open, openIssue(6, now, critical))
	scan(6, false)
	cfg.LarkWebhookURL = server.URL + "/hook"
	scan(6, false)
}

// TestCriticalAlertAfterCommit verifies that a rolled-back scan never sends an alert.
func TestCriticalAlertAfterCommit(t *testing.T) {
	ctx := context.Background()
	cfg := testConfig(t, mustLoc(t))
	cfg.Repos[0].SeverityLabels = []string{"major", "critical"}
	now := time.Date(2026, 12, 15, 15, 0, 0, 0, cfg.Location)
	store := openTestStore(t)
	var sent atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sent.Add(1)
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	defer server.Close()
	cfg.LarkWebhookURL = server.URL + "/hook"
	client := &fakeSearch{fn: func(string) ([]Issue, error) { return nil, nil }}
	if err := Init(ctx, cfg, client, store, now, nil); err != nil {
		t.Fatal(err)
	}
	client.fn = func(q string) ([]Issue, error) {
		if q == OpenQuery(cfg.Repos[0].Name, cfg.Repos[0].Query) {
			return []Issue{
				openIssue(1, now, []string{"CRITICAL"}),
				openIssue(2, now, []string{"critical", "major"}),
			}, nil
		}
		return nil, nil
	}
	if _, err := store.db.Exec(`CREATE TRIGGER fail_snapshot BEFORE INSERT ON week_snapshots
		BEGIN SELECT RAISE(ABORT, 'snapshot failed'); END`); err != nil {
		t.Fatal(err)
	}
	if err := Sync(ctx, cfg, client, store, now, false, nil); err == nil || sent.Load() != 0 {
		t.Fatalf("failed sync: err=%v sends=%d", err, sent.Load())
	}
	if _, err := store.db.Exec("DROP TRIGGER fail_snapshot"); err != nil {
		t.Fatal(err)
	}
	for _, rebuild := range []bool{false, true} {
		if err := Sync(ctx, cfg, client, store, now, rebuild, nil); err != nil || sent.Load() != 1 {
			t.Fatalf("rebuild=%v: err=%v sends=%d", rebuild, err, sent.Load())
		}
	}
}
