package issuestats

import (
	"testing"
	"time"
)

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

func TestSummarizeListsActualLabels(t *testing.T) {
	t.Parallel()
	loc := time.UTC
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, loc)
	cfg := Config{
		Timezone: "UTC", WeekStart: "Friday", Weekday: time.Friday, Location: loc,
		Repos: []RepoConfig{{
			Name: "owner/a", Query: "label:type/bug",
			SeverityLabels:  []string{"severity/minor"},
			ComponentLabels: []string{"component/ddl"},
		}},
	}
	rows := StoredRows{
		Issues: map[string][]Issue{"owner/a": {
			issue(1, "severity/minor", "component/ddl", "sig/sql-infra"),
			issue(2, "severity/major", "component/parser"),
			issue(3, "sig/sql-infra", "type/bug"),
		}},
		Snapshots: map[string][]StoredSnapshot{"owner/a": {
			{WeekStart: "2026-12-11", Number: 1},
			{WeekStart: "2026-12-11", Number: 2},
			{WeekStart: "2026-12-11", Number: 3},
		}},
		Stats:       map[string][]WeekStats{"owner/a": {{WeekStart: "2026-12-11", OpenCount: intPtr(3)}}},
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
	parser := componentRow(t, summary, "component/parser")
	if parser.Open == nil || *parser.Open != 1 || parser.OpenBySeverity["severity/major"] != 1 {
		t.Fatalf("parser = %+v", parser)
	}
	sig := componentRow(t, summary, "sig/sql-infra")
	if sig.Open == nil || *sig.Open != 1 {
		t.Fatalf("sig = %+v", sig)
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
