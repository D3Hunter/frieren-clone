package issuestats

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"
)

// GitHubUser identifies a GitHub account shown as an issue owner.
type GitHubUser struct {
	Login     string `json:"login"`
	AvatarURL string `json:"avatar_url"`
}

// Issue is one GitHub issue stored for stats. Nil owner slices mean ownership
// has not been looked up; non-nil empty slices mean no owner was found.
type Issue struct {
	Number    int
	Title     string
	URL       string
	State     string
	CreatedAt time.Time
	ClosedAt  *time.Time
	Labels    []string
	Assignees []GitHubUser
	PRAuthor  []GitHubUser
}

// SearchClient retrieves issues and authors of PRs linked by closing references.
type SearchClient interface {
	// SearchIssues fetches every issue for query. A partial page is not returned.
	SearchIssues(ctx context.Context, query string) ([]Issue, error)
	// LinkedPRAuthor returns distinct authors of closing-reference PRs for each issue number, including known-empty results.
	LinkedPRAuthor(ctx context.Context, repo string, numbers []int) (map[int][]GitHubUser, error)
}

// GitHubClient calls the GitHub issue search API.
type GitHubClient struct {
	token   string
	http    *http.Client
	now     func() time.Time
	logger  *zap.Logger
	wait    func(time.Duration)
	baseURL string
}

// NewGitHubClient returns a client that uses token for bearer authentication.
func NewGitHubClient(token string, httpClient *http.Client, now func() time.Time, logger *zap.Logger) *GitHubClient {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	if now == nil {
		now = time.Now
	}
	if logger == nil {
		logger = zap.NewNop()
	}
	return &GitHubClient{
		token:   token,
		http:    httpClient,
		now:     now,
		logger:  logger,
		baseURL: "https://api.github.com",
	}
}

type searchResponse struct {
	TotalCount int          `json:"total_count"`
	Items      []searchItem `json:"items"`
	Message    string       `json:"message"`
}

type searchItem struct {
	Number    int        `json:"number"`
	Title     string     `json:"title"`
	HTMLURL   string     `json:"html_url"`
	State     string     `json:"state"`
	CreatedAt time.Time  `json:"created_at"`
	ClosedAt  *time.Time `json:"closed_at"`
	Labels    []labelRef `json:"labels"`
	Assignees []struct {
		Login     string `json:"login"`
		AvatarURL string `json:"avatar_url"`
	} `json:"assignees"`
	PullRequest *struct{} `json:"pull_request"`
}

type labelRef struct {
	Name string `json:"name"`
}

var rangeQualifier = regexp.MustCompile(`\b(created|closed):(\d{4}-\d{2}-\d{2})\.\.(\d{4}-\d{2}-\d{2})`)
var repoQualifier = regexp.MustCompile(`\brepo:(\S+)`)

// SearchIssues returns every issue for query. GitHub search only returns the
// first 1000 hits, so a larger result is split into date halves until each
// piece fits. A single day that is still over 1000 hits is an error.
func (c *GitHubClient) SearchIssues(ctx context.Context, query string) ([]Issue, error) {
	issues, err := c.search(ctx, query)
	if err != nil {
		return nil, err
	}
	return dedupeIssues(issues), nil
}

func (c *GitHubClient) search(ctx context.Context, query string) ([]Issue, error) {
	first, err := c.fetch(ctx, query, 1)
	if err != nil {
		return nil, err
	}
	if first.TotalCount > 1000 {
		// Reading page 2 would still miss issues past the 1000 cap, so the
		// date range is split instead of paginated.
		return c.split(ctx, query)
	}
	items := append([]searchItem(nil), first.Items...)
	for page := 2; len(items) < first.TotalCount; page++ {
		next, err := c.fetch(ctx, query, page)
		if err != nil {
			return nil, err
		}
		if len(next.Items) == 0 {
			break
		}
		items = append(items, next.Items...)
	}
	return itemsToIssues(items), nil
}

func (c *GitHubClient) split(ctx context.Context, query string) ([]Issue, error) {
	match := rangeQualifier.FindStringSubmatch(query)
	if match == nil {
		end := c.now().UTC().Add(24 * time.Hour).Format("2006-01-02")
		return c.search(ctx, query+" created:1970-01-01.."+end)
	}
	kind, from, to := match[1], match[2], match[3]
	start, err := time.Parse("2006-01-02", from)
	if err != nil {
		return nil, fmt.Errorf("parse %s start: %w", kind, err)
	}
	end, err := time.Parse("2006-01-02", to)
	if err != nil {
		return nil, fmt.Errorf("parse %s end: %w", kind, err)
	}
	if !start.Before(end) {
		repo := repoName(query)
		return nil, fmt.Errorf("repo %s qualifier %s day %s exceeds 1000 results", repo, kind, from)
	}
	days := int(end.Sub(start).Hours() / 24)
	mid := start.AddDate(0, 0, days/2)
	leftTo := mid.Format("2006-01-02")
	rightFrom := mid.AddDate(0, 0, 1).Format("2006-01-02")
	leftQuery := rangeQualifier.ReplaceAllString(query, kind+":"+from+".."+leftTo)
	rightQuery := rangeQualifier.ReplaceAllString(query, kind+":"+rightFrom+".."+to)
	left, err := c.search(ctx, leftQuery)
	if err != nil {
		return nil, err
	}
	right, err := c.search(ctx, rightQuery)
	if err != nil {
		return nil, err
	}
	return append(left, right...), nil
}

func (c *GitHubClient) fetch(ctx context.Context, query string, page int) (searchResponse, error) {
	waits := 0
	serverErrors := 0
	for {
		resp, body, err := c.do(ctx, query, page)
		if err != nil {
			return searchResponse{}, err
		}
		switch resp.StatusCode {
		case http.StatusOK:
			var parsed searchResponse
			if err := json.Unmarshal(body, &parsed); err != nil {
				return searchResponse{}, fmt.Errorf("decode github response: %w", err)
			}
			return parsed, nil
		case http.StatusUnauthorized:
			return searchResponse{}, fmt.Errorf("github status %d for query %q", resp.StatusCode, query)
		case http.StatusUnprocessableEntity:
			message := githubMessage(body)
			return searchResponse{}, fmt.Errorf("github status %d for query %q: %s", resp.StatusCode, query, message)
		case http.StatusForbidden, http.StatusTooManyRequests:
			if resp.StatusCode == http.StatusForbidden && !rateLimited(resp) {
				return searchResponse{}, fmt.Errorf("github status %d for query %q: %s", resp.StatusCode, query, githubMessage(body))
			}
			// Three waits is the budget. The third rate-limit response is the last retry.
			waits++
			delay := retryDelay(resp, c.now())
			if delay <= 0 {
				// GitHub can keep rejecting requests at the exact reset second.
				// Avoid exhausting retries in a tight loop at that boundary.
				delay = time.Second
			}
			c.logger.Info("github rate limit", zap.Int("status", resp.StatusCode), zap.String("query", query), zap.Duration("delay", delay))
			if err := c.waitForRetry(ctx, delay); err != nil {
				return searchResponse{}, err
			}
			if waits >= 3 {
				return searchResponse{}, fmt.Errorf("github rate limit for query %q", query)
			}
		case http.StatusBadGateway, http.StatusServiceUnavailable:
			if serverErrors >= 2 {
				return searchResponse{}, fmt.Errorf("github status %d for query %q", resp.StatusCode, query)
			}
			serverErrors++
			delay := time.Duration(serverErrors) * time.Second
			c.logger.Info("github retry", zap.Int("status", resp.StatusCode), zap.String("query", query), zap.Duration("delay", delay))
			if err := c.waitForRetry(ctx, delay); err != nil {
				return searchResponse{}, err
			}
		default:
			return searchResponse{}, fmt.Errorf("github status %d for query %q: %s", resp.StatusCode, query, githubMessage(body))
		}
	}
}

func (c *GitHubClient) waitForRetry(ctx context.Context, delay time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.wait == nil {
		// The production wait uses a timer so cancellation releases its resources immediately.
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return ctx.Err()
		}
	}
	// Keep the existing injectable wait hook while allowing cancellation to stop the request.
	done := make(chan struct{})
	go func() {
		c.wait(delay)
		close(done)
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-done:
		return ctx.Err()
	}
}

func rateLimited(resp *http.Response) bool {
	if resp.StatusCode == http.StatusTooManyRequests {
		return true
	}
	remaining := resp.Header.Get("X-RateLimit-Remaining")
	return remaining == "0" || resp.Header.Get("Retry-After") != ""
}

func retryDelay(resp *http.Response, now time.Time) time.Duration {
	if after := resp.Header.Get("Retry-After"); after != "" {
		seconds, err := strconv.Atoi(after)
		if err == nil && seconds >= 0 {
			return time.Duration(seconds) * time.Second
		}
	}
	reset := resp.Header.Get("X-RateLimit-Reset")
	unix, err := strconv.ParseInt(reset, 10, 64)
	if err != nil {
		return 0
	}
	delay := time.Unix(unix, 0).Sub(now)
	if delay < 0 {
		return 0
	}
	return delay
}

func (c *GitHubClient) do(ctx context.Context, query string, page int) (*http.Response, []byte, error) {
	endpoint, err := url.Parse(c.baseURL + "/search/issues")
	if err != nil {
		return nil, nil, fmt.Errorf("parse github url: %w", err)
	}
	values := endpoint.Query()
	values.Set("q", query)
	values.Set("per_page", "100")
	values.Set("page", strconv.Itoa(page))
	endpoint.RawQuery = values.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, nil, fmt.Errorf("build github request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "issuestats")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("github request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, fmt.Errorf("read github response: %w", err)
	}
	return resp, body, nil
}

func githubMessage(body []byte) string {
	var parsed searchResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return strings.TrimSpace(string(body))
	}
	if parsed.Message == "" {
		return strings.TrimSpace(string(body))
	}
	return parsed.Message
}

func itemsToIssues(items []searchItem) []Issue {
	out := make([]Issue, 0, len(items))
	for _, item := range items {
		// Pull requests appear in the issue search payload. They are not issues.
		if item.PullRequest != nil {
			continue
		}
		issue := Issue{
			Number:    item.Number,
			Title:     item.Title,
			URL:       item.HTMLURL,
			State:     item.State,
			CreatedAt: item.CreatedAt,
			ClosedAt:  item.ClosedAt,
		}
		if item.Assignees != nil {
			// GitHub may omit or null this field; only an explicit array proves ownership was checked.
			issue.Assignees = make([]GitHubUser, 0, len(item.Assignees))
			for _, assignee := range item.Assignees {
				issue.Assignees = append(issue.Assignees, GitHubUser{Login: assignee.Login, AvatarURL: assignee.AvatarURL})
			}
		}
		for _, label := range item.Labels {
			issue.Labels = append(issue.Labels, label.Name)
		}
		out = append(out, issue)
	}
	return out
}

func dedupeIssues(issues []Issue) []Issue {
	seen := map[int]struct{}{}
	out := make([]Issue, 0, len(issues))
	for _, issue := range issues {
		if _, ok := seen[issue.Number]; ok {
			continue
		}
		seen[issue.Number] = struct{}{}
		out = append(out, issue)
	}
	return out
}

func repoName(query string) string {
	match := repoQualifier.FindStringSubmatch(query)
	if match == nil {
		return ""
	}
	return match[1]
}
