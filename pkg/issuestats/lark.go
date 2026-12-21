package issuestats

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type larkWebhook struct {
	url    string
	secret string
}

func validateWebhookURL(address string) error {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		// Webhook paths contain credentials. Never echo the supplied URL.
		return errors.New("invalid webhook URL")
	}
	// Permit local relays and test servers without sending credentials over remote HTTP.
	if u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback())) {
		return errors.New("webhook URL requires HTTPS or loopback HTTP")
	}
	return nil
}

var larkHTTP = &http.Client{
	Timeout: 10 * time.Second,
	// A redirect could forward issue details to another host.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func webhookSignature(timestamp, secret string) string {
	// Feishu uses the timestamp and secret together as the HMAC key
	// and an empty message, independent of the card's JSON encoding.
	mac := hmac.New(sha256.New, []byte(timestamp+"\n"+secret))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func componentTagNames(labels, configured []string) []string {
	names := Components(labels, configured)
	if len(names) > 3 {
		// Feishu displays only three header tags. Reserve the last for the remaining count.
		names = append(names[:2], fmt.Sprintf("+%d", len(names)-2))
	}
	for i, label := range names {
		if prefix, name, ok := strings.Cut(label, "/"); ok && strings.EqualFold(prefix, "component") && name != "" {
			names[i] = name
		}
	}
	return names
}

func criticalIssueCard(repo RepoConfig, issue Issue) map[string]any {
	ref := fmt.Sprintf("%s#%d", repo.Name, issue.Number)
	header := map[string]any{
		"template": "red",
		"icon":     map[string]string{"tag": "standard_icon", "token": "warning_outlined"},
		"title":    map[string]string{"tag": "plain_text", "content": "New critical issue"},
	}
	var tags []map[string]any
	for _, label := range componentTagNames(issue.Labels, repo.ComponentLabels) {
		tags = append(tags, map[string]any{
			"tag":   "text_tag",
			"color": "blue",
			"text":  map[string]string{"tag": "plain_text", "content": label},
		})
	}
	if len(tags) > 0 {
		header["text_tag_list"] = tags
	}
	return map[string]any{
		"schema": "2.0",
		"config": map[string]any{
			"summary": map[string]string{"content": "Critical · " + ref + " · " + issue.Title},
		},
		"card_link": map[string]string{"url": issue.URL},
		"header":    header,
		"body": map[string]any{
			"vertical_spacing": "6px",
			"elements": []any{
				// Keep GitHub titles literal so they cannot create mentions or links.
				map[string]any{
					"tag":  "div",
					"text": map[string]string{"tag": "plain_text", "text_size": "heading-4", "content": issue.Title},
				},
				map[string]string{"tag": "markdown", "content": fmt.Sprintf("[%s ↗](%s)", ref, issue.URL)},
			},
		},
	}
}

func (hook larkWebhook) send(ctx context.Context, repo RepoConfig, issue Issue) error {
	payload := map[string]any{"msg_type": "interactive", "card": criticalIssueCard(repo, issue)}
	if hook.secret != "" {
		// Sign at delivery time so retries after a restart use a fresh timestamp.
		timestamp := strconv.FormatInt(time.Now().Unix(), 10)
		payload["timestamp"] = timestamp
		payload["sign"] = webhookSignature(timestamp, hook.secret)
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook.url, bytes.NewReader(data))
	if err != nil {
		return errors.New("invalid Lark request")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := larkHTTP.Do(req)
	if err != nil {
		// Transport errors normally include the full secret webhook URL.
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("Lark HTTP request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("Lark HTTP status %d", resp.StatusCode)
	}
	var result struct {
		Code       *int `json:"code"`
		StatusCode *int `json:"StatusCode"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return errors.New("invalid Lark response")
	}
	// Older group webhooks report StatusCode instead of code.
	code := result.Code
	if code == nil {
		code = result.StatusCode
	}
	if code == nil {
		return errors.New("missing Lark response code")
	}
	if *code != 0 {
		return fmt.Errorf("Lark API code %d", *code)
	}
	return nil
}
