package issuestats

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestWebhookSignature checks a fixed value computed independently with Python's hmac module.
func TestWebhookSignature(t *testing.T) {
	const want = "Gs3YRutIJpVN2FvEXKXHU6bEj2pVdSriQ0niig9EbUk="
	if webhookSignature("1700000000", "example-secret") != want {
		t.Fatal("incorrect Feishu webhook signature")
	}
}

// TestComponentTagNames checks repository precedence, fallback and Feishu's three-tag limit.
func TestComponentTagNames(t *testing.T) {
	for _, tc := range []struct {
		labels, want []string
	}{
		{[]string{"type/bug"}, nil},
		{[]string{"sig/sql"}, []string{"sig/sql"}},
		{[]string{"component/ddl", "SQL", "Component/parser"}, []string{"sql", "ddl", "parser"}},
		{[]string{"component/ddl", "SQL", "component/parser", "component/ticdc"}, []string{"sql", "ddl", "+2"}},
	} {
		if got := componentTagNames(tc.labels, []string{"sql"}); !sameStrings(got, tc.want) {
			t.Errorf("tag names for %v = %v, want %v", tc.labels, got, tc.want)
		}
	}
}

// TestCriticalIssueCard verifies the clickable alert and literal rendering of GitHub titles.
func TestCriticalIssueCard(t *testing.T) {
	issue := Issue{
		Number: 75045,
		Title:  "TiCDC: [index](example) <at id=all></at> PRE_SPLIT_REGIONS = AUTO",
		URL:    "https://github.com/pingcap/tidb/issues/75045",
		Labels: []string{"type/bug", "severity/critical", "component/ticdc", "component/ddl", "sig/sql"},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			Card struct {
				Schema string
				Config struct{ Summary struct{ Content string } }
				Header struct {
					Template string
					Title    struct{ Content string }
					Tags     []struct {
						Tag  string
						Text struct{ Tag, Content string }
					} `json:"text_tag_list"`
				}
				Link struct{ URL string } `json:"card_link"`
				Body struct {
					Elements []struct {
						Tag, Content string
						Text         struct{ Tag, Content string }
					}
				}
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
			t.Error(err)
			return
		}
		card := msg.Card
		if card.Schema != "2.0" || card.Header.Template != "red" || card.Header.Title.Content != "New critical issue" {
			t.Errorf("unexpected alert header: %+v", card.Header)
		}
		if got := card.Config.Summary.Content; got != "Critical · pingcap/tidb#75045 · "+issue.Title {
			t.Errorf("unexpected chat preview: %q", got)
		}
		tags := card.Header.Tags
		if len(tags) != 2 || tags[0].Tag != "text_tag" || tags[0].Text.Tag != "plain_text" ||
			tags[0].Text.Content != "ticdc" || tags[1].Text.Content != "ddl" {
			t.Errorf("unexpected component tags: %+v", tags)
		}
		elements := card.Body.Elements
		if len(elements) != 2 || elements[0].Tag != "div" || elements[0].Text.Tag != "plain_text" || elements[0].Text.Content != issue.Title {
			t.Errorf("expected the literal title first: %+v", elements)
		} else if elements[1].Tag != "markdown" || elements[1].Content != "[pingcap/tidb#75045 ↗]("+issue.URL+")" {
			t.Errorf("unexpected issue link: %+v", elements[1])
		}
		if card.Link.URL != issue.URL {
			t.Errorf("card opens %q, want %q", card.Link.URL, issue.URL)
		}
		fmt.Fprint(w, `{"code":0}`)
	}))
	defer server.Close()
	hook := larkWebhook{url: server.URL}
	if err := hook.send(context.Background(), RepoConfig{Name: "pingcap/tidb"}, issue); err != nil {
		t.Fatal(err)
	}
}

// TestLarkResponses ensures ambiguous responses remain retryable without leaking webhook secrets.
func TestLarkResponses(t *testing.T) {
	for _, tc := range []struct {
		status  int
		body    string
		success bool
	}{
		{200, `{"StatusCode":0}`, true},
		{200, `{"code":1,"msg":"private"}`, false},
		{200, `{}`, false},
		{200, "private", false},
		{503, `{"code":0}`, false},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var payload map[string]json.RawMessage
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Error(err)
			}
			if payload["sign"] != nil || payload["timestamp"] != nil {
				t.Error("unsigned webhook included signing fields")
			}
			w.WriteHeader(tc.status)
			fmt.Fprint(w, tc.body)
		}))
		hook := larkWebhook{url: server.URL + "/private"}
		err := hook.send(context.Background(), RepoConfig{Name: "owner/name"}, Issue{Number: 1})
		server.Close()
		if (err == nil) != tc.success || (err != nil && strings.Contains(err.Error(), "private")) {
			t.Errorf("response %+v: %v", tc, err)
		}
	}
}
