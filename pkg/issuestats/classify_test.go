package issuestats

import (
	"reflect"
	"testing"
)

func TestClassify(t *testing.T) {
	t.Parallel()
	severities := []string{"minor", "moderate", "major"}
	if got := Severity([]string{"major", "sql"}, severities); got != "major" {
		t.Fatalf("severity = %q", got)
	}
	if got := Severity([]string{"Major"}, []string{"major"}); got != "major" {
		t.Fatalf("configured spelling = %q", got)
	}
	if got := Severity([]string{"minor", "major"}, severities); got != "minor" {
		t.Fatalf("first match = %q", got)
	}
	if got := Severity([]string{"sql"}, severities); got != "" {
		t.Fatalf("missing severity = %q", got)
	}
	if got := Severity([]string{"major"}, nil); got != "" {
		t.Fatalf("empty list = %q", got)
	}
	if got := Severity([]string{"severity/blocker"}, severities); got != "severity/blocker" {
		t.Fatalf("unconfigured severity = %q", got)
	}

	got := Components([]string{"SQL", "storage", "component/parser"}, []string{"sql", "storage"})
	if !reflect.DeepEqual(got, []string{"sql", "storage", "component/parser"}) {
		t.Fatalf("components = %#v", got)
	}
	if got := Components([]string{"sig/sql-infra", "type/bug"}, []string{"sql"}); !reflect.DeepEqual(got, []string{"sig/sql-infra"}) {
		t.Fatalf("sig fallback = %#v", got)
	}
	if got := Components([]string{"status/open"}, []string{"sql"}); got != nil {
		t.Fatalf("unclassified components = %#v", got)
	}
}
