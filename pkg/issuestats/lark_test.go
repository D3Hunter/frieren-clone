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
		err := hook.send(context.Background(), "owner/name", Issue{Number: 1})
		server.Close()
		if (err == nil) != tc.success || (err != nil && strings.Contains(err.Error(), "private")) {
			t.Errorf("response %+v: %v", tc, err)
		}
	}
}
