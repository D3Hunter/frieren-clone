package issuestats

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"go.uber.org/zap"
)

func isCritical(severity string) bool {
	// Match the dashboard's priority chips, including configured names like "critical".
	return strings.EqualFold(severity[strings.LastIndexByte(severity, '/')+1:], "critical")
}

// previousCritical returns the last snapshot's critical issues, excluding any
// still awaiting delivery so that those are retried on this scan.
func (tx *Tx) previousCritical(ctx context.Context, repoID int64) (map[int]bool, error) {
	// A week with no open issues has no snapshot rows. Use the count marker
	// to distinguish that observation from a history-only week.
	var week string
	var recorded bool
	err := tx.tx.QueryRowContext(ctx, `SELECT week_start, severity_recorded FROM week_stats
        WHERE repo_id = ? AND open_count IS NOT NULL ORDER BY week_start DESC LIMIT 1`, repoID).Scan(&week, &recorded)
	if err == sql.ErrNoRows || (err == nil && !recorded) {
		// A legacy database without observed severities needs a silent baseline.
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := tx.tx.QueryContext(ctx, `SELECT s.number, COALESCE(s.severity, '')
        FROM week_snapshots s LEFT JOIN pending_critical_alerts p USING(repo_id, number)
        WHERE s.repo_id = ? AND s.week_start = ? AND p.number IS NULL`, repoID, week)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	previous := make(map[int]bool)
	for rows.Next() {
		var number int
		var severity string
		if err := rows.Scan(&number, &severity); err != nil {
			return nil, err
		}
		if isCritical(severity) {
			previous[number] = true
		}
	}
	return previous, rows.Err()
}

// stageCriticalAlerts runs before replacing the current snapshot. Rebuild the
// pending set so closing or downgrading an issue cancels its undelivered alert.
func (tx *Tx) stageCriticalAlerts(ctx context.Context, repo readyRepo, open []Issue) ([]Issue, error) {
	var previous map[int]bool
	if repo.webhook.url != "" {
		var err error
		previous, err = tx.previousCritical(ctx, repo.id)
		if err != nil {
			return nil, err
		}
	}
	if _, err := tx.tx.ExecContext(ctx, "DELETE FROM pending_critical_alerts WHERE repo_id = ?", repo.id); err != nil {
		return nil, err
	}
	if previous == nil {
		return nil, nil
	}
	var alerts []Issue
	for _, issue := range open {
		if previous[issue.Number] || !isCritical(Severity(issue.Labels, repo.cfg.SeverityLabels)) {
			continue
		}
		if _, err := tx.tx.ExecContext(ctx, `INSERT INTO pending_critical_alerts(repo_id, number) VALUES (?, ?)`, repo.id, issue.Number); err != nil {
			return nil, err
		}
		alerts = append(alerts, issue)
	}
	return alerts, nil
}

func (s *SQLiteStore) deliverCriticalAlerts(ctx context.Context, repo readyRepo, alerts []Issue, logger *zap.Logger) {
	// Bound the whole batch so a slow bot cannot stall scans of other repositories.
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for _, alert := range alerts {
		if ctx.Err() != nil {
			return
		}
		if err := repo.webhook.send(ctx, repo.cfg.Name, alert); err != nil {
			logger.Warn("send critical issue alert", zap.Int("issue", alert.Number), zap.Error(err))
			continue
		}
		if _, err := s.db.ExecContext(ctx, `DELETE FROM pending_critical_alerts WHERE repo_id = ? AND number = ?`,
			repo.id, alert.Number); err != nil {
			logger.Warn("acknowledge critical issue alert", zap.Int("issue", alert.Number), zap.Error(err))
		}
	}
}
