package issuestats

import (
	"testing"
	"time"
)

func TestWeek(t *testing.T) {
	t.Parallel()
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("location: %v", err)
	}

	before := time.Date(2026, 12, 10, 23, 59, 59, 0, loc)
	got := WeekContaining(before, loc, time.Friday)
	if got.Key != "2026-12-04" {
		t.Fatalf("before friday key = %s", got.Key)
	}
	if !got.End.Equal(got.Start.AddDate(0, 0, 7)) {
		t.Fatalf("end = %s start = %s", got.End, got.Start)
	}

	at := time.Date(2026, 12, 11, 0, 0, 0, 0, loc)
	got = WeekContaining(at, loc, time.Friday)
	if got.Key != "2026-12-11" {
		t.Fatalf("friday midnight key = %s", got.Key)
	}
	if got.Start.Hour() != 0 || got.Start.Minute() != 0 || got.Start.Location().String() != "Asia/Shanghai" {
		t.Fatalf("start = %s", got.Start)
	}

	got = WeekContaining(at, loc, time.Monday)
	if got.Key != "2026-12-07" {
		t.Fatalf("monday start key = %s", got.Key)
	}

	first := WeekContaining(at, loc, time.Friday)
	through := WeekContaining(time.Date(2026, 12, 25, 12, 0, 0, 0, loc), loc, time.Friday)
	weeks := WeeksFrom(first, through)
	var keys []string
	for _, week := range weeks {
		keys = append(keys, week.Key)
	}
	want := []string{"2026-12-11", "2026-12-18", "2026-12-25"}
	if len(keys) != len(want) {
		t.Fatalf("keys = %v", keys)
	}
	for i := range want {
		if keys[i] != want[i] {
			t.Fatalf("keys = %v", keys)
		}
	}
}
