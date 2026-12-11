package issuestats

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	_ "embed"
	"go.uber.org/zap"
)

//go:embed web/index.html
var pageHTML string

type pageHandler struct {
	cfg        Config
	configPath string
	store      *SQLiteStore
	now        func() time.Time
}

// NewHandler serves the stats page and the summary JSON. A nil store is the
// uninitialized state used when the database file does not exist yet.
func NewHandler(cfg Config, configPath string, store *SQLiteStore, now func() time.Time) http.Handler {
	if now == nil {
		now = time.Now
	}
	handler := &pageHandler{cfg: cfg, configPath: configPath, store: store, now: now}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", handler.page)
	mux.HandleFunc("GET /api/summary", handler.summary)
	return mux
}

func (h *pageHandler) page(w http.ResponseWriter, r *http.Request) {
	boot, err := json.Marshal(map[string]string{"config_path": h.configPath})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(strings.Replace(pageHTML, "__BOOT_JSON__", string(boot), 1)))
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
	if selected.uninitialized {
		_ = json.NewEncoder(w).Encode(UninitializedBody{
			Initialized:      false,
			Repo:             selected.repoName,
			ReposNeedingInit: selected.needing,
			Repos:            selected.repos,
		})
		return
	}
	summary, err := Summarize(h.cfg, r.URL.Query().Get("repo"), r.URL.Query().Get("severity"), h.now(), rows)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_ = json.NewEncoder(w).Encode(summary)
}

func (h *pageHandler) load(ctx context.Context) (StoredRows, error) {
	if h.store == nil {
		return StoredRows{}, nil
	}
	return h.store.LoadRows(ctx)
}

// Serve listens on the configured address and serves stored stats.
// A missing database file still listens and does not create the file.
// Settings that disagree with the config are returned before the port is bound.
func Serve(ctx context.Context, cfg Config, configPath string, logger *zap.Logger) error {
	if logger == nil {
		logger = zap.NewNop()
	}
	var store *SQLiteStore
	if _, err := os.Stat(cfg.DBPath); err == nil {
		store, err = Open(cfg.DBPath)
		if err != nil {
			return err
		}
		defer store.Close()
		if err := rejectCalendarChange(ctx, cfg, store); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("listen %s: %w", cfg.Listen, err)
	}
	logger.Info("serving", zap.String("listen", cfg.Listen))
	server := &http.Server{Handler: NewHandler(cfg, configPath, store, time.Now)}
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
