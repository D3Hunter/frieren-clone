package issuestats

import (
	"context"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
)

func TestLinkedPRSnapshotStore(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	issues := []Issue{issue(1, "major", "sql"), issue(2, "minor", "sql")}
	var repoID int64
	if err := store.Within(ctx, func(tx *Tx) error {
		var err error
		repoID, err = tx.UpsertRepo(ctx, "owner/a", "label:bug")
		if err != nil {
			return err
		}
		if err := tx.UpsertIssues(ctx, repoID, issues); err != nil {
			return err
		}
		if err := tx.ReplaceSnapshotWithLinkedPR(ctx, repoID, "2026-12-11", issues, []string{"major", "minor"}, map[int]struct{}{1: {}}); err != nil {
			return err
		}
		return tx.PutWeekStats(ctx, repoID, WeekStats{WeekStart: "2026-12-11", OpenCount: intPtr(2), LinkedPRRecorded: true})
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := store.LoadRows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	snaps := rows.Snapshots["owner/a"]
	if len(snaps) != 2 || snaps[0].LinkedPR == nil || !*snaps[0].LinkedPR || snaps[1].LinkedPR == nil || *snaps[1].LinkedPR {
		t.Fatalf("saved linked PR flags = %+v", snaps)
	}
	if !loadStats(t, store, repoID, "2026-12-11").LinkedPRRecorded || !rows.Stats["owner/a"][0].LinkedPRRecorded {
		t.Fatalf("linked PR marker missing: %+v", rows.Stats["owner/a"])
	}
	if err := store.Within(ctx, func(tx *Tx) error {
		if err := tx.ReplaceSnapshotWithLinkedPR(ctx, repoID, "2026-12-18", nil, []string{"major"}, nil); err != nil {
			return err
		}
		return tx.PutWeekStats(ctx, repoID, WeekStats{WeekStart: "2026-12-18", OpenCount: intPtr(0), LinkedPRRecorded: true})
	}); err != nil {
		t.Fatal(err)
	}
	if !loadStats(t, store, repoID, "2026-12-18").LinkedPRRecorded {
		t.Fatal("empty snapshot marker missing")
	}
}

func TestLinkedPRInitAndSync(t *testing.T) {
	ctx := context.Background()
	loc := mustLoc(t)
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, loc)
	store := openTestStore(t)
	cfg := testConfig(t, loc)
	linked := true
	client := &fakeSearch{fn: func(query string) ([]Issue, error) {
		if strings.Contains(query, "linked:pr") {
			if linked {
				return []Issue{issue(1, "sql")}, nil
			}
			return nil, nil
		}
		if strings.Contains(query, "is:open") {
			return []Issue{issue(1, "sql"), issue(2, "sql")}, nil
		}
		return nil, nil
	}}
	if err := Init(ctx, cfg, client, store, now, zap.NewNop()); err != nil {
		t.Fatal(err)
	}
	if !containsQuery(client.queries, "linked:pr") {
		t.Fatalf("init queries = %v", client.queries)
	}
	rows, err := store.LoadRows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows.Snapshots["owner/name"]) != 2 || rows.Snapshots["owner/name"][0].LinkedPR == nil || !*rows.Snapshots["owner/name"][0].LinkedPR {
		t.Fatalf("init snapshot = %+v", rows.Snapshots["owner/name"])
	}
	linked = false
	client.queries = nil
	if err := Sync(ctx, cfg, client, store, now, false, zap.NewNop()); err != nil {
		t.Fatal(err)
	}
	if !containsQuery(client.queries, "linked:pr") {
		t.Fatalf("sync queries = %v", client.queries)
	}
	rows, err = store.LoadRows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rows.Snapshots["owner/name"][0].LinkedPR == nil || *rows.Snapshots["owner/name"][0].LinkedPR {
		t.Fatalf("sync snapshot = %+v", rows.Snapshots["owner/name"])
	}
	client.fn = func(query string) ([]Issue, error) {
		if strings.Contains(query, "linked:pr") {
			return nil, errSearch
		}
		if strings.Contains(query, "is:open") {
			return []Issue{issue(1, "sql")}, nil
		}
		return nil, nil
	}
	if err := Sync(ctx, cfg, client, store, now, false, zap.NewNop()); err == nil {
		t.Fatal("expected linked search failure")
	}
	rows, err = store.LoadRows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows.Snapshots["owner/name"]) != 2 || *rows.Snapshots["owner/name"][0].LinkedPR {
		t.Fatalf("failed sync changed snapshot: %+v", rows.Snapshots["owner/name"])
	}
	client.fn = func(query string) ([]Issue, error) {
		if strings.Contains(query, "is:open") {
			return nil, nil
		}
		return nil, nil
	}
	if err := Sync(ctx, cfg, client, store, now.AddDate(0, 0, 7), true, zap.NewNop()); err != nil {
		t.Fatal(err)
	}
	rows, err = store.LoadRows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	first, ok := findStats(rows.Stats["owner/name"], "2026-12-11")
	if len(rows.Snapshots["owner/name"]) != 2 || !ok || !first.LinkedPRRecorded {
		t.Fatalf("past snapshot or marker changed during rebuild: %+v %+v", rows.Snapshots["owner/name"], rows.Stats["owner/name"])
	}
}

func TestLinkedPRSummary(t *testing.T) {
	cfg, rows, now := summaryFixture()
	for repo, snaps := range rows.Snapshots {
		for i := range snaps {
			linked := (repo == "owner/a" && snaps[i].Number == 1) || (repo == "owner/b" && snaps[i].Number == 10)
			snaps[i].LinkedPR = &linked
		}
		rows.Snapshots[repo] = snaps
		for i := range rows.Stats[repo] {
			rows.Stats[repo][i].LinkedPRRecorded = true
		}
	}
	all, err := Summarize(cfg, "all", "all", now, rows)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		name         string
		open, linked int
	}{
		{"sql", 2, 1}, {"storage", 2, 1}, {"planner", 1, 1},
	} {
		row := componentRow(t, all, want.name)
		if row.Open == nil || *row.Open != want.open || row.LinkedPROpen == nil || *row.LinkedPROpen != want.linked {
			t.Fatalf("%s = %+v", want.name, row)
		}
	}
	major, err := Summarize(cfg, "all", "major", now, rows)
	if err != nil {
		t.Fatal(err)
	}
	if row := componentRow(t, major, "sql"); row.LinkedPROpen == nil || *row.LinkedPROpen != 1 {
		t.Fatalf("major sql = %+v", row)
	}
	if row := componentRow(t, major, "planner"); row.LinkedPROpen == nil || *row.LinkedPROpen != 0 {
		t.Fatalf("major planner = %+v", row)
	}
	single, err := Summarize(cfg, "owner/b", "all", now, rows)
	if err != nil {
		t.Fatal(err)
	}
	if row := componentRow(t, single, "planner"); row.LinkedPROpen == nil || *row.LinkedPROpen != 1 {
		t.Fatalf("repo b planner = %+v", row)
	}

	legacy := cloneRows(rows)
	legacy.Stats["owner/b"][0].LinkedPRRecorded = false
	unknown, err := Summarize(cfg, "all", "all", now, legacy)
	if err != nil {
		t.Fatal(err)
	}
	if row := componentRow(t, unknown, "sql"); row.Open == nil || row.LinkedPROpen != nil {
		t.Fatalf("mixed legacy = %+v", row)
	}
	known, err := Summarize(cfg, "owner/a", "all", now, legacy)
	if err != nil {
		t.Fatal(err)
	}
	if row := componentRow(t, known, "sql"); row.LinkedPROpen == nil || *row.LinkedPROpen != 1 {
		t.Fatalf("known repo = %+v", row)
	}

	empty := cloneRows(rows)
	empty.Snapshots["owner/a"] = nil
	setOpen(empty, "owner/a", "2026-12-11", 0)
	zero, err := Summarize(cfg, "owner/a", "all", now, empty)
	if err != nil {
		t.Fatal(err)
	}
	if row := componentRow(t, zero, "sql"); row.LinkedPROpen == nil || *row.LinkedPROpen != 0 {
		t.Fatalf("empty snapshot = %+v", row)
	}

	broken := cloneRows(rows)
	broken.Snapshots["owner/a"][0].LinkedPR = nil
	if _, err := Summarize(cfg, "all", "all", now, broken); err == nil || !strings.Contains(err.Error(), "linked PR") {
		t.Fatalf("missing saved flag error = %v", err)
	}
}
