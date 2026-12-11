package issuestats

import "time"

// Week is one half-open stats bucket, [Start, End), in the configured timezone.
type Week struct {
	Start time.Time
	End   time.Time
	Key   string
}

// WeekContaining returns the week that contains t. The week begins at 00:00 on
// the configured weekday in loc.
func WeekContaining(t time.Time, loc *time.Location, start time.Weekday) Week {
	local := t.In(loc)
	midnight := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	for midnight.Weekday() != start {
		midnight = midnight.AddDate(0, 0, -1)
	}
	end := midnight.AddDate(0, 0, 7)
	return Week{Start: midnight, End: end, Key: midnight.Format("2006-01-02")}
}

// WeeksFrom returns every week from first through through, including both ends.
func WeeksFrom(first, through Week) []Week {
	if first.Start.After(through.Start) {
		return nil
	}
	var out []Week
	cur := first
	for {
		out = append(out, cur)
		if !cur.Start.Before(through.Start) {
			return out
		}
		cur = WeekContaining(cur.End, cur.Start.Location(), cur.Start.Weekday())
	}
}
