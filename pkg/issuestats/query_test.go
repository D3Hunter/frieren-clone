package issuestats

import (
	"strings"
	"testing"
	"time"
)

func TestQuery(t *testing.T) {
	t.Parallel()
	if got := OpenQuery("pingcap/tidb", "label:type/bug"); got != "repo:pingcap/tidb is:issue is:open label:type/bug" {
		t.Fatalf("open = %q", got)
	}
	if got := LinkedPRQuery("pingcap/tidb", "label:type/bug"); got != "repo:pingcap/tidb is:issue is:open label:type/bug linked:pr" {
		t.Fatalf("linked PR = %q", got)
	}

	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("location: %v", err)
	}
	week := WeekContaining(time.Date(2026, 12, 11, 0, 0, 0, 0, loc), loc, time.Friday)
	created := CreatedQuery("pingcap/tidb", "label:type/bug", week)
	closed := ClosedQuery("pingcap/tidb", "label:type/bug", week)
	if created != "repo:pingcap/tidb is:issue created:2026-12-09..2026-12-18 label:type/bug" {
		t.Fatalf("created = %q", created)
	}
	if closed != "repo:pingcap/tidb is:issue closed:2026-12-09..2026-12-18 label:type/bug" {
		t.Fatalf("closed = %q", closed)
	}
	for _, q := range []string{created, closed} {
		if strings.Count(q, "repo:") != 1 || strings.Count(q, "is:issue") != 1 {
			t.Fatalf("qualifiers in %q", q)
		}
	}
}
