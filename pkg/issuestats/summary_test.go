package issuestats

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestSummarizeMultipleSeverities(t *testing.T) {
	t.Parallel()
	cfg, rows, now := summaryFixture()
	got, err := Summarize(cfg, "all", `["major","critical"]`, now, rows)
	if err != nil {
		t.Fatal(err)
	}
	if got.ExistingOpen == nil || *got.ExistingOpen != 2 || got.NewThisWeek != 2 || got.FixedThisWeek != 1 {
		t.Fatalf("multi severity totals = open %v new %d fixed %d", got.ExistingOpen, got.NewThisWeek, got.FixedThisWeek)
	}
	if !reflect.DeepEqual(got.SelectedSeverities, []string{"major", "critical"}) || !reflect.DeepEqual(listedNumbers(got), []int{10, 1}) {
		t.Fatalf("multi severity selection = %v issues = %v", got.SelectedSeverities, listedNumbers(got))
	}
	for _, invalid := range []string{`["all","major"]`, `["nope","major"]`, `[]`} {
		if _, err := Summarize(cfg, "all", invalid, now, rows); err == nil {
			t.Fatalf("accepted severity selection %s", invalid)
		}
	}
}

func TestSummarizeWeekUsesHistoricalDetails(t *testing.T) {
	t.Parallel()
	cfg, rows, now := summaryFixture()
	rows.Snapshots["owner/a"] = append(rows.Snapshots["owner/a"], StoredSnapshot{WeekStart: "2026-12-04", Number: 6, Severity: stringPtr("major")})
	rows.Stats["owner/a"] = append(rows.Stats["owner/a"], WeekStats{WeekStart: "2026-12-04", OpenCount: intPtr(1)})
	got, err := SummarizeWeek(cfg, "all", "all", "2026-12-04", now, rows)
	if err != nil {
		t.Fatal(err)
	}
	if got.WeekStart != "2026-12-04" || got.ExistingOpen == nil || *got.ExistingOpen != 1 || got.NewThisWeek != 1 || got.FixedThisWeek != 0 {
		t.Fatalf("historical totals = week %s open %v new %d fixed %d", got.WeekStart, got.ExistingOpen, got.NewThisWeek, got.FixedThisWeek)
	}
	if !reflect.DeepEqual(listedNumbers(got), []int{6}) || !got.Issues[0].Open || !got.Issues[0].New {
		t.Fatalf("historical issues = %+v", got.Issues)
	}
	if severityValue(t, got, "major") != 1 || got.Issues[0].Severity != "major" {
		t.Fatalf("historical snapshot severity = %+v, issue = %+v", got.SeverityOpen, got.Issues[0])
	}
	if len(got.Weeks) != 2 || got.Weeks[1].WeekStart != "2026-12-11" {
		t.Fatalf("history was truncated: %+v", got.Weeks)
	}
	for _, key := range []string{"bad", "2026-12-05", "2026-12-18", "2026-11-27"} {
		if _, err := SummarizeWeek(cfg, "all", "all", key, now, rows); err == nil {
			t.Fatalf("accepted invalid week %s", key)
		}
	}
}

func TestSummarizeRepoRefreshTimes(t *testing.T) {
	t.Parallel()
	cfg, rows, now := summaryFixture()
	older := now.Add(-2 * time.Hour)
	newer := now.Add(-5 * time.Minute)
	rows.Stats["owner/a"] = append(rows.Stats["owner/a"], WeekStats{WeekStart: "2026-12-04", ScannedAt: &older})
	rows.Stats["owner/a"][0].ScannedAt = &newer

	got, err := Summarize(cfg, "owner/a", "all", now, rows)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Repos []struct {
			Name          string     `json:"name"`
			InitializedAt *time.Time `json:"initialized_at"`
			LastSyncAt    *time.Time `json:"last_sync_at"`
		} `json:"repos"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Repos) != 3 || payload.Repos[0].Name != "owner/a" || payload.Repos[0].InitializedAt == nil || !payload.Repos[0].InitializedAt.Equal(rows.Initialized["owner/a"]) || payload.Repos[0].LastSyncAt == nil || !payload.Repos[0].LastSyncAt.Equal(newer) {
		t.Fatalf("first repo refresh times = %+v", payload.Repos)
	}
	if payload.Repos[1].InitializedAt == nil || payload.Repos[1].LastSyncAt != nil || payload.Repos[2].InitializedAt != nil || payload.Repos[2].LastSyncAt != nil {
		t.Fatalf("missing refresh times = %+v", payload.Repos)
	}
}

func TestSummarizeOwnershipCoverageFiltersAndIdentity(t *testing.T) {
	t.Parallel()
	cfg, rows, now := summaryFixture()
	owners := map[int]struct{ assignees, authors []GitHubUser }{
		1:  {[]GitHubUser{{Login: "Alice", AvatarURL: "alice.png"}, {Login: "Bob", AvatarURL: "bob.png"}}, []GitHubUser{}},
		2:  {[]GitHubUser{}, []GitHubUser{{Login: "alice", AvatarURL: "alice.png"}}},
		3:  {[]GitHubUser{}, []GitHubUser{}},
		4:  {[]GitHubUser{{Login: "Bob", AvatarURL: "bob.png"}}, []GitHubUser{}},
		10: {[]GitHubUser{}, []GitHubUser{{Login: "Alice", AvatarURL: "alice.png"}, {Login: "Eve", AvatarURL: "eve.png"}, {Login: "Eve", AvatarURL: "eve.png"}}},
	}
	for repo, issues := range rows.Issues {
		for i := range issues {
			issues[i].Assignees = []GitHubUser{}
			issues[i].PRAuthor = []GitHubUser{}
			if owner, ok := owners[issues[i].Number]; ok {
				issues[i].Assignees, issues[i].PRAuthor = owner.assignees, owner.authors
			}
		}
		rows.Issues[repo] = issues
	}
	for repo, stats := range rows.Stats {
		stats[0].OwnershipRecorded = true
		rows.Stats[repo] = stats
	}
	for _, tc := range []struct {
		repo, severity              string
		assigned, fallback, noOwner int
		owners                      []OwnerCount
	}{
		{"all", "all", 2, 2, 1, []OwnerCount{{Login: "Alice", AvatarURL: "alice.png", Count: 3}, {Login: "Bob", AvatarURL: "bob.png", Count: 2}, {Login: "Eve", AvatarURL: "eve.png", Count: 1}}},
		{"owner/a", "all", 2, 1, 1, []OwnerCount{{Login: "Alice", AvatarURL: "alice.png", Count: 2}, {Login: "Bob", AvatarURL: "bob.png", Count: 2}}},
		{"all", "major", 1, 0, 0, []OwnerCount{{Login: "Alice", AvatarURL: "alice.png", Count: 1}, {Login: "Bob", AvatarURL: "bob.png", Count: 1}}},
		{"owner/b", "critical", 0, 1, 0, []OwnerCount{{Login: "Alice", AvatarURL: "alice.png", Count: 1}, {Login: "Eve", AvatarURL: "eve.png", Count: 1}}},
	} {
		got, err := Summarize(cfg, tc.repo, tc.severity, now, rows)
		if err != nil {
			t.Fatal(err)
		}
		if got.Ownership == nil || got.Ownership.GitHubAssigned != tc.assigned || got.Ownership.PRAuthorFallback != tc.fallback || got.Ownership.NoOwner != tc.noOwner {
			t.Fatalf("%s/%s ownership = %+v", tc.repo, tc.severity, got.Ownership)
		}
		if got.ExistingOpen == nil || tc.assigned+tc.fallback+tc.noOwner != *got.ExistingOpen || !reflect.DeepEqual(got.Ownership.TopOwners, tc.owners) {
			t.Fatalf("%s/%s open=%v owners=%+v", tc.repo, tc.severity, got.ExistingOpen, got.Ownership.TopOwners)
		}
	}
	got, err := Summarize(cfg, "all", "all", now, rows)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Ownership struct {
			GitHubAssigned   int `json:"github_assigned"`
			PRAuthorFallback int `json:"pr_author_fallback"`
			NoOwner          int `json:"no_owner"`
			TopOwners        []struct {
				Login     string `json:"login"`
				AvatarURL string `json:"avatar_url"`
				Count     int    `json:"count"`
			} `json:"top_owners"`
		} `json:"ownership"`
		Issues []struct {
			Number    int          `json:"number"`
			Assignees []GitHubUser `json:"assignees"`
			PRAuthors []GitHubUser `json:"pr_authors"`
		} `json:"issues"`
	}
	body, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Ownership.GitHubAssigned != 2 || payload.Ownership.PRAuthorFallback != 2 || payload.Ownership.NoOwner != 1 || len(payload.Ownership.TopOwners) != 3 || payload.Ownership.TopOwners[0].AvatarURL != "alice.png" {
		t.Fatalf("ownership JSON = %s", body)
	}
	for _, listed := range payload.Issues {
		if listed.Number == 1 && (len(listed.Assignees) != 2 || listed.PRAuthors == nil) {
			t.Fatalf("listed issue 1 = %+v", listed)
		}
	}
}

func TestSummarizeOwnershipPrefersDivergentPRAuthor(t *testing.T) {
	t.Parallel()
	cfg, rows, now := summaryFixture()
	for i := range rows.Issues["owner/a"] {
		rows.Issues["owner/a"][i].Assignees = []GitHubUser{}
		rows.Issues["owner/a"][i].PRAuthor = []GitHubUser{}
	}
	rows.Issues["owner/a"][0].Assignees = []GitHubUser{{Login: "GMHDBJD"}}
	rows.Issues["owner/a"][0].PRAuthor = []GitHubUser{{Login: "siddontang"}}
	rows.Issues["owner/a"][1].Assignees = []GitHubUser{{Login: "alice"}}
	rows.Issues["owner/a"][1].PRAuthor = []GitHubUser{{Login: "ALICE"}}
	rows.Issues["owner/a"][2].Assignees = []GitHubUser{{Login: "bob"}}
	rows.Issues["owner/a"][3].PRAuthor = []GitHubUser{{Login: "closer"}}
	rows.Stats["owner/a"][0].OwnershipRecorded = true

	got, err := Summarize(cfg, "owner/a", "all", now, rows)
	if err != nil {
		t.Fatal(err)
	}
	if got.Ownership == nil || got.Ownership.GitHubAssigned != 2 || got.Ownership.PRAuthorFallback != 2 || got.Ownership.NoOwner != 0 {
		t.Fatalf("ownership coverage = %+v", got.Ownership)
	}
	want := []string{"alice", "bob", "closer", "siddontang"}
	if len(got.Ownership.TopOwners) != len(want) {
		t.Fatalf("ranked owners = %+v", got.Ownership.TopOwners)
	}
	for i, login := range want {
		if got.Ownership.TopOwners[i].Login != login || got.Ownership.TopOwners[i].Count != 1 {
			t.Fatalf("owner %d = %+v", i, got.Ownership.TopOwners[i])
		}
	}
}

func TestSummarizeOwnershipTopTenTieOrder(t *testing.T) {
	t.Parallel()
	cfg, rows, now := summaryFixture()
	rows.Snapshots["owner/a"] = nil
	rows.Stats["owner/a"][0].OpenCount = intPtr(11)
	rows.Stats["owner/a"][0].OwnershipRecorded = true
	for i, login := range []string{"Zulu", "Echo", "Delta", "Charlie", "Beta", "Aaron", "Foxtrot", "Golf", "Hotel", "India", "Juliet"} {
		issue := issue(100+i, "major")
		issue.Assignees = []GitHubUser{{Login: login}}
		issue.PRAuthor = []GitHubUser{}
		rows.Issues["owner/a"] = append(rows.Issues["owner/a"], issue)
		rows.Snapshots["owner/a"] = append(rows.Snapshots["owner/a"], StoredSnapshot{WeekStart: "2026-12-11", Number: issue.Number})
	}
	got, err := Summarize(cfg, "owner/a", "all", now, rows)
	if err != nil {
		t.Fatal(err)
	}
	if got.Ownership == nil || len(got.Ownership.TopOwners) != 10 {
		t.Fatalf("owners = %+v", got.Ownership)
	}
	for i, want := range []string{"Aaron", "Beta", "Charlie", "Delta", "Echo", "Foxtrot", "Golf", "Hotel", "India", "Juliet"} {
		if got.Ownership.TopOwners[i].Login != want {
			t.Fatalf("top owner %d = %+v", i, got.Ownership.TopOwners)
		}
	}
}

func TestSummarizeOwnershipEmptyAndUnknown(t *testing.T) {
	t.Parallel()
	cfg, rows, now := summaryFixture()
	legacy, err := Summarize(cfg, "all", "all", now, rows)
	if err != nil || legacy.Ownership != nil {
		t.Fatalf("legacy ownership=%+v err=%v", legacy.Ownership, err)
	}
	rows.Stats["owner/a"][0].OwnershipRecorded = true
	for i := range rows.Issues["owner/a"] {
		rows.Issues["owner/a"][i].Assignees = []GitHubUser{}
		rows.Issues["owner/a"][i].PRAuthor = []GitHubUser{}
	}
	mixed, err := Summarize(cfg, "all", "all", now, rows)
	if err != nil || mixed.Ownership != nil {
		t.Fatalf("mixed ownership=%+v err=%v", mixed.Ownership, err)
	}
	rows.Stats["owner/b"][0].OpenCount = nil
	mixed, err = Summarize(cfg, "all", "all", now, rows)
	if err != nil || mixed.Ownership != nil {
		t.Fatalf("mixed unknown open ownership=%+v err=%v", mixed.Ownership, err)
	}
	rows.Snapshots["owner/a"] = nil
	rows.Stats["owner/a"][0].OpenCount = intPtr(0)
	empty, err := Summarize(cfg, "owner/a", "all", now, rows)
	if err != nil || empty.Ownership == nil || empty.Ownership.GitHubAssigned != 0 || empty.Ownership.PRAuthorFallback != 0 || empty.Ownership.NoOwner != 0 || empty.Ownership.TopOwners == nil || len(empty.Ownership.TopOwners) != 0 {
		t.Fatalf("empty ownership=%+v err=%v", empty.Ownership, err)
	}
}

func TestSummarizeOwnershipMarkedSnapshotRequiresKnownArrays(t *testing.T) {
	t.Parallel()
	cfg, rows, now := summaryFixture()
	rows.Stats["owner/a"][0].OwnershipRecorded = true
	if _, err := Summarize(cfg, "owner/a", "all", now, rows); err == nil || !containsText(err.Error(), "ownership") {
		t.Fatalf("missing assignees error = %v", err)
	}
	for i := range rows.Issues["owner/a"] {
		rows.Issues["owner/a"][i].Assignees = []GitHubUser{}
	}
	if _, err := Summarize(cfg, "owner/a", "all", now, rows); err == nil || !containsText(err.Error(), "ownership") {
		t.Fatalf("missing PR authors error = %v", err)
	}
}

func TestListBuilderRetainsOpenOwnershipAfterEvent(t *testing.T) {
	t.Parallel()
	repo := RepoConfig{Name: "owner/a"}
	selected := selection{}
	b := &listBuilder{}
	open := issue(1)
	open.Assignees = []GitHubUser{{Login: "alice"}}
	open.PRAuthor = []GitHubUser{}
	b.record(repo, open, selected, "open")
	event := issue(1)
	b.record(repo, event, selected, "new")
	got := b.ordered(nil)
	if len(got) != 1 || !got[0].Open || !got[0].New || !reflect.DeepEqual(got[0].Assignees, open.Assignees) || got[0].PRAuthors == nil || len(got[0].PRAuthors) != 0 {
		t.Fatalf("listed owner after event = %+v", got)
	}
	b = &listBuilder{}
	b.record(repo, event, selected, "fixed")
	got = b.ordered(nil)
	if len(got) != 1 || got[0].Assignees != nil || got[0].PRAuthors != nil {
		t.Fatalf("legacy listed owner = %+v", got)
	}
}

func TestSummarizePriorityEventCountsUseSavedLabelsAndUniqueIssues(t *testing.T) {
	t.Parallel()
	cfg, rows, now := summaryFixture()
	rows.Events["owner/a"][0].Labels = []string{"minor", "sql", "storage"}
	rows.Events["owner/a"] = append(rows.Events["owner/a"], rows.Events["owner/a"][0])
	summary, err := Summarize(cfg, "all", "all", now, rows)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(summary)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		NewBySeverity   map[string]int `json:"new_by_severity"`
		FixedBySeverity map[string]int `json:"fixed_by_severity"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if summary.NewThisWeek != 2 || summary.FixedThisWeek != 1 ||
		got.NewBySeverity["minor"] != 1 || got.NewBySeverity["critical"] != 1 ||
		got.NewBySeverity["major"] != 0 || got.FixedBySeverity["major"] != 1 {
		t.Fatalf("headlines new=%d fixed=%d, severity new=%v fixed=%v",
			summary.NewThisWeek, summary.FixedThisWeek, got.NewBySeverity, got.FixedBySeverity)
	}
}

func TestSummarizeChartMovement(t *testing.T) {
	t.Parallel()
	cfg, rows, now := summaryFixture()
	rows.Events["owner/a"] = append(rows.Events["owner/a"],
		StoredEvent{WeekStart: "2026-12-04", Number: 4, Kind: "fixed"},
		StoredEvent{WeekStart: "2026-12-11", Number: 4, Kind: "new"},
		StoredEvent{WeekStart: "2026-12-11", Number: 4, Kind: "fixed"},
	)
	got, err := Summarize(cfg, "all", "all", now, rows)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		week                     string
		newTotal, fixedTotal     int
		newPrimary, fixedPrimary map[string]int
	}{
		{"2026-12-04", 1, 1, map[string]int{"sql": 1}, map[string]int{"": 1}},
		{"2026-12-11", 3, 2, map[string]int{"sql": 1, "planner": 1, "": 1}, map[string]int{"sql": 1, "": 1}},
	} {
		week := weekRow(t, got, want.week)
		if week.NewTotal != want.newTotal || week.FixedTotal != want.fixedTotal ||
			!reflect.DeepEqual(week.NewByPrimaryComponent, want.newPrimary) || !reflect.DeepEqual(week.FixedByPrimaryComponent, want.fixedPrimary) {
			t.Fatalf("week %s = %+v", want.week, week)
		}
		if sumCounts(week.NewByPrimaryComponent) != week.NewTotal || sumCounts(week.FixedByPrimaryComponent) != week.FixedTotal {
			t.Fatalf("primary sums differ from unique totals: %+v", week)
		}
	}
	current := weekRow(t, got, "2026-12-11")
	if current.NewByComponent["sql"] != 1 || current.NewByComponent["storage"] != 1 || current.NewByComponent["planner"] != 1 || current.NewByComponent[""] != 0 {
		t.Fatalf("legacy membership counts changed: %+v", current.NewByComponent)
	}
	filtered, err := Summarize(cfg, "all", "major", now, rows)
	if err != nil {
		t.Fatal(err)
	}
	if week := weekRow(t, filtered, "2026-12-11"); week.NewTotal != 1 || week.FixedTotal != 1 || week.NewByPrimaryComponent["sql"] != 1 {
		t.Fatalf("filtered movement = %+v", week)
	}
}

func TestSummarizeSeverityWeeks(t *testing.T) {
	t.Parallel()
	cfg, rows, now := summaryFixture()
	// The current issue row has a different label from the saved historical classification.
	rows.Snapshots["owner/a"] = append(rows.Snapshots["owner/a"], StoredSnapshot{WeekStart: "2026-12-04", Number: 6, Severity: stringPtr("retired")})
	rows.Stats["owner/a"] = append(rows.Stats["owner/a"], WeekStats{WeekStart: "2026-12-04", OpenCount: intPtr(1), SeverityRecorded: true})
	for i := range rows.Snapshots["owner/a"] {
		snap := &rows.Snapshots["owner/a"][i]
		if snap.WeekStart == "2026-12-11" {
			label := map[int]string{1: "major", 2: "minor", 3: "moderate", 4: ""}[snap.Number]
			snap.Severity = &label
		}
	}
	for i := range rows.Snapshots["owner/b"] {
		label := "critical"
		rows.Snapshots["owner/b"][i].Severity = &label
	}
	for repo, stats := range rows.Stats {
		for i := range stats {
			stats[i].SeverityRecorded = true
		}
		rows.Stats[repo] = stats
	}
	rows.Issues["owner/a"][0].Labels = []string{"minor", "sql", "storage"}
	got, err := Summarize(cfg, "all", "all", now, rows)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.SeverityWeeks) != 2 {
		t.Fatalf("severity weeks = %+v", got.SeverityWeeks)
	}
	first := got.SeverityWeeks[0]
	if first.WeekStart != "2026-12-04" || first.OpenBySeverity["retired"] != 1 || first.OpenBySeverity["critical"] != 0 || first.WithoutSeverity == nil || *first.WithoutSeverity != 0 {
		t.Fatalf("first severity week = %+v", first)
	}
	current := got.SeverityWeeks[1]
	if current.WeekStart != "2026-12-11" || current.OpenBySeverity["major"] != 1 || current.OpenBySeverity["minor"] != 1 || current.OpenBySeverity["critical"] != 1 || current.WithoutSeverity == nil || *current.WithoutSeverity != 1 {
		t.Fatalf("current severity week = %+v", current)
	}
	if !hasSeverity(got, "retired") {
		t.Fatalf("historical-only severity hidden: %+v", got.SeverityOpen)
	}
	selected, err := Summarize(cfg, "all", "RETIRED", now, rows)
	if err != nil || selected.Severity != "retired" || selected.SeverityWeeks[0].OpenBySeverity["retired"] != 1 {
		t.Fatalf("select historical severity = %+v, %v", selected, err)
	}
	if selected.SeverityWeeks[1].OpenBySeverity["major"] != 1 {
		t.Fatalf("severity filter changed chart history: %+v", selected.SeverityWeeks)
	}
	for repo, stats := range rows.Stats {
		rows.Stats[repo] = append(stats, WeekStats{WeekStart: "2026-12-18", OpenCount: intPtr(0), SeverityRecorded: true})
	}
	later := now.AddDate(0, 0, 7)
	empty, err := Summarize(cfg, "all", "all", later, rows)
	if err != nil {
		t.Fatal(err)
	}
	last := empty.SeverityWeeks[len(empty.SeverityWeeks)-1]
	if last.WeekStart != "2026-12-18" || last.OpenBySeverity == nil || sumCounts(last.OpenBySeverity) != 0 || last.WithoutSeverity == nil || *last.WithoutSeverity != 0 {
		t.Fatalf("valid empty week = %+v", last)
	}
}

func TestSummarizeEstimatesScannedSeverityHistory(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	now := time.Date(2026, 12, 15, 15, 0, 0, 0, loc)
	createdBefore := time.Date(2026, 11, 1, 12, 0, 0, 0, loc)
	closedAfter := time.Date(2026, 12, 12, 12, 0, 0, 0, loc)
	closedAtStart := time.Date(2026, 12, 4, 0, 0, 0, 0, loc)
	closedInWeek := time.Date(2026, 12, 7, 12, 0, 0, 0, loc)
	cfg := Config{Timezone: "Asia/Shanghai", WeekStart: "Friday", Weekday: time.Friday, Location: loc,
		Repos: []RepoConfig{{Name: "owner/a", Query: "label:type/bug", SeverityLabels: []string{"minor", "major"}}}}
	rows := StoredRows{
		Issues: map[string][]Issue{"owner/a": {
			{Number: 1, State: "open", CreatedAt: createdBefore, Labels: []string{"minor"}},
			{Number: 2, State: "closed", CreatedAt: createdBefore, ClosedAt: &closedAfter, Labels: []string{"major"}},
			{Number: 3, State: "closed", CreatedAt: time.Date(2026, 12, 6, 12, 0, 0, 0, loc), ClosedAt: &closedInWeek, Labels: []string{"minor"}},
			{Number: 4, State: "open", CreatedAt: time.Date(2026, 12, 12, 12, 0, 0, 0, loc), Labels: []string{"major"}},
			{Number: 5, State: "closed", CreatedAt: createdBefore, ClosedAt: &closedAtStart, Labels: []string{"minor"}},
		}},
		Stats: map[string][]WeekStats{"owner/a": {
			{WeekStart: "2026-12-04", ScannedAt: &now},
			{WeekStart: "2026-12-11", OpenCount: intPtr(2), SeverityRecorded: true},
		}},
		Snapshots: map[string][]StoredSnapshot{"owner/a": {
			{WeekStart: "2026-12-11", Number: 1, Severity: stringPtr("minor")},
			{WeekStart: "2026-12-11", Number: 4, Severity: stringPtr("major")},
		}},
		Initialized: map[string]time.Time{"owner/a": now},
	}
	got, err := Summarize(cfg, "all", "all", now, rows)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.SeverityWeeks) != 2 {
		t.Fatalf("severity weeks = %+v", got.SeverityWeeks)
	}
	past := got.SeverityWeeks[0]
	if !past.Estimated || past.OpenBySeverity["minor"] != 1 || past.OpenBySeverity["major"] != 1 || past.WithoutSeverity == nil || *past.WithoutSeverity != 0 {
		t.Fatalf("estimated week = %+v", past)
	}
	current := got.SeverityWeeks[1]
	if current.Estimated || current.OpenBySeverity["minor"] != 1 || current.OpenBySeverity["major"] != 1 {
		t.Fatalf("saved snapshot = %+v", current)
	}
	rows.Stats["owner/a"][0].ScannedAt = nil
	missing, err := Summarize(cfg, "all", "all", now, rows)
	if err != nil || missing.SeverityWeeks[0].OpenBySeverity != nil {
		t.Fatalf("unscanned week should remain a gap: %+v, %v", missing.SeverityWeeks[0], err)
	}
	partial := time.Date(2026, 12, 8, 12, 0, 0, 0, loc)
	rows.Stats["owner/a"][0].ScannedAt = &partial
	missing, err = Summarize(cfg, "all", "all", now, rows)
	if err != nil || missing.SeverityWeeks[0].OpenBySeverity != nil {
		t.Fatalf("partially scanned week should remain a gap: %+v, %v", missing.SeverityWeeks[0], err)
	}
}

func TestSummarizeSeverityGapsAndIntegrity(t *testing.T) {
	t.Parallel()
	cfg, rows, now := summaryFixture()
	got, err := Summarize(cfg, "all", "all", now, rows)
	if err != nil {
		t.Fatal(err)
	}
	for _, week := range got.SeverityWeeks {
		if week.OpenBySeverity != nil || week.WithoutSeverity != nil {
			t.Fatalf("legacy week should be unavailable: %+v", week)
		}
	}
	rows.Stats["owner/a"] = append(rows.Stats["owner/a"], WeekStats{WeekStart: "2026-11-27", OpenCount: intPtr(0), SeverityRecorded: true})
	rows.Initialized["owner/a"] = now.AddDate(0, 0, -14)
	got, err = Summarize(cfg, "all", "all", now, rows)
	if err != nil || len(got.SeverityWeeks) != 3 || got.SeverityWeeks[0].OpenBySeverity == nil || got.SeverityWeeks[1].OpenBySeverity != nil {
		t.Fatalf("missing week gap = %+v, %v", got.SeverityWeeks, err)
	}
	for i := range rows.Snapshots["owner/a"] {
		label := "minor"
		rows.Snapshots["owner/a"][i].Severity = &label
	}
	rows.Stats["owner/a"][0].SeverityRecorded = true
	got, err = Summarize(cfg, "all", "all", now, rows)
	if err != nil || got.SeverityWeeks[2].OpenBySeverity != nil {
		t.Fatalf("aggregate gap when repo b lacks data = %+v, %v", got.SeverityWeeks, err)
	}
	rows.Stats["owner/b"][0].SeverityRecorded = true
	if _, err := Summarize(cfg, "all", "all", now, rows); err == nil || !containsText(err.Error(), "severity") {
		t.Fatalf("nil severity in marked snapshot error = %v", err)
	}
	rows.Stats["owner/b"][0].OpenCount = nil
	if _, err := Summarize(cfg, "all", "all", now, rows); err == nil || !containsText(err.Error(), "severity") {
		t.Fatalf("nil severity in marked snapshot with unknown open count error = %v", err)
	}
	label := "critical"
	rows.Snapshots["owner/b"][0].Severity = &label
	rows.Stats["owner/b"][0].OpenCount = intPtr(2)
	if _, err := Summarize(cfg, "all", "all", now, rows); err == nil || !containsText(err.Error(), "count") {
		t.Fatalf("marked snapshot count mismatch error = %v", err)
	}
}

func sumCounts(counts map[string]int) int {
	var sum int
	for _, count := range counts {
		sum += count
	}
	return sum
}

func stringPtr(value string) *string { return &value }

func TestSummarize(t *testing.T) {
	t.Parallel()
	cfg, rows, now := summaryFixture()

	summary, err := Summarize(cfg, "all", "all", now, rows)
	if err != nil {
		t.Fatalf("summarize: %v", err)
	}
	if !summary.Initialized || summary.Repo != "all" || summary.WeekStart != "2026-12-11" {
		t.Fatalf("header = %+v", summary)
	}
	if summary.NewThisWeek != 2 || summary.FixedThisWeek != 1 {
		t.Fatalf("cards new=%d fixed=%d", summary.NewThisWeek, summary.FixedThisWeek)
	}
	if summary.ExistingOpen == nil || *summary.ExistingOpen != 5 {
		t.Fatalf("existing = %v", summary.ExistingOpen)
	}
	assertSeverityOpen(t, summary, map[string]int{"minor": 1, "moderate": 1, "major": 1, "critical": 1})
	if names := severityNames(summary); names[0] != "minor" || names[len(names)-1] != "critical" {
		t.Fatalf("severity order = %v", names)
	}
	sql := componentRow(t, summary, "sql")
	if sql.Open == nil || *sql.Open != 2 || sql.New != 1 || sql.Fixed != 1 || sql.NewBySeverity["major"] != 1 || sql.OpenBySeverity["major"] != 1 {
		t.Fatalf("sql = %+v", sql)
	}
	storage := componentRow(t, summary, "storage")
	if storage.New != 1 || storage.Fixed != 1 || storage.NewBySeverity["major"] != 1 {
		t.Fatalf("storage = %+v", storage)
	}
	planner := componentRow(t, summary, "planner")
	if planner.New != 1 || planner.Fixed != 0 || planner.NewBySeverity["critical"] != 1 {
		t.Fatalf("planner = %+v", planner)
	}
	week := weekRow(t, summary, "2026-12-04")
	if week.NewByComponent["sql"] != 1 || week.NewByComponent["planner"] != 0 || week.FixedByComponent["sql"] != 0 {
		t.Fatalf("early week = %+v", week)
	}
	current := weekRow(t, summary, "2026-12-11")
	if current.NewByComponent["sql"] != 1 || current.NewByComponent["storage"] != 1 || current.FixedByComponent["sql"] != 1 || current.FixedByComponent["planner"] != 0 {
		t.Fatalf("current stacks = %+v", current)
	}
	if !repoInitialized(summary, "owner/a") || !repoInitialized(summary, "owner/b") || repoInitialized(summary, "owner/c") {
		t.Fatalf("repos = %+v", summary.Repos)
	}
	if len(summary.ReposNeedingInit) != 1 || summary.ReposNeedingInit[0] != "owner/c" {
		t.Fatalf("needing = %v", summary.ReposNeedingInit)
	}
	if nums := listedNumbers(summary); !sameInts(nums, []int{3, 2, 1, 10, 4}) {
		t.Fatalf("issue order = %v", nums)
	}
	first := summary.Issues[2]
	if first.Number != 1 || first.Title != "t" || first.URL != "https://example.test" || !first.Open || !first.New || !first.Fixed {
		t.Fatalf("issue 1 = %+v", first)
	}
	if !sameStrings(first.Components, []string{"sql", "storage"}) {
		t.Fatalf("issue 1 components = %v", first.Components)
	}

	filtered, err := Summarize(cfg, "all", "major", now, rows)
	if err != nil {
		t.Fatalf("filter: %v", err)
	}
	if filtered.ExistingOpen == nil || *filtered.ExistingOpen != 1 || filtered.NewThisWeek != 1 || filtered.FixedThisWeek != 1 {
		t.Fatalf("filtered cards %+v new %d fixed %d", filtered.ExistingOpen, filtered.NewThisWeek, filtered.FixedThisWeek)
	}
	assertSeverityOpen(t, filtered, map[string]int{"minor": 1, "moderate": 1, "major": 1, "critical": 1})
	sql = componentRow(t, filtered, "sql")
	if sql.Open == nil || *sql.Open != 1 || sql.New != 1 || sql.Fixed != 1 {
		t.Fatalf("filtered sql = %+v", sql)
	}
	if componentRow(t, filtered, "planner").New != 0 || hasComponent(filtered, "other") {
		t.Fatalf("filtered components = %+v", filtered.Components)
	}
	if weekRow(t, filtered, "2026-12-04").NewByComponent["sql"] != 0 {
		t.Fatalf("filtered early week counted a non-major")
	}
	if weekRow(t, filtered, "2026-12-11").NewByComponent["sql"] != 1 || weekRow(t, filtered, "2026-12-11").NewByComponent["planner"] != 0 {
		t.Fatalf("filtered stacks = %+v", weekRow(t, filtered, "2026-12-11"))
	}
	if nums := listedNumbers(filtered); !sameInts(nums, []int{1}) {
		t.Fatalf("filtered issues = %v", nums)
	}

	zero := cloneRows(rows)
	zero.Snapshots = nil
	setOpen(zero, "owner/a", "2026-12-11", 0)
	setOpen(zero, "owner/b", "2026-12-11", 0)
	got, err := Summarize(cfg, "all", "all", now, zero)
	if err != nil || got.ExistingOpen == nil || *got.ExistingOpen != 0 {
		t.Fatalf("zero open = %v err %v", got.ExistingOpen, err)
	}
	for _, item := range got.SeverityOpen {
		if item.Open == nil || *item.Open != 0 {
			t.Fatalf("zero severity = %+v", item)
		}
	}

	missing := cloneRows(rows)
	missing.Stats["owner/a"] = nil
	missing.Stats["owner/b"] = nil
	assertOpenNull(t, cfg, now, missing)

	nulled := cloneRows(rows)
	setOpen(nulled, "owner/a", "2026-12-11", -1)
	setOpen(nulled, "owner/b", "2026-12-11", -1)
	assertOpenNull(t, cfg, now, nulled)

	partial := cloneRows(rows)
	partial.Stats["owner/b"] = nil
	assertOpenNull(t, cfg, now, partial)

	onlyMinor := StoredRows{
		Issues:      map[string][]Issue{"owner/a": {issue(2, "minor", "sql")}},
		Snapshots:   map[string][]StoredSnapshot{"owner/a": {{WeekStart: "2026-12-11", Number: 2}}},
		Stats:       map[string][]WeekStats{"owner/a": {{WeekStart: "2026-12-11", OpenCount: intPtr(1)}}},
		Initialized: map[string]time.Time{"owner/a": time.Date(2026, 12, 11, 1, 0, 0, 0, now.Location())},
	}
	none, err := Summarize(cfg, "owner/a", "major", now, onlyMinor)
	if err != nil || none.ExistingOpen == nil || *none.ExistingOpen != 0 {
		t.Fatalf("unmatched filter = %v err %v", none.ExistingOpen, err)
	}
	if severityValue(t, none, "minor") != 1 {
		t.Fatalf("unfiltered severity = %+v", none.SeverityOpen)
	}
	if none.Issues == nil || len(none.Issues) != 0 {
		t.Fatalf("unmatched issues = %+v", none.Issues)
	}

	broken := cloneRows(rows)
	broken.Snapshots["owner/a"] = append(broken.Snapshots["owner/a"], StoredSnapshot{WeekStart: "2026-12-11", Number: 99})
	if _, err := Summarize(cfg, "all", "all", now, broken); err == nil || !containsText(err.Error(), "99") {
		t.Fatalf("missing issue error = %v", err)
	}
}

func TestSummarizeListsOnlyConfiguredComponents(t *testing.T) {
	t.Parallel()
	loc := time.UTC
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, loc)
	cfg := Config{
		Timezone: "UTC", WeekStart: "Friday", Weekday: time.Friday, Location: loc,
		Repos: []RepoConfig{{
			Name: "owner/a", Query: "label:type/bug",
			SeverityLabels:  []string{"severity/minor"},
			ComponentLabels: []string{"component/ddl", "sig/sql-infra"},
		}},
	}
	rows := StoredRows{
		Issues: map[string][]Issue{"owner/a": {
			issue(1, "severity/minor", "component/ddl", "sig/sql-infra"),
			issue(2, "severity/major", "component/parser"),
			issue(3, "sig/sql-infra", "type/bug"),
			issue(4, "component/test"),
		}},
		Snapshots: map[string][]StoredSnapshot{"owner/a": {
			{WeekStart: "2026-12-11", Number: 1},
			{WeekStart: "2026-12-11", Number: 2},
			{WeekStart: "2026-12-11", Number: 3},
			{WeekStart: "2026-12-11", Number: 4},
		}},
		Stats:       map[string][]WeekStats{"owner/a": {{WeekStart: "2026-12-11", OpenCount: intPtr(4)}}},
		Initialized: map[string]time.Time{"owner/a": now},
	}
	summary, err := Summarize(cfg, "all", "all", now, rows)
	if err != nil {
		t.Fatal(err)
	}
	if hasComponent(summary, "other") || hasSeverity(summary, "other") {
		t.Fatalf("other is still present: %+v %+v", summary.Components, summary.SeverityOpen)
	}
	assertSeverityOpen(t, summary, map[string]int{"severity/minor": 1, "severity/major": 1})
	ddl := componentRow(t, summary, "component/ddl")
	if ddl.Open == nil || *ddl.Open != 1 {
		t.Fatalf("ddl = %+v", ddl)
	}
	sig := componentRow(t, summary, "sig/sql-infra")
	if sig.Open == nil || *sig.Open != 2 {
		t.Fatalf("sig = %+v", sig)
	}
	if names := componentNamesOf(summary); !sameStrings(names, []string{"sig/sql-infra", "component/ddl"}) {
		t.Fatalf("component rows = %v", names)
	}
	if summary.ExistingOpen == nil || *summary.ExistingOpen != 4 {
		t.Fatalf("open total = %v", summary.ExistingOpen)
	}
}

func TestSummarizeOrdersByOpenCount(t *testing.T) {
	t.Parallel()
	loc := time.UTC
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, loc)
	cfg := Config{
		Timezone: "UTC", WeekStart: "Friday", Weekday: time.Friday, Location: loc,
		Repos: []RepoConfig{{
			Name: "owner/a", Query: "label:type/bug",
			SeverityLabels:  []string{"severity/major"},
			ComponentLabels: []string{"component/ddl", "component/parser"},
		}},
	}
	parser := issue(10, "severity/major", "component/parser")
	parser.Title = "parser bug"
	newer := issue(30, "severity/major", "component/ddl")
	newer.Title = "newer ddl"
	older := issue(20, "severity/major", "component/ddl")
	older.Title = "older ddl"
	minor := issue(40, "severity/minor", "component/ddl")
	minor.Title = "minor ddl"
	rows := StoredRows{
		Issues: map[string][]Issue{"owner/a": {parser, newer, older, minor}},
		Events: map[string][]StoredEvent{"owner/a": {
			{WeekStart: "2026-12-11", Number: 30, Kind: "new"},
			{WeekStart: "2026-12-11", Number: 10, Kind: "fixed"},
		}},
		Snapshots: map[string][]StoredSnapshot{"owner/a": {
			{WeekStart: "2026-12-11", Number: 10},
			{WeekStart: "2026-12-11", Number: 30},
			{WeekStart: "2026-12-11", Number: 20},
			{WeekStart: "2026-12-11", Number: 40},
		}},
		Stats:       map[string][]WeekStats{"owner/a": {{WeekStart: "2026-12-11", OpenCount: intPtr(4)}}},
		Initialized: map[string]time.Time{"owner/a": now},
	}
	summary, err := Summarize(cfg, "all", "all", now, rows)
	if err != nil {
		t.Fatal(err)
	}
	if names := componentNamesOf(summary); !sameStrings(names, []string{"component/ddl", "component/parser"}) {
		t.Fatalf("component order = %v", names)
	}
	if nums := listedNumbers(summary); !sameInts(nums, []int{40, 30, 20, 10}) {
		t.Fatalf("issue order = %v", nums)
	}
	if summary.Issues[0].Title != "minor ddl" || summary.Issues[0].URL != "https://example.test" || !summary.Issues[0].Open {
		t.Fatalf("first issue = %+v", summary.Issues[0])
	}
	if !summary.Issues[1].New || summary.Issues[1].Fixed || !summary.Issues[3].Fixed || !summary.Issues[3].Open {
		t.Fatalf("flags = %+v", summary.Issues)
	}
	filtered, err := Summarize(cfg, "all", "severity/major", now, rows)
	if err != nil {
		t.Fatal(err)
	}
	if nums := listedNumbers(filtered); !sameInts(nums, []int{30, 20, 10}) {
		t.Fatalf("filtered order = %v", nums)
	}
}

func summaryFixture() (Config, StoredRows, time.Time) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, loc)
	cfg := Config{
		Timezone: "Asia/Shanghai", WeekStart: "Friday", Weekday: time.Friday, Location: loc,
		Repos: []RepoConfig{
			{Name: "owner/a", Query: "label:type/bug", SeverityLabels: []string{"minor", "moderate", "major"}, ComponentLabels: []string{"sql", "storage"}},
			{Name: "owner/b", Query: "label:type/bug", SeverityLabels: []string{"critical"}, ComponentLabels: []string{"planner"}},
			{Name: "owner/c", Query: "label:type/bug", SeverityLabels: []string{"low"}, ComponentLabels: []string{"exec"}},
		},
	}
	rows := StoredRows{
		Issues: map[string][]Issue{
			"owner/a": {
				issue(1, "major", "sql", "storage"),
				issue(2, "minor", "sql"),
				issue(3, "moderate", "storage"),
				issue(4),
				issue(6, "minor", "sql"),
			},
			"owner/b": {issue(10, "critical", "planner"), issue(11, "critical", "planner")},
		},
		Events: map[string][]StoredEvent{
			"owner/a": {
				{WeekStart: "2026-12-11", Number: 1, Kind: "new"},
				{WeekStart: "2026-12-11", Number: 1, Kind: "fixed"},
				{WeekStart: "2026-12-04", Number: 6, Kind: "new"},
			},
			"owner/b": {
				{WeekStart: "2026-12-11", Number: 10, Kind: "new"},
				{WeekStart: "2026-12-04", Number: 11, Kind: "new"},
			},
		},
		Snapshots: map[string][]StoredSnapshot{
			"owner/a": {{WeekStart: "2026-12-11", Number: 1}, {WeekStart: "2026-12-11", Number: 2}, {WeekStart: "2026-12-11", Number: 3}, {WeekStart: "2026-12-11", Number: 4}},
			"owner/b": {{WeekStart: "2026-12-11", Number: 10}},
		},
		Stats: map[string][]WeekStats{
			"owner/a": {{WeekStart: "2026-12-11", OpenCount: intPtr(4)}},
			"owner/b": {{WeekStart: "2026-12-11", OpenCount: intPtr(1)}},
		},
		Initialized: map[string]time.Time{
			"owner/a": time.Date(2026, 12, 4, 1, 0, 0, 0, loc),
			"owner/b": time.Date(2026, 12, 11, 1, 0, 0, 0, loc),
		},
	}
	return cfg, rows, now
}

func issue(number int, labels ...string) Issue {
	return Issue{Number: number, Title: "t", URL: "https://example.test", State: "open", CreatedAt: time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC), Labels: labels}
}

func cloneRows(rows StoredRows) StoredRows {
	out := rows
	out.Stats = map[string][]WeekStats{}
	for name, stats := range rows.Stats {
		out.Stats[name] = append([]WeekStats(nil), stats...)
	}
	out.Snapshots = map[string][]StoredSnapshot{}
	for name, snaps := range rows.Snapshots {
		out.Snapshots[name] = append([]StoredSnapshot(nil), snaps...)
	}
	return out
}

func setOpen(rows StoredRows, repo, week string, count int) {
	stats := append([]WeekStats(nil), rows.Stats[repo]...)
	for i := range stats {
		if stats[i].WeekStart == week {
			if count < 0 {
				stats[i].OpenCount = nil
			} else {
				stats[i].OpenCount = intPtr(count)
			}
			rows.Stats[repo] = stats
			return
		}
	}
	item := WeekStats{WeekStart: week}
	if count >= 0 {
		item.OpenCount = intPtr(count)
	}
	rows.Stats[repo] = append(stats, item)
}

func assertOpenNull(t *testing.T, cfg Config, now time.Time, rows StoredRows) {
	t.Helper()
	got, err := Summarize(cfg, "all", "all", now, rows)
	if err != nil {
		t.Fatalf("summarize: %v", err)
	}
	if got.ExistingOpen != nil {
		t.Fatalf("existing = %d", *got.ExistingOpen)
	}
	for _, item := range got.SeverityOpen {
		if item.Open != nil {
			t.Fatalf("severity open = %+v", item)
		}
	}
	for _, row := range got.Components {
		if row.Open != nil {
			t.Fatalf("component open = %+v", row)
		}
	}
}

func assertSeverityOpen(t *testing.T, summary Summary, want map[string]int) {
	t.Helper()
	if len(summary.SeverityOpen) != len(want) {
		t.Fatalf("severities = %+v", summary.SeverityOpen)
	}
	for _, item := range summary.SeverityOpen {
		if item.Open == nil || *item.Open != want[item.Severity] {
			t.Fatalf("severity %+v want %v", item, want)
		}
	}
}

func severityNames(summary Summary) []string {
	names := make([]string, len(summary.SeverityOpen))
	for i, item := range summary.SeverityOpen {
		names[i] = item.Severity
	}
	return names
}

func severityValue(t *testing.T, summary Summary, name string) int {
	t.Helper()
	for _, item := range summary.SeverityOpen {
		if item.Severity == name && item.Open != nil {
			return *item.Open
		}
	}
	t.Fatalf("severity %s missing in %+v", name, summary.SeverityOpen)
	return 0
}

func componentRow(t *testing.T, summary Summary, name string) ComponentSummary {
	t.Helper()
	for _, row := range summary.Components {
		if row.Component == name {
			return row
		}
	}
	t.Fatalf("component %s missing", name)
	return ComponentSummary{}
}

func weekRow(t *testing.T, summary Summary, week string) WeekSummary {
	t.Helper()
	for _, row := range summary.Weeks {
		if row.WeekStart == week {
			return row
		}
	}
	t.Fatalf("week %s missing", week)
	return WeekSummary{}
}

func hasComponent(summary Summary, name string) bool {
	for _, row := range summary.Components {
		if row.Component == name {
			return true
		}
	}
	return false
}

func hasSeverity(summary Summary, name string) bool {
	for _, item := range summary.SeverityOpen {
		if item.Severity == name {
			return true
		}
	}
	return false
}

func repoInitialized(summary Summary, name string) bool {
	for _, repo := range summary.Repos {
		if repo.Name == name {
			return repo.Initialized
		}
	}
	return false
}

func listedNumbers(summary Summary) []int {
	nums := make([]int, len(summary.Issues))
	for i, issue := range summary.Issues {
		nums[i] = issue.Number
	}
	return nums
}

func componentNamesOf(summary Summary) []string {
	names := make([]string, len(summary.Components))
	for i, row := range summary.Components {
		names[i] = row.Component
	}
	return names
}

func sameStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func containsText(text, part string) bool {
	return len(part) == 0 || (len(text) >= len(part) && (text == part || len(text) > 0 && stringContains(text, part)))
}

func stringContains(text, part string) bool {
	for i := 0; i+len(part) <= len(text); i++ {
		if text[i:i+len(part)] == part {
			return true
		}
	}
	return false
}
