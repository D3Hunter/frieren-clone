package issuestats

import (
	"fmt"
	"strings"
	"time"
)

// StoredEvent is one new or fixed row joined to its week.
type StoredEvent struct {
	WeekStart string
	Number    int
	Kind      string
}

// StoredSnapshot is one open-issue number recorded for a week.
type StoredSnapshot struct {
	WeekStart string
	Number    int
}

// StoredRows is the database contents Summarize reads. Map keys are repo names.
type StoredRows struct {
	Issues      map[string][]Issue
	Events      map[string][]StoredEvent
	Snapshots   map[string][]StoredSnapshot
	Stats       map[string][]WeekStats
	Initialized map[string]time.Time
}

// RepoStatus is one configured repo and whether init has run for it.
type RepoStatus struct {
	Name        string `json:"name"`
	Initialized bool   `json:"initialized"`
}

// SeverityOpen is the unfiltered open count for one severity name.
type SeverityOpen struct {
	Severity string `json:"severity"`
	Open     *int   `json:"open"`
}

// ComponentSummary is one component row for the current week.
type ComponentSummary struct {
	Component       string         `json:"component"`
	Open            *int           `json:"open"`
	New             int            `json:"new"`
	Fixed           int            `json:"fixed"`
	NewBySeverity   map[string]int `json:"new_by_severity"`
	FixedBySeverity map[string]int `json:"fixed_by_severity"`
}

// WeekSummary is one stacked week of new and fixed counts by component.
type WeekSummary struct {
	WeekStart        string         `json:"week_start"`
	NewByComponent   map[string]int `json:"new_by_component"`
	FixedByComponent map[string]int `json:"fixed_by_component"`
}

// Summary is the JSON body served when at least one selected repo is initialized.
type Summary struct {
	Initialized      bool               `json:"initialized"`
	Repo             string             `json:"repo"`
	Severity         string             `json:"severity"`
	WeekStart        string             `json:"week_start"`
	ReposNeedingInit []string           `json:"repos_needing_init"`
	Repos            []RepoStatus       `json:"repos"`
	ExistingOpen     *int               `json:"existing_open"`
	NewThisWeek      int                `json:"new_this_week"`
	FixedThisWeek    int                `json:"fixed_this_week"`
	SeverityOpen     []SeverityOpen     `json:"severity_open"`
	Components       []ComponentSummary `json:"components"`
	Weeks            []WeekSummary      `json:"weeks"`
}

// UninitializedBody is the JSON body when the selection has no initialized repo.
type UninitializedBody struct {
	Initialized      bool         `json:"initialized"`
	Repo             string       `json:"repo"`
	ReposNeedingInit []string     `json:"repos_needing_init"`
	Repos            []RepoStatus `json:"repos"`
}

type selection struct {
	repoName      string
	severity      string
	initialized   []RepoConfig
	needing       []string
	repos         []RepoStatus
	uninitialized bool
	severities    []string
	components    []string
}

// Summarize builds the page numbers from stored rows and the current config.
func Summarize(cfg Config, repoFilter, severityFilter string, now time.Time, rows StoredRows) (Summary, error) {
	selected, err := prepareSelection(cfg, repoFilter, severityFilter, rows)
	if err != nil {
		return Summary{}, err
	}
	if selected.uninitialized {
		return Summary{
			Repo:             selected.repoName,
			ReposNeedingInit: selected.needing,
			Repos:            selected.repos,
		}, nil
	}

	current := WeekContaining(now, cfg.Location, cfg.Weekday)
	issuesByRepo := indexIssues(rows.Issues)
	snapshots := map[string][]Issue{}
	openKnown := true
	for _, repo := range selected.initialized {
		found, known, err := snapshotIssues(repo, current.Key, rows, issuesByRepo[repo.Name])
		if err != nil {
			return Summary{}, err
		}
		if !known {
			openKnown = false
		}
		snapshots[repo.Name] = found
	}

	summary := Summary{
		Initialized:      true,
		Repo:             selected.repoName,
		Severity:         selected.severity,
		WeekStart:        current.Key,
		ReposNeedingInit: selected.needing,
		Repos:            selected.repos,
		SeverityOpen:     make([]SeverityOpen, 0, len(selected.severities)),
		Components:       make([]ComponentSummary, 0, len(selected.components)),
		Weeks:            []WeekSummary{},
	}

	severityCounts := map[string]int{}
	componentOpen := map[string]int{}
	if openKnown {
		total := 0
		for _, repo := range selected.initialized {
			for _, issue := range snapshots[repo.Name] {
				severity := canonical(Severity(issue.Labels, repo.SeverityLabels), selected.severities)
				severityCounts[severity]++
				if severityMatches(severity, selected.severity) {
					total++
					for _, component := range componentNames(issue, repo, selected.components) {
						componentOpen[component]++
					}
				}
			}
		}
		summary.ExistingOpen = &total
	}
	for _, name := range selected.severities {
		item := SeverityOpen{Severity: name}
		if openKnown {
			value := severityCounts[name]
			item.Open = &value
		}
		summary.SeverityOpen = append(summary.SeverityOpen, item)
	}

	componentRows := map[string]*ComponentSummary{}
	for _, name := range selected.components {
		row := &ComponentSummary{
			Component:       name,
			NewBySeverity:   zeroCounts(selected.severities),
			FixedBySeverity: zeroCounts(selected.severities),
		}
		if openKnown {
			value := componentOpen[name]
			row.Open = &value
		}
		componentRows[name] = row
		summary.Components = append(summary.Components, *row)
	}

	first := initWeek(selected.initialized[0], rows, cfg)
	for _, repo := range selected.initialized[1:] {
		week := initWeek(repo, rows, cfg)
		if week.Start.Before(first.Start) {
			first = week
		}
	}
	for _, week := range WeeksFrom(first, current) {
		newBy := zeroCounts(selected.components)
		fixedBy := zeroCounts(selected.components)
		for _, repo := range selected.initialized {
			// Events stored for a week before this repo was initialized are not
			// part of its trend, even when another selected repo makes that week visible.
			if week.Start.Before(initWeek(repo, rows, cfg).Start) {
				continue
			}
			if err := addWeekEvents(week, current, repo, rows.Events[repo.Name], issuesByRepo[repo.Name], selected, newBy, fixedBy, componentRows, &summary); err != nil {
				return Summary{}, err
			}
		}
		summary.Weeks = append(summary.Weeks, WeekSummary{
			WeekStart:        week.Key,
			NewByComponent:   newBy,
			FixedByComponent: fixedBy,
		})
	}
	for i := range summary.Components {
		row := componentRows[summary.Components[i].Component]
		summary.Components[i].New = row.New
		summary.Components[i].Fixed = row.Fixed
		summary.Components[i].NewBySeverity = row.NewBySeverity
		summary.Components[i].FixedBySeverity = row.FixedBySeverity
		summary.Components[i].Open = row.Open
	}
	return summary, nil
}

func addWeekEvents(week, current Week, repo RepoConfig, events []StoredEvent, issues map[int]Issue, selected selection, newBy, fixedBy map[string]int, rows map[string]*ComponentSummary, summary *Summary) error {
	seenNew := map[int]struct{}{}
	seenFixed := map[int]struct{}{}
	for _, event := range events {
		if event.WeekStart != week.Key {
			continue
		}
		issue, ok := issues[event.Number]
		if !ok {
			return fmt.Errorf("repo %s week %s %s issue %d has no issue row", repo.Name, week.Key, event.Kind, event.Number)
		}
		severity := canonical(Severity(issue.Labels, repo.SeverityLabels), selected.severities)
		if !severityMatches(severity, selected.severity) {
			continue
		}
		names := componentNames(issue, repo, selected.components)
		switch event.Kind {
		case "new":
			if _, ok := seenNew[event.Number]; ok {
				continue
			}
			seenNew[event.Number] = struct{}{}
			for _, name := range names {
				newBy[name]++
			}
			if week.Key != current.Key {
				continue
			}
			summary.NewThisWeek++
			for _, name := range names {
				rows[name].New++
				rows[name].NewBySeverity[severity]++
			}
		case "fixed":
			if _, ok := seenFixed[event.Number]; ok {
				continue
			}
			seenFixed[event.Number] = struct{}{}
			for _, name := range names {
				fixedBy[name]++
			}
			if week.Key != current.Key {
				continue
			}
			summary.FixedThisWeek++
			for _, name := range names {
				rows[name].Fixed++
				rows[name].FixedBySeverity[severity]++
			}
		}
	}
	return nil
}

func prepareSelection(cfg Config, repoFilter, severityFilter string, rows StoredRows) (selection, error) {
	repoFilter = strings.TrimSpace(repoFilter)
	severityFilter = strings.TrimSpace(severityFilter)
	chosen, repoName, err := chooseRepos(cfg, repoFilter)
	if err != nil {
		return selection{}, err
	}
	out := selection{
		repoName: repoName,
		needing:  []string{},
		repos:    make([]RepoStatus, 0, len(cfg.Repos)),
	}
	for _, repo := range cfg.Repos {
		_, ok := rows.Initialized[repo.Name]
		out.repos = append(out.repos, RepoStatus{Name: repo.Name, Initialized: ok})
	}
	for _, repo := range chosen {
		if _, ok := rows.Initialized[repo.Name]; ok {
			out.initialized = append(out.initialized, repo)
			continue
		}
		out.needing = append(out.needing, repo.Name)
	}
	out.severities = labelUnion(out.initialized, func(repo RepoConfig) []string { return repo.SeverityLabels })
	out.components = labelUnion(out.initialized, func(repo RepoConfig) []string { return repo.ComponentLabels })
	severity, err := canonicalSeverity(severityFilter, out.severities)
	if err != nil {
		return selection{}, err
	}
	out.severity = severity
	out.uninitialized = len(out.initialized) == 0
	return out, nil
}

func chooseRepos(cfg Config, filter string) ([]RepoConfig, string, error) {
	if filter == "" || strings.EqualFold(filter, "all") {
		return cfg.Repos, "all", nil
	}
	for _, repo := range cfg.Repos {
		if repo.Name == filter {
			return []RepoConfig{repo}, repo.Name, nil
		}
	}
	return nil, "", fmt.Errorf("unknown repo %q", filter)
}

func canonicalSeverity(filter string, names []string) (string, error) {
	if filter == "" || strings.EqualFold(filter, "all") {
		return "all", nil
	}
	for _, name := range names {
		if strings.EqualFold(name, filter) {
			return name, nil
		}
	}
	return "", fmt.Errorf("unknown severity %q", filter)
}

func labelUnion(repos []RepoConfig, labels func(RepoConfig) []string) []string {
	var flat []string
	for _, repo := range repos {
		flat = append(flat, labels(repo)...)
	}
	return withOtherLast(flat)
}

func withOtherLast(labels []string) []string {
	var out []string
	var other string
	seen := map[string]struct{}{}
	for _, label := range labels {
		key := strings.ToLower(label)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		if key == "other" {
			other = label
			continue
		}
		out = append(out, label)
	}
	if other == "" {
		other = "other"
	}
	return append(out, other)
}

func snapshotIssues(repo RepoConfig, week string, rows StoredRows, issues map[int]Issue) ([]Issue, bool, error) {
	var numbers []int
	for _, snap := range rows.Snapshots[repo.Name] {
		if snap.WeekStart == week {
			numbers = append(numbers, snap.Number)
		}
	}
	found := make([]Issue, 0, len(numbers))
	for _, number := range numbers {
		issue, ok := issues[number]
		if !ok {
			return nil, false, fmt.Errorf("repo %s snapshot %s issue %d has no issue row", repo.Name, week, number)
		}
		found = append(found, issue)
	}
	stats, ok := findStats(rows.Stats[repo.Name], week)
	if !ok || stats.OpenCount == nil {
		return found, false, nil
	}
	return found, true, nil
}

func findStats(stats []WeekStats, week string) (WeekStats, bool) {
	for _, item := range stats {
		if item.WeekStart == week {
			return item, true
		}
	}
	return WeekStats{}, false
}

func indexIssues(issues map[string][]Issue) map[string]map[int]Issue {
	out := map[string]map[int]Issue{}
	for repo, list := range issues {
		out[repo] = map[int]Issue{}
		for _, issue := range list {
			out[repo][issue.Number] = issue
		}
	}
	return out
}

func initWeek(repo RepoConfig, rows StoredRows, cfg Config) Week {
	return WeekContaining(rows.Initialized[repo.Name], cfg.Location, cfg.Weekday)
}

func componentNames(issue Issue, repo RepoConfig, display []string) []string {
	raw := Components(issue.Labels, repo.ComponentLabels)
	out := make([]string, len(raw))
	for i, name := range raw {
		out[i] = canonical(name, display)
	}
	return out
}

func canonical(name string, names []string) string {
	for _, item := range names {
		if strings.EqualFold(item, name) {
			return item
		}
	}
	return name
}

func severityMatches(got, filter string) bool {
	return filter == "all" || strings.EqualFold(got, filter)
}

func zeroCounts(names []string) map[string]int {
	out := make(map[string]int, len(names))
	for _, name := range names {
		out[name] = 0
	}
	return out
}
