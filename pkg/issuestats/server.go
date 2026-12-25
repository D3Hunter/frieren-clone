package issuestats

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"strings"
	"time"

	_ "embed"
	"go.uber.org/zap"
)

//go:embed web/index.html
var pageHTML string

type pageHandler struct {
	cfg    Config
	worker *syncWorker
	store  *SQLiteStore
	now    func() time.Time
}

// NewHandler serves a read-only dashboard for previews. The legacy config
// path argument is unused now that the page no longer prints shell commands.
func NewHandler(cfg Config, _ string, store *SQLiteStore, now func() time.Time) http.Handler {
	return newHandler(cfg, store, now, nil)
}

func newHandler(cfg Config, store *SQLiteStore, now func() time.Time, worker *syncWorker) http.Handler {
	if now == nil {
		now = time.Now
	}
	handler := &pageHandler{cfg: cfg, worker: worker, store: store, now: now}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", handler.page)
	mux.HandleFunc("GET /api/summary", handler.summary)
	if worker != nil {
		mux.HandleFunc("PUT /api/github-token", handler.setToken)
	}
	return mux
}

func (h *pageHandler) page(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, pageHTML)
}

func (h *pageHandler) setToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !directLocalRequest(r) {
		http.Error(w, "token updates require a direct local request", http.StatusForbidden)
		return
	}
	if media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); media != "application/json" {
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF || !validToken(body.Token) {
		http.Error(w, "expected a single JSON object with a nonempty token", http.StatusBadRequest)
		return
	}
	h.worker.setToken(body.Token)
	w.WriteHeader(http.StatusNoContent)
}

// Reject non-local peers, unexpected hosts and common forwarding headers.
// A proxy that rewrites all three must explicitly block the token route.
func directLocalRequest(r *http.Request) bool {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(peer).IsLoopback() {
		return false
	}
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		// HTTP clients can omit the default port from the Host header.
		host = strings.Trim(r.Host, "[]")
	}
	if !net.ParseIP(host).IsLoopback() && !strings.EqualFold(host, "localhost") {
		return false
	}
	return r.Header.Get("Forwarded") == "" && r.Header.Get("X-Forwarded-For") == "" && r.Header.Get("Origin") == ""
}

func validToken(token string) bool {
	for _, c := range token {
		if c < '!' || c > '~' {
			return false
		}
	}
	return token != ""
}

func (h *pageHandler) summary(w http.ResponseWriter, r *http.Request) {
	rows, err := h.load(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	selected, err := prepareSelection(h.cfg, r.URL.Query().Get("repo"), r.URL.Query().Get("severity"), rows)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	tokenRequired := h.worker != nil && !h.worker.configured()
	if selected.uninitialized {
		_ = json.NewEncoder(w).Encode(UninitializedBody{
			Initialized:      false,
			TokenRequired:    tokenRequired,
			Repo:             selected.repoName,
			ReposNeedingInit: selected.needing,
			Repos:            selected.repos,
		})
		return
	}
	summary, err := SummarizeWeek(h.cfg, r.URL.Query().Get("repo"), r.URL.Query().Get("severity"), r.URL.Query().Get("week"), h.now(), rows)
	if err != nil {
		status := http.StatusInternalServerError
		if strings.HasPrefix(err.Error(), "invalid week ") {
			status = http.StatusBadRequest
		}
		http.Error(w, err.Error(), status)
		return
	}
	summary.TokenRequired = tokenRequired
	_ = json.NewEncoder(w).Encode(summary)
}

func (h *pageHandler) load(ctx context.Context) (StoredRows, error) {
	if h.store == nil {
		return StoredRows{}, nil
	}
	return h.store.LoadRows(ctx)
}

// Serve starts collection with the configured GitHub token, or serves cached
// stats until the operator supplies a token through the local endpoint.
func Serve(ctx context.Context, cfg Config, configPath string, logger *zap.Logger) error {
	if logger == nil {
		logger = zap.NewNop()
	}
	return serve(ctx, cfg, configPath, logger, func(token string) *GitHubClient {
		return NewGitHubClient(token, &http.Client{Timeout: time.Minute}, nil, logger)
	})
}

func serve(ctx context.Context, cfg Config, configPath string, logger *zap.Logger, newClient func(string) *GitHubClient) error {
	// Keep the credential out of the dashboard and subsequent refresh config.
	worker := &syncWorker{token: cfg.GitHubToken}
	cfg.GitHubToken = ""
	store, err := Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := rejectCalendarChange(ctx, cfg, store); err != nil {
		return err
	}

	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("listen %s: %w", cfg.Listen, err)
	}
	logger.Info("serving issue stats", zap.String("listen", ln.Addr().String()), zap.String("config", configPath),
		zap.Bool("github_token_required", !worker.configured()))

	workerCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.run(workerCtx, syncInterval, func(pass context.Context, token string) {
			if err := refresh(pass, cfg, newClient(token), store, time.Now(), logger); err != nil && pass.Err() == nil {
				logger.Error("issue stats refresh failed", zap.Error(err))
			}
		})
	}()
	defer func() {
		stop()
		<-done
	}()

	server := &http.Server{
		Handler:     newHandler(cfg, store, time.Now, worker),
		ReadTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		errCh <- server.Serve(ln)
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
		return nil
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
