package issuestats

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// StoredEvent is one new or fixed row joined to its week.
type StoredEvent struct {
	WeekStart string
	Number    int
	Kind      string
	Labels    []string
}

// StoredSnapshot is one open-issue number recorded for a week.
type StoredSnapshot struct {
	WeekStart string
	Number    int
	Severity  *string
	LinkedPR  *bool
}

// StoredRows is the database contents Summarize reads. Map keys are repo names.
type StoredRows struct {
	Issues      map[string][]Issue
	Events      map[string][]StoredEvent
	Snapshots   map[string][]StoredSnapshot
	Stats       map[string][]WeekStats
	Initialized map[string]time.Time
}

// RepoStatus is one configured repo and its latest successful data scan.
type RepoStatus struct {
	Name          string     `json:"name"`
	Initialized   bool       `json:"initialized"`
	InitializedAt *time.Time `json:"initialized_at,omitempty"`
	LastSyncAt    *time.Time `json:"last_sync_at,omitempty"`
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
	LinkedPROpen    *int           `json:"linked_pr_open"`
	New             int            `json:"new"`
	Fixed           int            `json:"fixed"`
	OpenBySeverity  map[string]int `json:"open_by_severity"`
	NewBySeverity   map[string]int `json:"new_by_severity"`
	FixedBySeverity map[string]int `json:"fixed_by_severity"`
}

// ListedIssue is one issue in the page list. Open, New, and Fixed say which
// current-week counts include it. Components use the same names as the
// component table.
type ListedIssue struct {
	Repo       string       `json:"repo"`
	Number     int          `json:"number"`
	Title      string       `json:"title"`
	URL        string       `json:"url"`
	Severity   string       `json:"severity"`
	Components []string     `json:"components"`
	Assignees  []GitHubUser `json:"assignees"`
	PRAuthors  []GitHubUser `json:"pr_authors"`
	Open       bool         `json:"open"`
	New        bool         `json:"new"`
	Fixed      bool         `json:"fixed"`
}

// OwnerCount is one person's count of selected open issues.
type OwnerCount struct {
	Login     string `json:"login"`
	AvatarURL string `json:"avatar_url"`
	Count     int    `json:"count"`
}

// OwnershipSummary divides selected open issues by chosen ownership source and ranks people.
type OwnershipSummary struct {
	GitHubAssigned   int          `json:"github_assigned"`
	PRAuthorFallback int          `json:"pr_author_fallback"`
	NoOwner          int          `json:"no_owner"`
	TopOwners        []OwnerCount `json:"top_owners"`
}

// WeekSummary is one stacked week of new and fixed counts by component.
type WeekSummary struct {
	WeekStart               string         `json:"week_start"`
	NewTotal                int            `json:"new_total"`
	FixedTotal              int            `json:"fixed_total"`
	NewByComponent          map[string]int `json:"new_by_component"`
	FixedByComponent        map[string]int `json:"fixed_by_component"`
	NewByPrimaryComponent   map[string]int `json:"new_by_primary_component"`
	FixedByPrimaryComponent map[string]int `json:"fixed_by_primary_component"`
}

// SeverityWeek is one week's open-issue severity distribution. Estimated weeks
// use issue timestamps and current labels; nil counts mean unavailable data.
type SeverityWeek struct {
	WeekStart       string         `json:"week_start"`
	OpenBySeverity  map[string]int `json:"open_by_severity"`
	WithoutSeverity *int           `json:"without_severity"`
	Estimated       bool           `json:"estimated"`
}

// Summary is the JSON body served when at least one selected repo is initialized.
type Summary struct {
	TokenRequired      bool               `json:"github_token_required,omitempty"`
	Initialized        bool               `json:"initialized"`
	Repo               string             `json:"repo"`
	Severity           string             `json:"severity"`
	SelectedSeverities []string           `json:"selected_severities"`
	WeekStart          string             `json:"week_start"`
	ReposNeedingInit   []string           `json:"repos_needing_init"`
	Repos              []RepoStatus       `json:"repos"`
	ExistingOpen       *int               `json:"existing_open"`
	Ownership          *OwnershipSummary  `json:"ownership"`
	NewThisWeek        int                `json:"new_this_week"`
	FixedThisWeek      int                `json:"fixed_this_week"`
	NewBySeverity      map[string]int     `json:"new_by_severity"`
	FixedBySeverity    map[string]int     `json:"fixed_by_severity"`
	SeverityOpen       []SeverityOpen     `json:"severity_open"`
	Components         []ComponentSummary `json:"components"`
	Weeks              []WeekSummary      `json:"weeks"`
	SeverityWeeks      []SeverityWeek     `json:"severity_weeks"`
	Issues             []ListedIssue      `json:"issues"`
}

// UninitializedBody is the JSON body when the selection has no initialized repo.
type UninitializedBody struct {
	TokenRequired    bool         `json:"github_token_required,omitempty"`
	Initialized      bool         `json:"initialized"`
	Repo             string       `json:"repo"`
	ReposNeedingInit []string     `json:"repos_needing_init"`
	Repos            []RepoStatus `json:"repos"`
}

type selection struct {
	repoName             string
	severity             string
	selectedSeverities   []string
	initialized          []RepoConfig
	needing              []string
	repos                []RepoStatus
	uninitialized        bool
	severities           []string
	components           []string
	historicalSeverities map[string]struct{}
}

// Summarize builds the page numbers from stored rows and the current config.
func Summarize(cfg Config, repoFilter, severityFilter string, now time.Time, rows StoredRows) (Summary, error) {
	return SummarizeWeek(cfg, repoFilter, severityFilter, "", now, rows)
}

// SummarizeWeek builds the page numbers for a selected week, or the current week when weekKey is empty.
func SummarizeWeek(cfg Config, repoFilter, severityFilter, weekKey string, now time.Time, rows StoredRows) (Summary, error) {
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
	selectedWeek := current
	if weekKey != "" {
		start, err := time.ParseInLocation("2006-01-02", weekKey, cfg.Location)
		if err != nil || start.Format("2006-01-02") != weekKey {
			return Summary{}, fmt.Errorf("invalid week %q", weekKey)
		}
		selectedWeek = WeekContaining(start, cfg.Location, cfg.Weekday)
		if selectedWeek.Key != weekKey || selectedWeek.Start.After(current.Start) {
			return Summary{}, fmt.Errorf("invalid week %q", weekKey)
		}
		first := initWeek(selected.initialized[0], rows, cfg)
		for _, repo := range selected.initialized[1:] {
			week := initWeek(repo, rows, cfg)
			if week.Start.Before(first.Start) {
				first = week
			}
		}
		if selectedWeek.Start.Before(first.Start) {
			return Summary{}, fmt.Errorf("invalid week %q", weekKey)
		}
	}
	// Repos initialized later cannot contribute to an earlier selected week's detail counts.
	detailRepos := make([]RepoConfig, 0, len(selected.initialized))
	for _, repo := range selected.initialized {
		if !initWeek(repo, rows, cfg).Start.After(selectedWeek.Start) {
			detailRepos = append(detailRepos, repo)
		}
	}
	issuesByRepo := indexIssues(rows.Issues)
	snapshots := map[string][]Issue{}
	snapshotKnown := map[string]bool{}
	openKnown := true
	for _, repo := range detailRepos {
		found, known, err := snapshotIssues(repo, selectedWeek.Key, selectedWeek.Key != current.Key, rows, issuesByRepo[repo.Name])
		if err != nil {
			return Summary{}, err
		}
		if !known {
			openKnown = false
		}
		snapshotKnown[repo.Name] = known
		snapshots[repo.Name] = found
	}
	linkedKnown := openKnown
	// Ownership is read from the latest issue row, so past snapshots cannot prove historical owners.
	ownershipKnown := openKnown && selectedWeek.Key == current.Key
	for _, repo := range detailRepos {
		if selectedWeek.Key != current.Key {
			break
		}
		stats, ok := findStats(rows.Stats[repo.Name], selectedWeek.Key)
		if !ok || !stats.OwnershipRecorded {
			// Legacy snapshots have no reliable ownership status, even when empty.
			ownershipKnown = false
			continue
		}
		if !snapshotKnown[repo.Name] {
			return Summary{}, fmt.Errorf("repo %s week %s has ownership marker without a known open snapshot", repo.Name, selectedWeek.Key)
		}
		for _, issue := range snapshots[repo.Name] {
			if issue.Assignees == nil || issue.PRAuthor == nil {
				// A completed snapshot promises both arrays, including known-empty arrays.
				return Summary{}, fmt.Errorf("repo %s week %s snapshot issue %d has incomplete ownership arrays", repo.Name, selectedWeek.Key, issue.Number)
			}
		}
	}
	linkedByRepo := map[string]map[int]bool{}
	for _, repo := range detailRepos {
		stats, ok := findStats(rows.Stats[repo.Name], selectedWeek.Key)
		if !ok || !stats.LinkedPRRecorded {
			// Snapshots saved before linked PR collection have no reliable zero count.
			linkedKnown = false
			continue
		}
		linkedByRepo[repo.Name] = map[int]bool{}
		for _, snap := range rows.Snapshots[repo.Name] {
			if snap.WeekStart != selectedWeek.Key {
				continue
			}
			if snap.LinkedPR == nil {
				// A completed snapshot promises a value for every open issue.
				return Summary{}, fmt.Errorf("repo %s week %s snapshot issue %d has no saved linked PR flag", repo.Name, selectedWeek.Key, snap.Number)
			}
			linkedByRepo[repo.Name][snap.Number] = *snap.LinkedPR
		}
	}

	summary := Summary{
		Initialized:        true,
		Repo:               selected.repoName,
		Severity:           selected.severity,
		SelectedSeverities: selected.selectedSeverities,
		WeekStart:          selectedWeek.Key,
		ReposNeedingInit:   selected.needing,
		Repos:              selected.repos,
		NewBySeverity:      zeroCounts(selected.severities),
		FixedBySeverity:    zeroCounts(selected.severities),
		SeverityOpen:       make([]SeverityOpen, 0, len(selected.severities)),
		Components:         make([]ComponentSummary, 0, len(selected.components)),
		Weeks:              []WeekSummary{},
		SeverityWeeks:      []SeverityWeek{},
	}

	severityCounts := map[string]int{}
	componentOpen := map[string]int{}
	componentLinked := map[string]int{}
	openBySeverity := map[string]map[string]int{}
	list := &listBuilder{}
	ownerCounts := map[string]*OwnerCount{}
	if ownershipKnown {
		summary.Ownership = &OwnershipSummary{TopOwners: []OwnerCount{}}
	}
	for _, name := range selected.components {
		openBySeverity[name] = zeroCounts(selected.severities)
	}
	if openKnown {
		total := 0
		for _, repo := range detailRepos {
			for _, issue := range snapshots[repo.Name] {
				severity := canonical(Severity(issue.Labels, repo.SeverityLabels), selected.severities)
				if severity != "" {
					severityCounts[severity]++
				}
				if severityMatches(severity, selected.selectedSeverities) {
					total++
					list.record(repo, issue, selected, "open")
					if ownershipKnown {
						owners, fromPR := resolvedOwners(issue.Assignees, issue.PRAuthor)
						switch {
						case fromPR:
							summary.Ownership.PRAuthorFallback++
						case len(owners) > 0:
							summary.Ownership.GitHubAssigned++
						default:
							summary.Ownership.NoOwner++
						}
						seen := map[string]bool{}
						for _, owner := range owners {
							key := strings.ToLower(owner.Login)
							if key == "" || seen[key] {
								continue
							}
							seen[key] = true
							count := ownerCounts[key]
							if count == nil {
								count = &OwnerCount{Login: owner.Login, AvatarURL: owner.AvatarURL}
								ownerCounts[key] = count
							}
							if count.AvatarURL == "" {
								count.AvatarURL = owner.AvatarURL
							}
							count.Count++
						}
					}
					for _, component := range componentNames(issue, repo, selected.components) {
						componentOpen[component]++
						if linkedKnown && linkedByRepo[repo.Name][issue.Number] {
							componentLinked[component]++
						}
						if severity != "" {
							openBySeverity[component][severity]++
						}
					}
				}
			}
		}
		summary.ExistingOpen = &total
	}
	if ownershipKnown {
		for _, owner := range ownerCounts {
			summary.Ownership.TopOwners = append(summary.Ownership.TopOwners, *owner)
		}
		sort.Slice(summary.Ownership.TopOwners, func(i, j int) bool {
			owners := summary.Ownership.TopOwners
			if owners[i].Count != owners[j].Count {
				return owners[i].Count > owners[j].Count
			}
			left, right := strings.ToLower(owners[i].Login), strings.ToLower(owners[j].Login)
			if left != right {
				return left < right
			}
			return owners[i].Login < owners[j].Login
		})
		if len(summary.Ownership.TopOwners) > 10 {
			summary.Ownership.TopOwners = summary.Ownership.TopOwners[:10]
		}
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
			OpenBySeverity:  openBySeverity[name],
			NewBySeverity:   zeroCounts(selected.severities),
			FixedBySeverity: zeroCounts(selected.severities),
		}
		if openKnown {
			value := componentOpen[name]
			row.Open = &value
		}
		if linkedKnown {
			value := componentLinked[name]
			row.LinkedPROpen = &value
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
	statsByRepoWeek := make(map[string]map[string]WeekStats, len(selected.initialized))
	snapshotsByRepoWeek := make(map[string]map[string][]StoredSnapshot, len(selected.initialized))
	for _, repo := range selected.initialized {
		statsByWeek := make(map[string]WeekStats, len(rows.Stats[repo.Name]))
		for _, stats := range rows.Stats[repo.Name] {
			// Keep the first row, matching findStats if malformed input repeats a week.
			if _, exists := statsByWeek[stats.WeekStart]; !exists {
				statsByWeek[stats.WeekStart] = stats
			}
		}
		statsByRepoWeek[repo.Name] = statsByWeek
		snapshotsByWeek := map[string][]StoredSnapshot{}
		for _, snapshot := range rows.Snapshots[repo.Name] {
			snapshotsByWeek[snapshot.WeekStart] = append(snapshotsByWeek[snapshot.WeekStart], snapshot)
		}
		snapshotsByRepoWeek[repo.Name] = snapshotsByWeek
	}
	for _, week := range WeeksFrom(first, current) {
		movement := WeekSummary{
			WeekStart:               week.Key,
			NewByComponent:          zeroCounts(selected.components),
			FixedByComponent:        zeroCounts(selected.components),
			NewByPrimaryComponent:   map[string]int{},
			FixedByPrimaryComponent: map[string]int{},
		}
		severityWeek := SeverityWeek{WeekStart: week.Key, OpenBySeverity: zeroCounts(selected.severities)}
		withoutSeverity := 0
		severityAvailable := true
		for _, repo := range selected.initialized {
			// A repo contributes neither movement nor open severity before its init week,
			// even when another selected repo makes that week visible.
			if week.Start.Before(initWeek(repo, rows, cfg).Start) {
				continue
			}
			if err := addWeekEvents(week, selectedWeek, repo, rows.Events[repo.Name], issuesByRepo[repo.Name], selected, &movement, componentRows, &summary, list); err != nil {
				return Summary{}, err
			}
			stats, ok := statsByRepoWeek[repo.Name][week.Key]
			if !ok {
				// An unscanned week cannot support a complete historical estimate.
				severityAvailable = false
				continue
			}
			if !stats.SeverityRecorded {
				if week.Key == current.Key || stats.ScannedAt == nil || stats.ScannedAt.Before(week.End) {
					// The current week needs a real snapshot; a partial past scan
					// can be missing issues created or closed before the week ended.
					severityAvailable = false
					continue
				}
				// Past scans captured issues closed during the history window. Their
				// creation and latest closure times give an approximate week-end open set.
				severityWeek.Estimated = true
				for _, issue := range rows.Issues[repo.Name] {
					if !issue.CreatedAt.Before(week.End) || issue.ClosedAt != nil && issue.ClosedAt.Before(week.End) {
						continue
					}
					severity := Severity(issue.Labels, repo.SeverityLabels)
					if severity == "" {
						withoutSeverity++
					} else {
						severityWeek.OpenBySeverity[canonical(severity, selected.severities)]++
					}
				}
				continue
			}
			weekSnapshots := snapshotsByRepoWeek[repo.Name][week.Key]
			for _, snapshot := range weekSnapshots {
				if snapshot.Severity == nil {
					// A marked week promises classified rows, including an explicit empty string for unlabeled issues.
					return Summary{}, fmt.Errorf("repo %s week %s snapshot issue %d has no saved severity", repo.Name, week.Key, snapshot.Number)
				}
				if *snapshot.Severity == "" {
					withoutSeverity++
				} else {
					severityWeek.OpenBySeverity[canonical(*snapshot.Severity, selected.severities)]++
				}
			}
			if stats.OpenCount == nil {
				// Classification can be valid while the open total is still unknown.
				severityAvailable = false
				continue
			}
			if len(weekSnapshots) != *stats.OpenCount {
				return Summary{}, fmt.Errorf("repo %s week %s snapshot row count %d differs from open count %d", repo.Name, week.Key, len(weekSnapshots), *stats.OpenCount)
			}
		}
		if severityAvailable {
			severityWeek.WithoutSeverity = &withoutSeverity
		} else {
			severityWeek.OpenBySeverity = nil
			severityWeek.Estimated = false
		}
		summary.Weeks = append(summary.Weeks, movement)
		summary.SeverityWeeks = append(summary.SeverityWeeks, severityWeek)
	}
	for i := range summary.Components {
		row := componentRows[summary.Components[i].Component]
		summary.Components[i].New = row.New
		summary.Components[i].Fixed = row.Fixed
		summary.Components[i].NewBySeverity = row.NewBySeverity
		summary.Components[i].FixedBySeverity = row.FixedBySeverity
		summary.Components[i].OpenBySeverity = row.OpenBySeverity
		summary.Components[i].Open = row.Open
		summary.Components[i].LinkedPROpen = row.LinkedPROpen
	}
	summary.Components = orderComponents(visibleComponents(selected.initialized, summary.Components))
	summary.SeverityOpen = visibleSeverities(selected.initialized, selected.historicalSeverities, summary.SeverityOpen, summary.Components)
	summary.Issues = list.ordered(summary.Components)
	return summary, nil
}

func resolvedOwners(assignees, authors []GitHubUser) ([]GitHubUser, bool) {
	if len(authors) > 0 && !sameOwnerLogins(assignees, authors) {
		return authors, true
	}
	return assignees, false
}

func sameOwnerLogins(first, second []GitHubUser) bool {
	logins := map[string]bool{}
	for _, person := range first {
		if person.Login != "" {
			logins[strings.ToLower(person.Login)] = true
		}
	}
	other := map[string]bool{}
	for _, person := range second {
		if person.Login != "" {
			other[strings.ToLower(person.Login)] = true
		}
	}
	if len(logins) != len(other) {
		return false
	}
	for login := range logins {
		if !other[login] {
			return false
		}
	}
	return true
}

func visibleComponents(repos []RepoConfig, rows []ComponentSummary) []ComponentSummary {
	configured := configuredNames(repos, func(repo RepoConfig) []string { return repo.ComponentLabels })
	kept := []ComponentSummary{}
	for _, row := range rows {
		if _, ok := configured[strings.ToLower(row.Component)]; ok {
			kept = append(kept, row)
		}
	}
	return kept
}

func visibleSeverities(repos []RepoConfig, historical map[string]struct{}, items []SeverityOpen, components []ComponentSummary) []SeverityOpen {
	configured := configuredNames(repos, func(repo RepoConfig) []string { return repo.SeverityLabels })
	kept := []SeverityOpen{}
	for _, item := range items {
		_, saved := historical[strings.ToLower(item.Severity)]
		if _, ok := configured[strings.ToLower(item.Severity)]; ok || saved || severityHasCount(item, components) {
			kept = append(kept, item)
		}
	}
	return kept
}

func severityHasCount(item SeverityOpen, components []ComponentSummary) bool {
	if item.Open != nil && *item.Open > 0 {
		return true
	}
	for _, row := range components {
		if row.OpenBySeverity[item.Severity] > 0 || row.NewBySeverity[item.Severity] > 0 || row.FixedBySeverity[item.Severity] > 0 {
			return true
		}
	}
	return false
}

func configuredNames(repos []RepoConfig, labels func(RepoConfig) []string) map[string]struct{} {
	out := map[string]struct{}{}
	for _, repo := range repos {
		for _, label := range labels(repo) {
			out[strings.ToLower(label)] = struct{}{}
		}
	}
	return out
}

func addWeekEvents(week, current Week, repo RepoConfig, events []StoredEvent, issues map[int]Issue, selected selection, movement *WeekSummary, rows map[string]*ComponentSummary, summary *Summary, list *listBuilder) error {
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
		// Legacy in-memory rows may have no saved labels; migrated database rows
		// use the labels captured when this event was first observed.
		classified := issue
		if event.Labels != nil {
			classified.Labels = event.Labels
		}
		severity := canonical(Severity(classified.Labels, repo.SeverityLabels), selected.severities)
		if !severityMatches(severity, selected.selectedSeverities) {
			continue
		}
		names := componentNames(classified, repo, selected.components)
		primary := ""
		if len(names) > 0 {
			primary = names[0]
		}
		switch event.Kind {
		case "new":
			if _, ok := seenNew[event.Number]; ok {
				continue
			}
			seenNew[event.Number] = struct{}{}
			movement.NewTotal++
			movement.NewByPrimaryComponent[primary]++
			for _, name := range names {
				movement.NewByComponent[name]++
			}
			if week.Key != current.Key {
				continue
			}
			summary.NewThisWeek++
			if severity != "" {
				summary.NewBySeverity[severity]++
			}
			list.record(repo, classified, selected, "new")
			for _, name := range names {
				rows[name].New++
				if severity != "" {
					rows[name].NewBySeverity[severity]++
				}
			}
		case "fixed":
			if _, ok := seenFixed[event.Number]; ok {
				continue
			}
			seenFixed[event.Number] = struct{}{}
			movement.FixedTotal++
			movement.FixedByPrimaryComponent[primary]++
			for _, name := range names {
				movement.FixedByComponent[name]++
			}
			if week.Key != current.Key {
				continue
			}
			summary.FixedThisWeek++
			if severity != "" {
				summary.FixedBySeverity[severity]++
			}
			list.record(repo, classified, selected, "fixed")
			for _, name := range names {
				rows[name].Fixed++
				if severity != "" {
					rows[name].FixedBySeverity[severity]++
				}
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
		initializedAt, ok := rows.Initialized[repo.Name]
		status := RepoStatus{Name: repo.Name, Initialized: ok}
		if ok {
			status.InitializedAt = &initializedAt
			for _, stats := range rows.Stats[repo.Name] {
				if stats.ScannedAt != nil && (status.LastSyncAt == nil || stats.ScannedAt.After(*status.LastSyncAt)) {
					status.LastSyncAt = stats.ScannedAt
				}
			}
		}
		out.repos = append(out.repos, status)
	}
	for _, repo := range chosen {
		if _, ok := rows.Initialized[repo.Name]; ok {
			out.initialized = append(out.initialized, repo)
			continue
		}
		out.needing = append(out.needing, repo.Name)
	}
	out.severities = append(labelUnion(out.initialized, func(repo RepoConfig) []string { return repo.SeverityLabels }), observedNames(out.initialized, rows.Issues, "severity")...)
	out.historicalSeverities = map[string]struct{}{}
	var savedNames []string
	for _, repo := range out.initialized {
		for _, snapshot := range rows.Snapshots[repo.Name] {
			if snapshot.Severity == nil || *snapshot.Severity == "" {
				continue
			}
			key := strings.ToLower(*snapshot.Severity)
			out.historicalSeverities[key] = struct{}{}
			savedNames = append(savedNames, *snapshot.Severity)
		}
	}
	out.severities = uniqueNames(append(out.severities, savedNames...))
	out.components = append(labelUnion(out.initialized, func(repo RepoConfig) []string { return repo.ComponentLabels }), observedNames(out.initialized, rows.Issues, "component")...)
	var eventSeverities, eventComponents []string
	for _, repo := range out.initialized {
		for _, event := range rows.Events[repo.Name] {
			if event.Labels == nil {
				continue
			}
			if name := Severity(event.Labels, repo.SeverityLabels); name != "" {
				eventSeverities = append(eventSeverities, name)
				out.historicalSeverities[strings.ToLower(name)] = struct{}{}
			}
			eventComponents = append(eventComponents, Components(event.Labels, repo.ComponentLabels)...)
		}
	}
	out.severities = uniqueNames(append(out.severities, eventSeverities...))
	out.components = uniqueNames(append(out.components, eventComponents...))
	severity, selectedSeverities, err := canonicalSeveritySelection(severityFilter, out.severities)
	if err != nil {
		return selection{}, err
	}
	out.severity = severity
	out.selectedSeverities = selectedSeverities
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

func canonicalSeveritySelection(filter string, names []string) (string, []string, error) {
	if !strings.HasPrefix(filter, "[") {
		name, err := canonicalSeverity(filter, names)
		if err != nil || name == "all" {
			return name, []string{}, err
		}
		return name, []string{name}, nil
	}
	var requested []string
	if err := json.Unmarshal([]byte(filter), &requested); err != nil || len(requested) == 0 {
		return "", nil, fmt.Errorf("invalid severity selection")
	}
	selected := make([]string, 0, len(requested))
	seen := map[string]bool{}
	for _, item := range requested {
		name, err := canonicalSeverity(item, names)
		if err != nil {
			return "", nil, err
		}
		if name == "all" {
			return "", nil, fmt.Errorf("all severities cannot be combined with named severities")
		}
		if !seen[name] {
			selected = append(selected, name)
			seen[name] = true
		}
	}
	if len(selected) == 1 {
		return selected[0], selected, nil
	}
	return "multiple", selected, nil
}

func labelUnion(repos []RepoConfig, labels func(RepoConfig) []string) []string {
	var flat []string
	for _, repo := range repos {
		flat = append(flat, labels(repo)...)
	}
	return uniqueNames(flat)
}

func observedNames(repos []RepoConfig, issues map[string][]Issue, kind string) []string {
	seen := map[string]struct{}{}
	for _, repo := range repos {
		list := repo.ComponentLabels
		if kind == "severity" {
			list = repo.SeverityLabels
		}
		for _, label := range list {
			seen[strings.ToLower(label)] = struct{}{}
		}
	}
	var found []string
	for _, repo := range repos {
		for _, issue := range issues[repo.Name] {
			var names []string
			if kind == "severity" {
				if severity := Severity(issue.Labels, repo.SeverityLabels); severity != "" {
					names = []string{severity}
				}
			} else {
				names = Components(issue.Labels, repo.ComponentLabels)
			}
			for _, name := range names {
				key := strings.ToLower(name)
				if _, ok := seen[key]; ok {
					continue
				}
				seen[key] = struct{}{}
				found = append(found, name)
			}
		}
	}
	sort.Slice(found, func(i, j int) bool {
		return strings.ToLower(found[i]) < strings.ToLower(found[j])
	})
	return found
}

func uniqueNames(labels []string) []string {
	var out []string
	seen := map[string]struct{}{}
	for _, label := range labels {
		key := strings.ToLower(label)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, label)
	}
	return out
}

func snapshotIssues(repo RepoConfig, week string, useSavedSeverity bool, rows StoredRows, issues map[int]Issue) ([]Issue, bool, error) {
	var snapshots []StoredSnapshot
	for _, snap := range rows.Snapshots[repo.Name] {
		if snap.WeekStart == week {
			snapshots = append(snapshots, snap)
		}
	}
	found := make([]Issue, 0, len(snapshots))
	for _, snap := range snapshots {
		issue, ok := issues[snap.Number]
		if !ok {
			return nil, false, fmt.Errorf("repo %s snapshot %s issue %d has no issue row", repo.Name, week, snap.Number)
		}
		if useSavedSeverity && snap.Severity != nil {
			// Saved classification belongs to this week; live labels may have changed since then.
			labels := make([]string, 0, len(issue.Labels)+1)
			for _, label := range issue.Labels {
				isSeverity := false
				for _, name := range repo.SeverityLabels {
					if strings.EqualFold(name, label) {
						isSeverity = true
						break
					}
				}
				if !isSeverity {
					labels = append(labels, label)
				}
			}
			if *snap.Severity != "" {
				labels = append(labels, *snap.Severity)
			}
			issue.Labels = labels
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
	first := WeekContaining(rows.Initialized[repo.Name], cfg.Location, cfg.Weekday)
	for _, stats := range rows.Stats[repo.Name] {
		if stats.WeekStart >= first.Key {
			continue
		}
		start, err := time.ParseInLocation("2006-01-02", stats.WeekStart, cfg.Location)
		if err == nil {
			first = WeekContaining(start, cfg.Location, cfg.Weekday)
		}
	}
	return first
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

func severityMatches(got string, filters []string) bool {
	if len(filters) == 0 {
		return true
	}
	for _, filter := range filters {
		if strings.EqualFold(got, filter) {
			return true
		}
	}
	return false
}

type listedKey struct {
	repo   string
	number int
}

type listBuilder struct {
	byKey map[listedKey]*ListedIssue
	keys  []listedKey
}

func (b *listBuilder) record(repo RepoConfig, issue Issue, selected selection, kind string) {
	if b.byKey == nil {
		b.byKey = map[listedKey]*ListedIssue{}
	}
	key := listedKey{repo: repo.Name, number: issue.Number}
	item, ok := b.byKey[key]
	if !ok {
		components := componentNames(issue, repo, selected.components)
		if components == nil {
			components = []string{}
		}
		item = &ListedIssue{
			Repo:       repo.Name,
			Number:     issue.Number,
			Title:      issue.Title,
			URL:        issue.URL,
			Severity:   canonical(Severity(issue.Labels, repo.SeverityLabels), selected.severities),
			Components: components,
		}
		b.byKey[key] = item
		b.keys = append(b.keys, key)
	}
	if item.Assignees == nil && issue.Assignees != nil {
		item.Assignees = append([]GitHubUser{}, issue.Assignees...)
	}
	if item.PRAuthors == nil && issue.PRAuthor != nil {
		item.PRAuthors = append([]GitHubUser{}, issue.PRAuthor...)
	}
	switch kind {
	case "open":
		item.Open = true
	case "new":
		item.New = true
	case "fixed":
		item.Fixed = true
	}
}

func (b *listBuilder) ordered(components []ComponentSummary) []ListedIssue {
	openOf := map[string]int{}
	for _, row := range components {
		if row.Open != nil {
			openOf[row.Component] = *row.Open
		}
	}
	items := make([]ListedIssue, 0, len(b.keys))
	for _, key := range b.keys {
		items = append(items, *b.byKey[key])
	}
	sort.SliceStable(items, func(i, j int) bool {
		left, right := openRank(items[i], openOf), openRank(items[j], openOf)
		if left != right {
			return left > right
		}
		if items[i].Number != items[j].Number {
			return items[i].Number > items[j].Number
		}
		return items[i].Repo < items[j].Repo
	})
	return items
}

func openRank(item ListedIssue, openOf map[string]int) int {
	best := 0
	for _, name := range item.Components {
		if openOf[name] > best {
			best = openOf[name]
		}
	}
	return best
}

func orderComponents(rows []ComponentSummary) []ComponentSummary {
	sort.SliceStable(rows, func(i, j int) bool {
		return openValue(rows[i].Open) > openValue(rows[j].Open)
	})
	return rows
}

// openValue ranks a missing snapshot after a real zero. Null means the count
// was not observed, so it must not sort above a week that was observed and is empty.
func openValue(open *int) int {
	if open == nil {
		return -1
	}
	return *open
}

func zeroCounts(names []string) map[string]int {
	out := make(map[string]int, len(names))
	for _, name := range names {
		out[name] = 0
	}
	return out
}
