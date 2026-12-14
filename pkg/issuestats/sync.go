package issuestats

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.uber.org/zap"
)

// Init stores the issues that are open now and records the calendar settings
// before any repository row is written.
func Init(ctx context.Context, cfg Config, client SearchClient, store *SQLiteStore, now time.Time, logger *zap.Logger) error {
	if logger == nil {
		logger = zap.NewNop()
	}
	if err := rejectCalendarChange(ctx, cfg, store); err != nil {
		return err
	}
	if err := store.Within(ctx, func(tx *Tx) error {
		_, _, ok, err := tx.Settings(ctx)
		if err != nil || ok {
			return err
		}
		// The calendar is locked before any repo row so a failed search cannot
		// leave issues without the week definition that will be used later.
		return tx.SaveSettings(ctx, cfg.Timezone, cfg.WeekStart)
	}); err != nil {
		return err
	}

	week := WeekContaining(now, cfg.Location, cfg.Weekday)
	for _, repo := range cfg.Repos {
		repoLog := logger.With(zap.String("repo", repo.Name))
		issues, err := client.SearchIssues(ctx, OpenQuery(repo.Name, repo.Query))
		if err != nil {
			return err
		}
		if err := store.Within(ctx, func(tx *Tx) error {
			repoID, err := tx.UpsertRepo(ctx, repo.Name, repo.Query)
			if err != nil {
				return err
			}
			if err := tx.UpsertIssues(ctx, repoID, issues); err != nil {
				return err
			}
			if err := tx.ReplaceSnapshotWithSeverity(ctx, repoID, week.Key, issues, repo.SeverityLabels); err != nil {
				return err
			}
			existing, ok, err := tx.GetWeekStats(ctx, repoID, week.Key)
			if err != nil {
				return err
			}
			stats := WeekStats{WeekStart: week.Key, OpenCount: intPtr(len(issues)), SeverityRecorded: true}
			if ok {
				stats.NewCount = existing.NewCount
				stats.FixedCount = existing.FixedCount
				stats.ScannedAt = existing.ScannedAt
			}
			if err := tx.PutWeekStats(ctx, repoID, stats); err != nil {
				return err
			}
			if _, initialized, err := tx.InitializedAt(ctx, repoID); err != nil || initialized {
				return err
			}
			return tx.MarkInitialized(ctx, repoID, now)
		}); err != nil {
			return err
		}
		repoLog.Info("initialized repo", zap.Int("open_count", len(issues)))
	}
	return nil
}

// Sync records issues created and closed for each week from init through now.
func Sync(ctx context.Context, cfg Config, client SearchClient, store *SQLiteStore, now time.Time, rebuild bool, logger *zap.Logger) error {
	if logger == nil {
		logger = zap.NewNop()
	}
	if err := rejectCalendarChange(ctx, cfg, store); err != nil {
		return err
	}
	ready, err := initializedRepos(ctx, cfg, store)
	if err != nil {
		return err
	}
	current := WeekContaining(now, cfg.Location, cfg.Weekday)
	for _, repo := range ready {
		repoLog := logger.With(zap.String("repo", repo.cfg.Name))
		first := WeekContaining(repo.initializedAt, cfg.Location, cfg.Weekday)
		for _, week := range WeeksFrom(first, current) {
			if err := syncWeek(ctx, store, client, repo, week, week.Key == current.Key, rebuild, now, repoLog); err != nil {
				return err
			}
		}
	}
	return nil
}

type readyRepo struct {
	cfg           RepoConfig
	id            int64
	initializedAt time.Time
}

func initializedRepos(ctx context.Context, cfg Config, store *SQLiteStore) ([]readyRepo, error) {
	var ready []readyRepo
	var missing []string
	err := store.Within(ctx, func(tx *Tx) error {
		for _, repo := range cfg.Repos {
			id, ok, err := tx.RepoID(ctx, repo.Name)
			if err != nil {
				return err
			}
			var initializedAt time.Time
			var initialized bool
			if ok {
				initializedAt, initialized, err = tx.InitializedAt(ctx, id)
				if err != nil {
					return err
				}
			}
			if !initialized {
				missing = append(missing, repo.Name)
				continue
			}
			ready = append(ready, readyRepo{cfg: repo, id: id, initializedAt: initializedAt})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("repos are not initialized: %s", strings.Join(missing, ", "))
	}
	return ready, nil
}

func syncWeek(ctx context.Context, store *SQLiteStore, client SearchClient, repo readyRepo, week Week, current, rebuild bool, now time.Time, logger *zap.Logger) error {
	if !current && !rebuild {
		var scanned bool
		if err := store.Within(ctx, func(tx *Tx) error {
			var err error
			scanned, err = tx.WeekScanned(ctx, repo.id, week.Key)
			return err
		}); err != nil {
			return err
		}
		if scanned {
			return nil
		}
	}

	started := time.Now()
	created, err := client.SearchIssues(ctx, CreatedQuery(repo.cfg.Name, repo.cfg.Query, week))
	if err != nil {
		return err
	}
	closed, err := client.SearchIssues(ctx, ClosedQuery(repo.cfg.Name, repo.cfg.Query, week))
	if err != nil {
		return err
	}
	newIssues := filterByTime(created, week, func(issue Issue) (time.Time, bool) {
		return issue.CreatedAt, true
	})
	fixedIssues := filterByTime(closed, week, func(issue Issue) (time.Time, bool) {
		if issue.ClosedAt == nil {
			return time.Time{}, false
		}
		return *issue.ClosedAt, true
	})
	var openIssues []Issue
	if current {
		openIssues, err = client.SearchIssues(ctx, OpenQuery(repo.cfg.Name, repo.cfg.Query))
		if err != nil {
			return err
		}
	}

	events := make([]WeekEvent, 0, len(newIssues)+len(fixedIssues))
	for _, issue := range newIssues {
		events = append(events, WeekEvent{Number: issue.Number, Kind: "new"})
	}
	for _, issue := range fixedIssues {
		events = append(events, WeekEvent{Number: issue.Number, Kind: "fixed"})
	}
	if err := store.Within(ctx, func(tx *Tx) error {
		if _, err := tx.UpsertRepo(ctx, repo.cfg.Name, repo.cfg.Query); err != nil {
			return err
		}
		if err := tx.UpsertIssues(ctx, repo.id, append(append(newIssues, fixedIssues...), openIssues...)); err != nil {
			return err
		}
		if err := tx.ReplaceWeekEvents(ctx, repo.id, week.Key, events); err != nil {
			return err
		}
		stats := WeekStats{WeekStart: week.Key, NewCount: len(newIssues), FixedCount: len(fixedIssues), ScannedAt: &now}
		if current {
			// The open snapshot is replaced only for the week that is still in
			// progress. A past week's open set was not observed at the time.
			if err := tx.ReplaceSnapshotWithSeverity(ctx, repo.id, week.Key, openIssues, repo.cfg.SeverityLabels); err != nil {
				return err
			}
			stats.OpenCount = intPtr(len(openIssues))
			stats.SeverityRecorded = true
		} else if existing, ok, err := tx.GetWeekStats(ctx, repo.id, week.Key); err != nil {
			return err
		} else if ok {
			// Rebuilding past events must not erase the marker for a snapshot observed earlier.
			stats.OpenCount = existing.OpenCount
			stats.SeverityRecorded = existing.SeverityRecorded
		}
		return tx.PutWeekStats(ctx, repo.id, stats)
	}); err != nil {
		return err
	}
	fields := []zap.Field{
		zap.String("week_start", week.Key),
		zap.Int("new_count", len(newIssues)),
		zap.Int("fixed_count", len(fixedIssues)),
		zap.Duration("elapsed", time.Since(started)),
	}
	if current {
		fields = append(fields, zap.Int("open_count", len(openIssues)))
	}
	logger.Info("scanned week", fields...)
	return nil
}

func rejectCalendarChange(ctx context.Context, cfg Config, store *SQLiteStore) error {
	var timezone, weekStart string
	var ok bool
	if err := store.Within(ctx, func(tx *Tx) error {
		var err error
		timezone, weekStart, ok, err = tx.Settings(ctx)
		return err
	}); err != nil {
		return err
	}
	if !ok {
		return nil
	}
	if timezone != cfg.Timezone || weekStart != cfg.WeekStart {
		return fmt.Errorf("stored timezone %s week_start %s differs from config timezone %s week_start %s", timezone, weekStart, cfg.Timezone, cfg.WeekStart)
	}
	return nil
}

func filterByTime(issues []Issue, week Week, stamp func(Issue) (time.Time, bool)) []Issue {
	var out []Issue
	seen := map[int]struct{}{}
	for _, issue := range issues {
		at, ok := stamp(issue)
		if !ok || at.Before(week.Start) || !at.Before(week.End) {
			continue
		}
		if _, ok := seen[issue.Number]; ok {
			continue
		}
		seen[issue.Number] = struct{}{}
		out = append(out, issue)
	}
	return out
}

func intPtr(value int) *int {
	return &value
}
