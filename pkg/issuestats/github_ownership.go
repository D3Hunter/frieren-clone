package issuestats

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"go.uber.org/zap"
)

type closingPR struct {
	Number int `json:"number"`
	Author *struct {
		Login     string `json:"login"`
		AvatarURL string `json:"avatarUrl"`
	} `json:"author"`
}

type closingConnection struct {
	PageInfo *struct {
		HasNextPage bool   `json:"hasNextPage"`
		EndCursor   string `json:"endCursor"`
	} `json:"pageInfo"`
	Nodes []closingPR `json:"nodes"`
}

type closingIssue struct {
	References *closingConnection `json:"closedByPullRequestsReferences"`
}

type closingResponse struct {
	Data struct {
		Repository map[string]*closingIssue `json:"repository"`
	} `json:"data"`
	Errors []closingGraphQLError `json:"errors"`
}

type closingGraphQLError struct {
	Message    string `json:"message"`
	Type       string `json:"type"`
	Extensions struct {
		Code string `json:"code"`
	} `json:"extensions"`
}

// LinkedPRAuthor returns authors of PRs linked by GitHub closing references.
// Every requested issue receives a non-nil slice, including issues without authors.
func (c *GitHubClient) LinkedPRAuthor(ctx context.Context, repo string, numbers []int) (map[int][]GitHubUser, error) {
	parts := strings.Split(repo, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return nil, fmt.Errorf("invalid github repository %q", repo)
	}
	result := make(map[int][]GitHubUser, len(numbers))
	pending := make([]int, 0, len(numbers))
	for _, number := range numbers {
		if number <= 0 {
			return nil, fmt.Errorf("invalid github issue number %d", number)
		}
		if _, ok := result[number]; ok {
			continue
		}
		result[number] = []GitHubUser{}
		pending = append(pending, number)
	}
	if len(pending) == 0 {
		return result, nil
	}
	cursors := make(map[int]string, len(pending))
	prs := make(map[int][]closingPR, len(pending))
	for len(pending) > 0 {
		batchSize := len(pending)
		if batchSize > 20 {
			batchSize = 20
		}
		batch := pending[:batchSize]
		pending = pending[batchSize:]
		query := closingQuery(parts[0], parts[1], batch, cursors)
		response, err := c.fetchClosingPRs(ctx, query)
		if err != nil {
			return nil, err
		}
		if response.Data.Repository == nil {
			return nil, fmt.Errorf("github graphql repository %q missing", repo)
		}
		for i, number := range batch {
			alias := fmt.Sprintf("i%d", i)
			issue, ok := response.Data.Repository[alias]
			if !ok || issue == nil || issue.References == nil || issue.References.PageInfo == nil {
				return nil, fmt.Errorf("github graphql issue %d missing closing PR connection", number)
			}
			prs[number] = append(prs[number], issue.References.Nodes...)
			page := issue.References.PageInfo
			if page.HasNextPage {
				// A missing or repeated cursor would loop indefinitely while paging this issue.
				if page.EndCursor == "" || page.EndCursor == cursors[number] {
					return nil, fmt.Errorf("github graphql issue %d has invalid pagination cursor", number)
				}
				cursors[number] = page.EndCursor
				pending = append(pending, number)
			}
		}
	}
	for number, nodes := range prs {
		sort.SliceStable(nodes, func(i, j int) bool { return nodes[i].Number < nodes[j].Number })
		seen := map[string]bool{}
		for _, pr := range nodes {
			// Deleted GitHub accounts have a null author and cannot identify an owner.
			if pr.Author == nil || pr.Author.Login == "" {
				continue
			}
			key := strings.ToLower(pr.Author.Login)
			if seen[key] {
				continue
			}
			seen[key] = true
			result[number] = append(result[number], GitHubUser{Login: pr.Author.Login, AvatarURL: pr.Author.AvatarURL})
		}
	}
	return result, nil
}

func closingQuery(owner, name string, numbers []int, cursors map[int]string) string {
	var query strings.Builder
	fmt.Fprintf(&query, "query { repository(owner: %s, name: %s) {", graphqlString(owner), graphqlString(name))
	for i, number := range numbers {
		fmt.Fprintf(&query, " i%d: issue(number: %d) { closedByPullRequestsReferences(first: 100, includeClosedPrs: true, excludeUserLinked: true", i, number)
		if cursor := cursors[number]; cursor != "" {
			fmt.Fprintf(&query, ", after: %s", graphqlString(cursor))
		}
		query.WriteString(") { pageInfo { hasNextPage endCursor } nodes { number author { login avatarUrl } } } }")
	}
	query.WriteString(" } }")
	return query.String()
}

func graphqlString(value string) string {
	// JSON string escapes are also valid GraphQL escapes; Go quotes can emit unsupported \x escapes.
	quoted, _ := json.Marshal(value) // Marshaling a string cannot fail.
	return string(quoted)
}

func (c *GitHubClient) fetchClosingPRs(ctx context.Context, query string) (closingResponse, error) {
	waits := 0
	serverErrors := 0
	for {
		resp, responseBody, err := c.doClosingPRs(ctx, query)
		if err != nil {
			return closingResponse{}, err
		}
		switch resp.StatusCode {
		case http.StatusOK:
			var parsed closingResponse
			if err := json.Unmarshal(responseBody, &parsed); err != nil {
				return closingResponse{}, fmt.Errorf("decode github graphql response: %w", err)
			}
			if len(parsed.Errors) == 0 {
				return parsed, nil
			}
			if !graphQLRateLimited(parsed.Errors) {
				return closingResponse{}, fmt.Errorf("github graphql: %s", parsed.Errors[0].Message)
			}
		case http.StatusForbidden, http.StatusTooManyRequests:
			if resp.StatusCode == http.StatusForbidden && !rateLimited(resp) && !rateLimitText(githubMessage(responseBody)) {
				return closingResponse{}, fmt.Errorf("github graphql status %d: %s", resp.StatusCode, githubMessage(responseBody))
			}
		case http.StatusBadGateway, http.StatusServiceUnavailable:
			if serverErrors >= 2 {
				return closingResponse{}, fmt.Errorf("github graphql status %d: %s", resp.StatusCode, githubMessage(responseBody))
			}
			serverErrors++
			delay := time.Duration(serverErrors) * time.Second
			c.logger.Info("github graphql retry", zap.Int("status", resp.StatusCode), zap.Duration("delay", delay))
			if err := c.waitGraphQL(ctx, delay); err != nil {
				return closingResponse{}, fmt.Errorf("github graphql retry wait: %w", err)
			}
			continue
		default:
			return closingResponse{}, fmt.Errorf("github graphql status %d: %s", resp.StatusCode, githubMessage(responseBody))
		}
		// GraphQL can report a rate limit in HTTP 200 while returning no usable data.
		waits++
		if waits >= 3 {
			// There is no next request to delay after the last allowed response.
			return closingResponse{}, fmt.Errorf("github graphql rate limit exhausted")
		}
		delay := retryDelay(resp, c.now())
		if delay <= 0 {
			// A reset timestamp at the current second must not create a tight retry loop.
			delay = time.Second
		}
		c.logger.Info("github graphql rate limit", zap.Int("status", resp.StatusCode), zap.Duration("delay", delay))
		if err := c.waitGraphQL(ctx, delay); err != nil {
			return closingResponse{}, fmt.Errorf("github graphql rate limit wait: %w", err)
		}
	}
}

func (c *GitHubClient) doClosingPRs(ctx context.Context, query string) (*http.Response, []byte, error) {
	body, err := json.Marshal(struct {
		Query string `json:"query"`
	}{Query: query})
	if err != nil {
		return nil, nil, fmt.Errorf("encode github graphql request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/graphql", bytes.NewReader(body))
	if err != nil {
		return nil, nil, fmt.Errorf("build github graphql request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "issuestats")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("github graphql request: %w", err)
	}
	defer resp.Body.Close()
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, fmt.Errorf("read github graphql response: %w", err)
	}
	return resp, responseBody, nil
}

func graphQLRateLimited(errors []closingGraphQLError) bool {
	for _, item := range errors {
		if rateLimitText(item.Type) || rateLimitText(item.Extensions.Code) || rateLimitText(item.Message) {
			return true
		}
	}
	return false
}

func rateLimitText(value string) bool {
	value = strings.ToLower(value)
	return strings.Contains(value, "rate limit") || strings.Contains(value, "rate_limit") || strings.Contains(value, "ratelimit")
}

func (c *GitHubClient) waitGraphQL(ctx context.Context, delay time.Duration) error {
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
