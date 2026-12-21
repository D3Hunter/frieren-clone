package issuestats

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"go.uber.org/zap"
)

// Init stores the current open snapshot and backfills four calendar months of
// weekly movement. It records the calendar settings before any repo row.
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
	localNow := now.In(cfg.Location)
	// Include the current calendar month and the three preceding months. The
	// first weekly bucket can begin in the previous month.
	monthStart := time.Date(localNow.Year(), localNow.Month(), 1, 0, 0, 0, 0, cfg.Location).AddDate(0, -3, 0)
	first := WeekContaining(monthStart, cfg.Location, cfg.Weekday)
	for _, repo := range cfg.Repos {
		repoLog := logger.With(zap.String("repo", repo.Name))
		issues, err := client.SearchIssues(ctx, OpenQuery(repo.Name, repo.Query))
		if err != nil {
			return err
		}
		linked, err := linkedPRNumbers(ctx, client, repo)
		if err != nil {
			return err
		}
		if err := enrichCurrentOwnership(ctx, client, repo.Name, issues, nil, nil, linked); err != nil {
			return err
		}
		var repoID int64
		var alreadyInitialized bool
		if err := store.Within(ctx, func(tx *Tx) error {
			var err error
			repoID, err = tx.UpsertRepo(ctx, repo.Name, repo.Query)
			if err != nil {
				return err
			}
			if err := tx.UpsertIssues(ctx, repoID, issues); err != nil {
				return err
			}
			if err := tx.ReplaceSnapshotWithLinkedPR(ctx, repoID, week.Key, issues, repo.SeverityLabels, linked); err != nil {
				return err
			}
			existing, ok, err := tx.GetWeekStats(ctx, repoID, week.Key)
			if err != nil {
				return err
			}
			stats := WeekStats{WeekStart: week.Key, OpenCount: intPtr(len(issues)), SeverityRecorded: true, LinkedPRRecorded: true, OwnershipRecorded: true}
			if ok {
				stats.NewCount = existing.NewCount
				stats.FixedCount = existing.FixedCount
				stats.ScannedAt = existing.ScannedAt
			}
			if err := tx.PutWeekStats(ctx, repoID, stats); err != nil {
				return err
			}
			_, alreadyInitialized, err = tx.InitializedAt(ctx, repoID)
			return err
		}); err != nil {
			return err
		}
		// Reuse sync's timestamp filtering so a closed issue is counted in its
		// actual close week, including issues created before this history window.
		ready := readyRepo{cfg: repo, id: repoID, initializedAt: now}
		for _, historyWeek := range WeeksFrom(first, week) {
			if historyWeek.Key == week.Key && alreadyInitialized {
				var scanned bool
				if err := store.Within(ctx, func(tx *Tx) error {
					var err error
					scanned, err = tx.WeekScanned(ctx, repoID, week.Key)
					return err
				}); err != nil {
					return err
				}
				if scanned {
					continue
				}
			}
			if err := syncWeek(ctx, store, client, ready, historyWeek, historyWeek.Key == week.Key, false, now, repoLog); err != nil {
				return err
			}
		}
		// A snapshot alone cannot resume a failed first history week. Only
		// switch to incremental sync once the whole backfill is present.
		if !alreadyInitialized {
			if err := store.Within(ctx, func(tx *Tx) error {
				return tx.MarkInitialized(ctx, repoID, now)
			}); err != nil {
				return err
			}
		}
		repoLog.Info("initialized repo", zap.Int("open_count", len(issues)))
	}
	return nil
}

// Sync records issues created and closed from the earliest saved week through now.
func Sync(ctx context.Context, cfg Config, client SearchClient, store *SQLiteStore, now time.Time, rebuild bool, logger *zap.Logger) error {
	if logger == nil {
		logger = zap.NewNop()
	}
	if err := rejectCalendarChange(ctx, cfg, store); err != nil {
		return err
	}
	ready, missing, err := repoStates(ctx, cfg, store)
	if err != nil {
		return err
	}
	if len(missing) > 0 {
		var names []string
		for _, repo := range missing {
			names = append(names, repo.Name)
		}
		return fmt.Errorf("repos are not initialized: %s", strings.Join(names, ", "))
	}
	for _, repo := range ready {
		if err := syncRepo(ctx, cfg, client, store, repo, now, rebuild, logger); err != nil {
			return err
		}
	}
	return nil
}

// refresh performs one server pass. A failure in one repository must not
// block other repositories, including those still waiting for their first scan.
func refresh(ctx context.Context, cfg Config, client SearchClient, store *SQLiteStore, now time.Time, logger *zap.Logger) error {
	ready, missing, err := repoStates(ctx, cfg, store)
	if err != nil {
		return err
	}
	var failures []error
	for _, repo := range ready {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := syncRepo(ctx, cfg, client, store, repo, now, false, logger); err != nil {
			failures = append(failures, fmt.Errorf("sync %s: %w", repo.cfg.Name, err))
		}
	}
	for _, repo := range missing {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		one := cfg
		one.Repos = []RepoConfig{repo}
		if err := Init(ctx, one, client, store, now, logger); err != nil {
			failures = append(failures, fmt.Errorf("init %s: %w", repo.Name, err))
		}
	}
	return errors.Join(failures...)
}

func syncRepo(ctx context.Context, cfg Config, client SearchClient, store *SQLiteStore, repo readyRepo, now time.Time, rebuild bool, logger *zap.Logger) error {
	// Init also scans the current week. Only incremental scans enable alerts.
	repo.webhook = larkWebhook{url: cfg.LarkWebhookURL, secret: cfg.LarkWebhookSecret}
	current := WeekContaining(now, cfg.Location, cfg.Weekday)
	repoLog := logger.With(zap.String("repo", repo.cfg.Name))
	first := WeekContaining(repo.initializedAt, cfg.Location, cfg.Weekday)
	if repo.firstStatsWeek != "" && repo.firstStatsWeek < first.Key {
		start, err := time.ParseInLocation("2006-01-02", repo.firstStatsWeek, cfg.Location)
		if err != nil {
			return fmt.Errorf("parse first stats week %q: %w", repo.firstStatsWeek, err)
		}
		first = WeekContaining(start, cfg.Location, cfg.Weekday)
	}
	for _, week := range WeeksFrom(first, current) {
		if err := syncWeek(ctx, store, client, repo, week, week.Key == current.Key, rebuild, now, repoLog); err != nil {
			return err
		}
	}
	return nil
}

type readyRepo struct {
	cfg            RepoConfig
	webhook        larkWebhook
	id             int64
	initializedAt  time.Time
	firstStatsWeek string
}

func repoStates(ctx context.Context, cfg Config, store *SQLiteStore) ([]readyRepo, []RepoConfig, error) {
	var ready []readyRepo
	var missing []RepoConfig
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
				missing = append(missing, repo)
				continue
			}
			firstStatsWeek, err := tx.FirstStatsWeek(ctx, id)
			if err != nil {
				return err
			}
			ready = append(ready, readyRepo{cfg: repo, id: id, initializedAt: initializedAt, firstStatsWeek: firstStatsWeek})
		}
		return nil
	})
	return ready, missing, err
}

func syncWeek(ctx context.Context, store *SQLiteStore, client SearchClient, repo readyRepo, week Week, current, rebuild bool, now time.Time, logger *zap.Logger) error {
	if !current && !rebuild {
		var complete bool
		if err := store.Within(ctx, func(tx *Tx) error {
			stats, ok, err := tx.GetWeekStats(ctx, repo.id, week.Key)
			if err != nil {
				return err
			}
			// A scan made while the week was in progress can miss later events.
			// Revisit it once the week has ended before treating it as complete.
			complete = ok && stats.ScannedAt != nil && !stats.ScannedAt.Before(week.End)
			return nil
		}); err != nil {
			return err
		}
		if complete {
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
	var linked map[int]struct{}
	if current {
		openIssues, err = client.SearchIssues(ctx, OpenQuery(repo.cfg.Name, repo.cfg.Query))
		if err != nil {
			return err
		}
		linked, err = linkedPRNumbers(ctx, client, repo.cfg)
		if err != nil {
			return err
		}
		if err := enrichCurrentOwnership(ctx, client, repo.cfg.Name, openIssues, newIssues, fixedIssues, linked); err != nil {
			return err
		}
	} else {
		// Past-week REST results describe today's ownership. Preserve owners
		// observed by a current snapshot, even if this week's GraphQL later fails.
		for i := range newIssues {
			newIssues[i].Assignees, newIssues[i].PRAuthor = nil, nil
		}
		for i := range fixedIssues {
			fixedIssues[i].Assignees, fixedIssues[i].PRAuthor = nil, nil
		}
	}

	events := make([]WeekEvent, 0, len(newIssues)+len(fixedIssues))
	for _, issue := range newIssues {
		events = append(events, WeekEvent{Number: issue.Number, Kind: "new", Labels: append([]string{}, issue.Labels...)})
	}
	for _, issue := range fixedIssues {
		events = append(events, WeekEvent{Number: issue.Number, Kind: "fixed", Labels: append([]string{}, issue.Labels...)})
	}
	var alerts []Issue
	if err := store.Within(ctx, func(tx *Tx) error {
		if _, err := tx.UpsertRepo(ctx, repo.cfg.Name, repo.cfg.Query); err != nil {
			return err
		}
		if err := tx.UpsertIssues(ctx, repo.id, append(append(newIssues, fixedIssues...), openIssues...)); err != nil {
			return err
		}
		if !current {
			prior, err := tx.WeekEvents(ctx, repo.id, week.Key)
			if err != nil {
				return err
			}
			type eventKey struct {
				number int
				kind   string
			}
			byKey := make(map[eventKey][]string, len(prior))
			for _, event := range prior {
				byKey[eventKey{event.Number, event.Kind}] = event.Labels
			}
			for i := range events {
				// GitHub returns today's labels when a past week is rebuilt. Keep
				// the first observed labels for events already in that week.
				if saved := byKey[eventKey{events[i].Number, events[i].Kind}]; saved != nil {
					events[i].Labels = saved
				}
			}
		}
		if err := tx.ReplaceWeekEvents(ctx, repo.id, week.Key, events); err != nil {
			return err
		}
		stats := WeekStats{WeekStart: week.Key, NewCount: len(newIssues), FixedCount: len(fixedIssues), ScannedAt: &now}
		if current {
			var err error
			alerts, err = tx.stageCriticalAlerts(ctx, repo, openIssues)
			if err != nil {
				return fmt.Errorf("stage critical issue alerts: %w", err)
			}
			// The open snapshot is replaced only for the week that is still in
			// progress. A past week's open set was not observed at the time.
			if err := tx.ReplaceSnapshotWithLinkedPR(ctx, repo.id, week.Key, openIssues, repo.cfg.SeverityLabels, linked); err != nil {
				return err
			}
			stats.OpenCount = intPtr(len(openIssues))
			stats.SeverityRecorded = true
			stats.LinkedPRRecorded = true
			stats.OwnershipRecorded = true
		} else if existing, ok, err := tx.GetWeekStats(ctx, repo.id, week.Key); err != nil {
			return err
		} else if ok {
			// Rebuilding past events must not erase the marker for a snapshot observed earlier.
			stats.OpenCount = existing.OpenCount
			stats.SeverityRecorded = existing.SeverityRecorded
			stats.LinkedPRRecorded = existing.LinkedPRRecorded
			stats.OwnershipRecorded = existing.OwnershipRecorded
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
	if len(alerts) > 0 {
		store.deliverCriticalAlerts(ctx, repo, alerts, logger)
	}
	return nil
}

// enrichCurrentOwnership resolves current REST assignees and linked PR authors
// before any current-week issue or snapshot rows are written.
func enrichCurrentOwnership(ctx context.Context, client SearchClient, repo string, openIssues, newIssues, fixedIssues []Issue, linked map[int]struct{}) error {
	canonical := make(map[int]*Issue, len(openIssues)+len(newIssues)+len(fixedIssues))
	open := make(map[int]struct{}, len(openIssues))
	for i := range openIssues {
		if openIssues[i].Assignees == nil {
			return fmt.Errorf("issue %d has unknown assignees", openIssues[i].Number)
		}
		open[openIssues[i].Number] = struct{}{}
	}
	for i := range newIssues {
		if newIssues[i].Assignees == nil {
			// The fresh open result supersedes an event copy of the same issue.
			if _, isOpen := open[newIssues[i].Number]; !isOpen {
				return fmt.Errorf("issue %d has unknown assignees", newIssues[i].Number)
			}
		}
		canonical[newIssues[i].Number] = &newIssues[i]
	}
	for i := range fixedIssues {
		if fixedIssues[i].Assignees == nil {
			// The fresh open result supersedes an event copy of the same issue.
			if _, isOpen := open[fixedIssues[i].Number]; !isOpen {
				return fmt.Errorf("issue %d has unknown assignees", fixedIssues[i].Number)
			}
		}
		canonical[fixedIssues[i].Number] = &fixedIssues[i]
	}
	for i := range openIssues {
		// The open search is freshest and is upserted after event copies.
		canonical[openIssues[i].Number] = &openIssues[i]
	}
	var numbers []int
	for number, issue := range canonical {
		issue.PRAuthor = []GitHubUser{}
		if _, isOpen := open[number]; isOpen {
			// The linked search bounds GraphQL work for the full open snapshot.
			if _, isLinked := linked[number]; !isLinked {
				continue
			}
		}
		numbers = append(numbers, number)
	}
	sort.Ints(numbers)
	if len(numbers) == 0 {
		return nil
	}
	authors, err := client.LinkedPRAuthor(ctx, repo, numbers)
	if err != nil {
		return err
	}
	for _, number := range numbers {
		if users := authors[number]; users != nil {
			canonical[number].PRAuthor = users
		}
	}
	return nil
}

func linkedPRNumbers(ctx context.Context, client SearchClient, repo RepoConfig) (map[int]struct{}, error) {
	issues, err := client.SearchIssues(ctx, LinkedPRQuery(repo.Name, repo.Query))
	if err != nil {
		return nil, err
	}
	linked := make(map[int]struct{}, len(issues))
	for _, issue := range issues {
		linked[issue.Number] = struct{}{}
	}
	return linked, nil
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
