package issuestats

import (
	"context"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestDashboardPreview(t *testing.T) {
	if os.Getenv("ISSUESTATS_PREVIEW") != "1" {
		t.Skip("set ISSUESTATS_PREVIEW=1 to inspect the dashboard")
	}
	mode := os.Getenv("ISSUESTATS_PREVIEW_MODE")
	cfg, rows, now := summaryFixture()
	rows.Events["owner/a"] = append(rows.Events["owner/a"], StoredEvent{WeekStart: "2026-12-11", Number: 4, Kind: "new"})
	store := openTestStore(t)
	writeRows(t, store, cfg, rows)
	if mode != "legacy" {
		err := store.Within(context.Background(), func(tx *Tx) error {
			for _, item := range []struct {
				repo   RepoConfig
				week   string
				issues []Issue
			}{
				{cfg.Repos[0], "2026-12-04", rows.Issues["owner/a"][4:]},
				{cfg.Repos[0], "2026-12-11", rows.Issues["owner/a"][:4]},
				{cfg.Repos[1], "2026-12-11", rows.Issues["owner/b"][:1]},
			} {
				id, err := tx.UpsertRepo(context.Background(), item.repo.Name, item.repo.Query)
				if err != nil {
					return err
				}
				if err := tx.ReplaceSnapshotWithSeverity(context.Background(), id, item.week, item.issues, item.repo.SeverityLabels); err != nil {
					return err
				}
				if err := tx.PutWeekStats(context.Background(), id, WeekStats{WeekStart: item.week, OpenCount: intPtr(len(item.issues)), SeverityRecorded: true}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	loaded, err := store.LoadRows(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	summary, err := Summarize(cfg, "all", "all", now, loaded)
	if err != nil {
		t.Fatal(err)
	}
	if len(summary.Weeks) == 0 || summary.Weeks[len(summary.Weeks)-1].NewByPrimaryComponent[""] == 0 {
		t.Fatalf("preview needs an unclassified component event: %+v", summary.Weeks)
	}
	if mode == "legacy" {
		for _, week := range summary.SeverityWeeks {
			if week.OpenBySeverity != nil || week.WithoutSeverity != nil {
				t.Fatalf("legacy preview needs unavailable severity weeks: %+v", summary.SeverityWeeks)
			}
		}
	} else if len(summary.SeverityWeeks) < 2 || summary.SeverityWeeks[0].OpenBySeverity == nil || summary.SeverityWeeks[1].OpenBySeverity == nil {
		t.Fatalf("preview needs two classified severity weeks: %+v", summary.SeverityWeeks)
	}
	server := httptest.NewServer(NewHandler(cfg, "issuestats.toml", store, func() time.Time { return now }))
	defer server.Close()
	t.Log("preview: " + server.URL + "/")
	time.Sleep(2 * time.Minute)
}
