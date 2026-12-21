package issuestats

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// SQLiteStore persists issues, week events, and open snapshots in one file.
type SQLiteStore struct {
	db *sql.DB
}

// WeekEvent is one new or fixed observation for an issue in a week.
type WeekEvent struct {
	Number int
	Kind   string
	Labels []string
}

// WeekStats is the saved counts for one repo week.
type WeekStats struct {
	WeekStart         string
	NewCount          int
	FixedCount        int
	OpenCount         *int
	ScannedAt         *time.Time
	SeverityRecorded  bool
	LinkedPRRecorded  bool
	OwnershipRecorded bool
}

// Open creates the database file and schema. The file uses WAL mode so a reader
// can run while a scan writes.
func Open(path string) (*SQLiteStore, error) {
	if dir := filepath.Dir(path); dir != "." && dir != "" {
		// The default database lives in ~/.issuestats, which may not exist yet.
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create db directory: %w", err)
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	store := &SQLiteStore{db: db}
	if _, err := db.Exec(`PRAGMA journal_mode=WAL`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("enable wal: %w", err)
	}
	if _, err := db.Exec(`PRAGMA busy_timeout=5000`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("set busy timeout: %w", err)
	}
	if _, err := db.Exec(`PRAGMA foreign_keys=ON`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("enable foreign keys: %w", err)
	}
	if err := store.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

// Close closes the database.
func (s *SQLiteStore) Close() error {
	return s.db.Close()
}

func (s *SQLiteStore) migrate() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS repos (
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL UNIQUE,
  query TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS issues (
  repo_id INTEGER NOT NULL,
  number INTEGER NOT NULL,
  title TEXT NOT NULL,
  url TEXT NOT NULL,
  state TEXT NOT NULL,
  created_at TEXT NOT NULL,
  closed_at TEXT,
  labels_json TEXT NOT NULL,
  assignees_json TEXT,
  pr_authors_json TEXT,
  PRIMARY KEY (repo_id, number)
);
CREATE TABLE IF NOT EXISTS week_events (
  repo_id INTEGER NOT NULL,
  week_start TEXT NOT NULL,
  number INTEGER NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('new', 'fixed')),
	labels_json TEXT,
  PRIMARY KEY (repo_id, week_start, number, kind)
);
CREATE TABLE IF NOT EXISTS week_snapshots (
  repo_id INTEGER NOT NULL,
  week_start TEXT NOT NULL,
  number INTEGER NOT NULL,
  severity TEXT,
  linked_pr INTEGER,
  PRIMARY KEY (repo_id, week_start, number)
);
CREATE TABLE IF NOT EXISTS week_stats (
  repo_id INTEGER NOT NULL,
  week_start TEXT NOT NULL,
  new_count INTEGER NOT NULL,
  fixed_count INTEGER NOT NULL,
  open_count INTEGER,
  scanned_at TEXT,
  severity_recorded INTEGER NOT NULL DEFAULT 0,
  linked_pr_recorded INTEGER NOT NULL DEFAULT 0,
  ownership_recorded INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (repo_id, week_start)
);
CREATE TABLE IF NOT EXISTS repo_sync (
  repo_id INTEGER PRIMARY KEY REFERENCES repos(id),
  initialized_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS pending_critical_alerts (
  repo_id INTEGER NOT NULL REFERENCES repos(id),
  number INTEGER NOT NULL,
  PRIMARY KEY (repo_id, number)
);
CREATE TABLE IF NOT EXISTS settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);`)
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	if err := s.ensureColumn("week_snapshots", "severity", "severity TEXT"); err != nil {
		return err
	}
	if err := s.ensureColumn("week_snapshots", "linked_pr", "linked_pr INTEGER"); err != nil {
		return err
	}
	if err := s.ensureColumn("week_stats", "severity_recorded", "severity_recorded INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := s.ensureColumn("week_stats", "linked_pr_recorded", "linked_pr_recorded INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := s.ensureColumn("week_stats", "ownership_recorded", "ownership_recorded INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := s.ensureColumn("issues", "assignees_json", "assignees_json TEXT"); err != nil {
		return err
	}
	if err := s.ensureColumn("issues", "pr_authors_json", "pr_authors_json TEXT"); err != nil {
		return err
	}
	if err := s.ensureColumn("week_events", "labels_json", "labels_json TEXT"); err != nil {
		return err
	}
	// Old events have no observed label history. Freeze their last stored labels
	// once so future issue updates cannot keep rewriting the displayed trend.
	if _, err := s.db.Exec(`UPDATE week_events SET labels_json = (
  SELECT i.labels_json FROM issues i WHERE i.repo_id = week_events.repo_id AND i.number = week_events.number
) WHERE labels_json IS NULL AND EXISTS (
  SELECT 1 FROM issues i WHERE i.repo_id = week_events.repo_id AND i.number = week_events.number
)`); err != nil {
		return fmt.Errorf("freeze legacy event labels: %w", err)
	}
	return nil
}

func (s *SQLiteStore) ensureColumn(table, column, definition string) error {
	rows, err := s.db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return fmt.Errorf("inspect %s columns: %w", table, err)
	}
	found := false
	for rows.Next() {
		var cid, notnull, pk int
		var name, kind string
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &name, &kind, &notnull, &defaultValue, &pk); err != nil {
			rows.Close()
			return fmt.Errorf("scan %s columns: %w", table, err)
		}
		if name == column {
			found = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("list %s columns: %w", table, err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close %s columns: %w", table, err)
	}
	if found {
		return nil
	}
	if _, err := s.db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + definition); err != nil {
		return fmt.Errorf("add %s.%s: %w", table, column, err)
	}
	return nil
}

// Within runs fn in one transaction. A non-nil error rolls the transaction back.
func (s *SQLiteStore) Within(ctx context.Context, fn func(tx *Tx) error) error {
	sqlTx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	if err := fn(&Tx{tx: sqlTx}); err != nil {
		_ = sqlTx.Rollback()
		return err
	}
	if err := sqlTx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// Tx is one SQLite transaction.
type Tx struct {
	tx *sql.Tx
}

// FirstStatsWeek returns the earliest stored weekly bucket for a repository.
func (tx *Tx) FirstStatsWeek(ctx context.Context, repoID int64) (string, error) {
	var first sql.NullString
	if err := tx.tx.QueryRowContext(ctx, `SELECT MIN(week_start) FROM week_stats WHERE repo_id = ?`, repoID).Scan(&first); err != nil {
		return "", fmt.Errorf("first stats week: %w", err)
	}
	return first.String, nil
}

// SaveSettings stores the calendar used to derive week keys.
func (tx *Tx) SaveSettings(ctx context.Context, timezone, weekStart string) error {
	for key, value := range map[string]string{"timezone": timezone, "week_start": weekStart} {
		if _, err := tx.tx.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES(?, ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value); err != nil {
			return fmt.Errorf("save setting %s: %w", key, err)
		}
	}
	return nil
}

// Settings returns the stored timezone and week start.
func (tx *Tx) Settings(ctx context.Context) (string, string, bool, error) {
	timezone, okTZ, err := tx.setting(ctx, "timezone")
	if err != nil {
		return "", "", false, err
	}
	weekStart, okWeek, err := tx.setting(ctx, "week_start")
	if err != nil {
		return "", "", false, err
	}
	if !okTZ || !okWeek {
		return "", "", false, nil
	}
	return timezone, weekStart, true, nil
}

func (tx *Tx) setting(ctx context.Context, key string) (string, bool, error) {
	var value string
	err := tx.tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read setting %s: %w", key, err)
	}
	return value, true, nil
}

// UpsertRepo inserts or updates a repository and returns its id.
func (tx *Tx) UpsertRepo(ctx context.Context, name, query string) (int64, error) {
	if _, err := tx.tx.ExecContext(ctx, `INSERT INTO repos(name, query) VALUES(?, ?)
ON CONFLICT(name) DO UPDATE SET query = excluded.query`, name, query); err != nil {
		return 0, fmt.Errorf("upsert repo: %w", err)
	}
	var id int64
	if err := tx.tx.QueryRowContext(ctx, `SELECT id FROM repos WHERE name = ?`, name).Scan(&id); err != nil {
		return 0, fmt.Errorf("repo id: %w", err)
	}
	return id, nil
}

// RepoID returns the id of a stored repository.
func (tx *Tx) RepoID(ctx context.Context, name string) (int64, bool, error) {
	var id int64
	err := tx.tx.QueryRowContext(ctx, `SELECT id FROM repos WHERE name = ?`, name).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("repo id: %w", err)
	}
	return id, true, nil
}

// UpsertIssues inserts or replaces the stored fields of each issue.
func (tx *Tx) UpsertIssues(ctx context.Context, repoID int64, issues []Issue) error {
	for _, issue := range issues {
		labels, err := json.Marshal(issue.Labels)
		if err != nil {
			return fmt.Errorf("encode labels: %w", err)
		}
		if issue.Labels == nil {
			labels = []byte("[]")
		}
		// A nil owner slice means this scan did not observe ownership, so leave
		// any previously saved value intact on conflict.
		var assignees, authors any
		if issue.Assignees != nil {
			encoded, err := json.Marshal(issue.Assignees)
			if err != nil {
				return fmt.Errorf("encode assignees: %w", err)
			}
			assignees = string(encoded)
		}
		if issue.PRAuthor != nil {
			encoded, err := json.Marshal(issue.PRAuthor)
			if err != nil {
				return fmt.Errorf("encode PR authors: %w", err)
			}
			authors = string(encoded)
		}
		var closed any
		if issue.ClosedAt != nil {
			closed = issue.ClosedAt.UTC().Format(time.RFC3339)
		}
		if _, err := tx.tx.ExecContext(ctx, `INSERT INTO issues(repo_id, number, title, url, state, created_at, closed_at, labels_json, assignees_json, pr_authors_json)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(repo_id, number) DO UPDATE SET
  title = excluded.title,
  url = excluded.url,
  state = excluded.state,
  created_at = excluded.created_at,
  closed_at = excluded.closed_at,
  labels_json = excluded.labels_json,
  assignees_json = COALESCE(excluded.assignees_json, issues.assignees_json),
  pr_authors_json = COALESCE(excluded.pr_authors_json, issues.pr_authors_json)`,
			repoID, issue.Number, issue.Title, issue.URL, issue.State, issue.CreatedAt.UTC().Format(time.RFC3339), closed, string(labels), assignees, authors); err != nil {
			return fmt.Errorf("upsert issue %d: %w", issue.Number, err)
		}
	}
	return nil
}

// IssuesByRepo returns the issues stored for one repository.
func (tx *Tx) IssuesByRepo(ctx context.Context, repoID int64) ([]Issue, error) {
	rows, err := tx.tx.QueryContext(ctx, `SELECT number, title, url, state, created_at, closed_at, labels_json, assignees_json, pr_authors_json
FROM issues WHERE repo_id = ? ORDER BY number`, repoID)
	if err != nil {
		return nil, fmt.Errorf("list issues: %w", err)
	}
	defer rows.Close()
	var out []Issue
	for rows.Next() {
		issue, err := scanIssue(rows, nil)
		if err != nil {
			return nil, err
		}
		out = append(out, issue)
	}
	return out, rows.Err()
}

func scanIssue(rows *sql.Rows, name *string) (Issue, error) {
	var issue Issue
	var created, labels string
	var closed, assignees, authors sql.NullString
	dest := []any{&issue.Number, &issue.Title, &issue.URL, &issue.State, &created, &closed, &labels, &assignees, &authors}
	if name != nil {
		dest = append([]any{name}, dest...)
	}
	if err := rows.Scan(dest...); err != nil {
		return Issue{}, fmt.Errorf("scan issue: %w", err)
	}
	parsed, err := time.Parse(time.RFC3339, created)
	if err != nil {
		return Issue{}, fmt.Errorf("parse created_at: %w", err)
	}
	issue.CreatedAt = parsed
	if closed.Valid {
		closedAt, err := time.Parse(time.RFC3339, closed.String)
		if err != nil {
			return Issue{}, fmt.Errorf("parse closed_at: %w", err)
		}
		issue.ClosedAt = &closedAt
	}
	if err := json.Unmarshal([]byte(labels), &issue.Labels); err != nil {
		return Issue{}, fmt.Errorf("decode labels: %w", err)
	}
	if assignees.Valid {
		if err := json.Unmarshal([]byte(assignees.String), &issue.Assignees); err != nil {
			return Issue{}, fmt.Errorf("decode assignees: %w", err)
		}
	}
	if authors.Valid {
		if err := json.Unmarshal([]byte(authors.String), &issue.PRAuthor); err != nil {
			return Issue{}, fmt.Errorf("decode PR authors: %w", err)
		}
	}
	return issue, nil
}

// ReplaceWeekEvents replaces the new and fixed rows for one week.
func (tx *Tx) ReplaceWeekEvents(ctx context.Context, repoID int64, weekStart string, events []WeekEvent) error {
	if _, err := tx.tx.ExecContext(ctx, `DELETE FROM week_events WHERE repo_id = ? AND week_start = ?`, repoID, weekStart); err != nil {
		return fmt.Errorf("delete week events: %w", err)
	}
	for _, event := range events {
		var labels any
		if event.Labels != nil {
			encoded, err := json.Marshal(event.Labels)
			if err != nil {
				return fmt.Errorf("encode event labels: %w", err)
			}
			labels = string(encoded)
		}
		if _, err := tx.tx.ExecContext(ctx, `INSERT INTO week_events(repo_id, week_start, number, kind, labels_json) VALUES(?, ?, ?, ?, ?)`,
			repoID, weekStart, event.Number, event.Kind, labels); err != nil {
			return fmt.Errorf("insert week event: %w", err)
		}
	}
	return nil
}

// WeekEvents returns the events stored for one week.
func (tx *Tx) WeekEvents(ctx context.Context, repoID int64, weekStart string) ([]WeekEvent, error) {
	rows, err := tx.tx.QueryContext(ctx, `SELECT number, kind, labels_json FROM week_events WHERE repo_id = ? AND week_start = ? ORDER BY number, kind`, repoID, weekStart)
	if err != nil {
		return nil, fmt.Errorf("list week events: %w", err)
	}
	defer rows.Close()
	var out []WeekEvent
	for rows.Next() {
		var event WeekEvent
		var labels sql.NullString
		if err := rows.Scan(&event.Number, &event.Kind, &labels); err != nil {
			return nil, fmt.Errorf("scan week event: %w", err)
		}
		if labels.Valid {
			if err := json.Unmarshal([]byte(labels.String), &event.Labels); err != nil {
				return nil, fmt.Errorf("decode event labels: %w", err)
			}
		}
		out = append(out, event)
	}
	return out, rows.Err()
}

// ReplaceSnapshot replaces the open issue numbers stored for one week.
func (tx *Tx) ReplaceSnapshot(ctx context.Context, repoID int64, weekStart string, numbers []int) error {
	if _, err := tx.tx.ExecContext(ctx, `DELETE FROM week_snapshots WHERE repo_id = ? AND week_start = ?`, repoID, weekStart); err != nil {
		return fmt.Errorf("delete snapshot: %w", err)
	}
	for _, number := range numbers {
		if _, err := tx.tx.ExecContext(ctx, `INSERT INTO week_snapshots(repo_id, week_start, number) VALUES(?, ?, ?)`, repoID, weekStart, number); err != nil {
			return fmt.Errorf("insert snapshot: %w", err)
		}
	}
	return nil
}

// ReplaceSnapshotWithSeverity replaces one week's open snapshot and saves each issue's severity at observation time.
func (tx *Tx) ReplaceSnapshotWithSeverity(ctx context.Context, repoID int64, weekStart string, issues []Issue, severityLabels []string) error {
	return tx.replaceSnapshotWithMetadata(ctx, repoID, weekStart, issues, severityLabels, nil, false)
}

// ReplaceSnapshotWithLinkedPR saves each open issue's severity and whether a linked PR was found.
func (tx *Tx) ReplaceSnapshotWithLinkedPR(ctx context.Context, repoID int64, weekStart string, issues []Issue, severityLabels []string, linked map[int]struct{}) error {
	return tx.replaceSnapshotWithMetadata(ctx, repoID, weekStart, issues, severityLabels, linked, true)
}

func (tx *Tx) replaceSnapshotWithMetadata(ctx context.Context, repoID int64, weekStart string, issues []Issue, severityLabels []string, linked map[int]struct{}, linkedKnown bool) error {
	if _, err := tx.tx.ExecContext(ctx, `DELETE FROM week_snapshots WHERE repo_id = ? AND week_start = ?`, repoID, weekStart); err != nil {
		return fmt.Errorf("delete snapshot: %w", err)
	}
	for _, issue := range issues {
		// The severity-only writer leaves legacy linkage unknown rather than false.
		var hasLinkedPR any
		if linkedKnown {
			_, hasLinkedPR = linked[issue.Number]
		}
		if _, err := tx.tx.ExecContext(ctx, `INSERT INTO week_snapshots(repo_id, week_start, number, severity, linked_pr) VALUES(?, ?, ?, ?, ?)`, repoID, weekStart, issue.Number, Severity(issue.Labels, severityLabels), hasLinkedPR); err != nil {
			return fmt.Errorf("insert snapshot severity: %w", err)
		}
	}
	return nil
}

// SnapshotNumbers returns the issue numbers in one open snapshot.
func (tx *Tx) SnapshotNumbers(ctx context.Context, repoID int64, weekStart string) ([]int, error) {
	rows, err := tx.tx.QueryContext(ctx, `SELECT number FROM week_snapshots WHERE repo_id = ? AND week_start = ? ORDER BY number`, repoID, weekStart)
	if err != nil {
		return nil, fmt.Errorf("list snapshot: %w", err)
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var number int
		if err := rows.Scan(&number); err != nil {
			return nil, fmt.Errorf("scan snapshot: %w", err)
		}
		out = append(out, number)
	}
	return out, rows.Err()
}

// PutWeekStats inserts or replaces the counts for one week.
func (tx *Tx) PutWeekStats(ctx context.Context, repoID int64, stats WeekStats) error {
	var open any
	if stats.OpenCount != nil {
		open = *stats.OpenCount
	}
	var scanned any
	if stats.ScannedAt != nil {
		scanned = stats.ScannedAt.UTC().Format(time.RFC3339)
	}
	_, err := tx.tx.ExecContext(ctx, `INSERT INTO week_stats(repo_id, week_start, new_count, fixed_count, open_count, scanned_at, severity_recorded, linked_pr_recorded, ownership_recorded)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(repo_id, week_start) DO UPDATE SET
  new_count = excluded.new_count,
  fixed_count = excluded.fixed_count,
  open_count = excluded.open_count,
  scanned_at = excluded.scanned_at,
  severity_recorded = excluded.severity_recorded,
  linked_pr_recorded = excluded.linked_pr_recorded,
  ownership_recorded = excluded.ownership_recorded`,
		repoID, stats.WeekStart, stats.NewCount, stats.FixedCount, open, scanned, stats.SeverityRecorded, stats.LinkedPRRecorded, stats.OwnershipRecorded)
	if err != nil {
		return fmt.Errorf("put week stats: %w", err)
	}
	return nil
}

// GetWeekStats returns the stored counts for one week.
func (tx *Tx) GetWeekStats(ctx context.Context, repoID int64, weekStart string) (WeekStats, bool, error) {
	var stats WeekStats
	var open sql.NullInt64
	var scanned sql.NullString
	err := tx.tx.QueryRowContext(ctx, `SELECT new_count, fixed_count, open_count, scanned_at, severity_recorded, linked_pr_recorded, ownership_recorded FROM week_stats WHERE repo_id = ? AND week_start = ?`, repoID, weekStart).
		Scan(&stats.NewCount, &stats.FixedCount, &open, &scanned, &stats.SeverityRecorded, &stats.LinkedPRRecorded, &stats.OwnershipRecorded)
	if err == sql.ErrNoRows {
		return WeekStats{}, false, nil
	}
	if err != nil {
		return WeekStats{}, false, fmt.Errorf("get week stats: %w", err)
	}
	stats.WeekStart = weekStart
	if open.Valid {
		value := int(open.Int64)
		stats.OpenCount = &value
	}
	if scanned.Valid {
		parsed, err := time.Parse(time.RFC3339, scanned.String)
		if err != nil {
			return WeekStats{}, false, fmt.Errorf("parse scanned_at: %w", err)
		}
		stats.ScannedAt = &parsed
	}
	return stats, true, nil
}

// WeekScanned reports whether a week has any saved scan timestamp.
func (tx *Tx) WeekScanned(ctx context.Context, repoID int64, weekStart string) (bool, error) {
	stats, ok, err := tx.GetWeekStats(ctx, repoID, weekStart)
	if err != nil || !ok {
		return false, err
	}
	return stats.ScannedAt != nil, nil
}

// MarkInitialized records the first init time for a repository.
func (tx *Tx) MarkInitialized(ctx context.Context, repoID int64, at time.Time) error {
	_, err := tx.tx.ExecContext(ctx, `INSERT INTO repo_sync(repo_id, initialized_at) VALUES(?, ?)`, repoID, at.UTC().Format(time.RFC3339))
	if err != nil {
		return fmt.Errorf("mark initialized: %w", err)
	}
	return nil
}

// InitializedAt returns the first init time for a repository.
func (tx *Tx) InitializedAt(ctx context.Context, repoID int64) (time.Time, bool, error) {
	var raw string
	err := tx.tx.QueryRowContext(ctx, `SELECT initialized_at FROM repo_sync WHERE repo_id = ?`, repoID).Scan(&raw)
	if err == sql.ErrNoRows {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, fmt.Errorf("initialized at: %w", err)
	}
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("parse initialized_at: %w", err)
	}
	return parsed, true, nil
}

// LoadRows reads every stored repo, issue, event, snapshot, and week count.
func (s *SQLiteStore) LoadRows(ctx context.Context) (StoredRows, error) {
	out := StoredRows{
		Issues:      map[string][]Issue{},
		Events:      map[string][]StoredEvent{},
		Snapshots:   map[string][]StoredSnapshot{},
		Stats:       map[string][]WeekStats{},
		Initialized: map[string]time.Time{},
	}
	err := s.Within(ctx, func(tx *Tx) error {
		issueRows, err := tx.tx.QueryContext(ctx, `SELECT r.name, i.number, i.title, i.url, i.state, i.created_at, i.closed_at, i.labels_json, i.assignees_json, i.pr_authors_json
FROM issues i JOIN repos r ON r.id = i.repo_id ORDER BY r.name, i.number`)
		if err != nil {
			return fmt.Errorf("load issues: %w", err)
		}
		defer issueRows.Close()
		for issueRows.Next() {
			var name string
			issue, err := scanIssue(issueRows, &name)
			if err != nil {
				return fmt.Errorf("scan loaded issue: %w", err)
			}
			out.Issues[name] = append(out.Issues[name], issue)
		}
		if err := issueRows.Err(); err != nil {
			return err
		}

		eventRows, err := tx.tx.QueryContext(ctx, `SELECT r.name, e.week_start, e.number, e.kind, e.labels_json
FROM week_events e JOIN repos r ON r.id = e.repo_id ORDER BY e.week_start, e.number, e.kind`)
		if err != nil {
			return fmt.Errorf("load events: %w", err)
		}
		defer eventRows.Close()
		for eventRows.Next() {
			var name string
			var event StoredEvent
			var labels sql.NullString
			if err := eventRows.Scan(&name, &event.WeekStart, &event.Number, &event.Kind, &labels); err != nil {
				return fmt.Errorf("scan loaded event: %w", err)
			}
			if labels.Valid {
				if err := json.Unmarshal([]byte(labels.String), &event.Labels); err != nil {
					return fmt.Errorf("decode loaded event labels: %w", err)
				}
			}
			out.Events[name] = append(out.Events[name], event)
		}
		if err := eventRows.Err(); err != nil {
			return err
		}

		snapRows, err := tx.tx.QueryContext(ctx, `SELECT r.name, s.week_start, s.number, s.severity, s.linked_pr
FROM week_snapshots s JOIN repos r ON r.id = s.repo_id ORDER BY s.number`)
		if err != nil {
			return fmt.Errorf("load snapshots: %w", err)
		}
		defer snapRows.Close()
		for snapRows.Next() {
			var name string
			var snap StoredSnapshot
			var severity sql.NullString
			var linked sql.NullBool
			if err := snapRows.Scan(&name, &snap.WeekStart, &snap.Number, &severity, &linked); err != nil {
				return fmt.Errorf("scan loaded snapshot: %w", err)
			}
			if severity.Valid {
				snap.Severity = &severity.String
			}
			if linked.Valid {
				snap.LinkedPR = &linked.Bool
			}
			out.Snapshots[name] = append(out.Snapshots[name], snap)
		}
		if err := snapRows.Err(); err != nil {
			return err
		}

		statRows, err := tx.tx.QueryContext(ctx, `SELECT r.name, s.week_start, s.new_count, s.fixed_count, s.open_count, s.scanned_at, s.severity_recorded, s.linked_pr_recorded, s.ownership_recorded
FROM week_stats s JOIN repos r ON r.id = s.repo_id`)
		if err != nil {
			return fmt.Errorf("load stats: %w", err)
		}
		defer statRows.Close()
		for statRows.Next() {
			var name string
			var stats WeekStats
			var open sql.NullInt64
			var scanned sql.NullString
			if err := statRows.Scan(&name, &stats.WeekStart, &stats.NewCount, &stats.FixedCount, &open, &scanned, &stats.SeverityRecorded, &stats.LinkedPRRecorded, &stats.OwnershipRecorded); err != nil {
				return fmt.Errorf("scan loaded stats: %w", err)
			}
			if open.Valid {
				value := int(open.Int64)
				stats.OpenCount = &value
			}
			if scanned.Valid {
				parsed, err := time.Parse(time.RFC3339, scanned.String)
				if err != nil {
					return fmt.Errorf("parse scanned_at: %w", err)
				}
				stats.ScannedAt = &parsed
			}
			out.Stats[name] = append(out.Stats[name], stats)
		}
		if err := statRows.Err(); err != nil {
			return err
		}

		initRows, err := tx.tx.QueryContext(ctx, `SELECT r.name, s.initialized_at FROM repo_sync s JOIN repos r ON r.id = s.repo_id`)
		if err != nil {
			return fmt.Errorf("load initialized: %w", err)
		}
		defer initRows.Close()
		for initRows.Next() {
			var name, raw string
			if err := initRows.Scan(&name, &raw); err != nil {
				return fmt.Errorf("scan initialized: %w", err)
			}
			parsed, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				return fmt.Errorf("parse initialized_at: %w", err)
			}
			out.Initialized[name] = parsed
		}
		return initRows.Err()
	})
	if err != nil {
		return StoredRows{}, err
	}
	return out, nil
}
