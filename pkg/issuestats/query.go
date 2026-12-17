package issuestats

import (
	"fmt"
	"strings"
	"time"
)

// OpenQuery builds the search used to snapshot issues that are open now.
func OpenQuery(repo, userQuery string) string {
	return fmt.Sprintf("repo:%s is:issue is:open %s", repo, strings.TrimSpace(userQuery))
}

// LinkedPRQuery finds open issues linked to a pull request by a closing reference.
func LinkedPRQuery(repo, userQuery string) string {
	return OpenQuery(repo, userQuery) + " linked:pr"
}

// CreatedQuery builds the candidate search for issues created around week.
// The date window is padded by 24 hours. Callers keep an issue only when its
// own created_at falls inside the week.
func CreatedQuery(repo, userQuery string, week Week) string {
	from, to := paddedUTCDates(week)
	return fmt.Sprintf("repo:%s is:issue created:%s..%s %s", repo, from, to, strings.TrimSpace(userQuery))
}

// ClosedQuery builds the candidate search for issues closed around week.
func ClosedQuery(repo, userQuery string, week Week) string {
	from, to := paddedUTCDates(week)
	return fmt.Sprintf("repo:%s is:issue closed:%s..%s %s", repo, from, to, strings.TrimSpace(userQuery))
}

func paddedUTCDates(week Week) (string, string) {
	from := week.Start.Add(-24 * time.Hour).UTC().Format("2006-01-02")
	to := week.End.Add(24 * time.Hour).UTC().Format("2006-01-02")
	return from, to
}
