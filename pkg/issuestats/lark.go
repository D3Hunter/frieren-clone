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

func (hook larkWebhook) send(ctx context.Context, repo string, issue Issue) error {
	// Keep the GitHub title in a plain-text element so it cannot create mentions or links.
	card := map[string]any{
		"schema": "2.0",
		"body": map[string]any{"elements": []any{
			map[string]string{"tag": "markdown", "content": fmt.Sprintf("**New critical issue**\n[%s#%d](%s)", repo, issue.Number, issue.URL)},
			map[string]any{"tag": "div", "text": map[string]string{"tag": "plain_text", "content": issue.Title}},
		}},
	}
	payload := map[string]any{"msg_type": "interactive", "card": card}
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
