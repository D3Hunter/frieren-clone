package issuestats

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestConfigCredentialPrivacy keeps credentials out of JSON and config errors.
func TestConfigCredentialPrivacy(t *testing.T) {
	t.Parallel()
	cfg := Config{
		GitHubToken:       "private-token",
		LarkWebhookURL:    "https://example.org/private-hook",
		LarkWebhookSecret: "private-secret",
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "private-") {
		t.Error("config JSON included credentials")
	}

	path := filepath.Join(t.TempDir(), "config.toml")
	for _, value := range []string{"private-token", "'private-token with spaces'"} {
		if err := os.WriteFile(path, []byte("github_token = "+value+"\n"+repoQuery("label:bug")), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadConfig(path); err == nil || strings.Contains(err.Error(), "private-token") {
			t.Error("expected a config error without the token")
		}
	}
}

func TestLoadConfig(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		toml          string
		wantErrSubstr string
		check         func(t *testing.T, cfg Config)
	}{
		{
			name:          "empty file applies defaults and requires a repo",
			toml:          "",
			wantErrSubstr: "repo",
			check: func(t *testing.T, cfg Config) {
				t.Helper()
				if cfg.Timezone != "Asia/Shanghai" {
					t.Fatalf("timezone = %q", cfg.Timezone)
				}
				if cfg.WeekStart != "Friday" || cfg.Weekday != time.Friday {
					t.Fatalf("week start = %q weekday %v", cfg.WeekStart, cfg.Weekday)
				}
				home, err := os.UserHomeDir()
				if err != nil {
					t.Fatal(err)
				}
				if cfg.DBPath != filepath.Join(home, ".issuestats", "issuestats.db") {
					t.Fatalf("db path = %q", cfg.DBPath)
				}
				if cfg.Listen != "127.0.0.1:18080" {
					t.Fatalf("listen = %q", cfg.Listen)
				}
				if cfg.Location == nil || cfg.Location.String() != "Asia/Shanghai" {
					t.Fatalf("location = %v", cfg.Location)
				}
			},
		},
		{
			name: "configured GitHub token",
			toml: "github_token = 'ghp_example'\n" + repoQuery("label:bug"),
			check: func(t *testing.T, cfg Config) {
				if cfg.GitHubToken != "ghp_example" {
					t.Error("GitHub token was not loaded")
				}
			},
		},
		{
			name:          "malformed GitHub token",
			toml:          "github_token = 'ghp_invalid token'\n" + repoQuery("label:bug"),
			wantErrSubstr: "github_token",
		},
		{
			name: "group webhook",
			toml: "lark_webhook_url = ' https://open.feishu.cn/open-apis/bot/v2/hook/example '\n" +
				"lark_webhook_secret = ' example-secret '\n" + repoQuery("label:bug"),
			check: func(t *testing.T, cfg Config) {
				if cfg.LarkWebhookURL != "https://open.feishu.cn/open-apis/bot/v2/hook/example" {
					t.Error("webhook URL was not loaded")
				}
				if cfg.LarkWebhookSecret != "example-secret" {
					t.Error("webhook secret was not loaded")
				}
			},
		},
		{
			name:          "malformed webhook stays private",
			toml:          "lark_webhook_url = 'bad%private'\n" + repoQuery("label:bug"),
			wantErrSubstr: "lark_webhook_url",
		},
		{
			name:          "require HTTPS for remote webhook",
			toml:          "lark_webhook_url = 'http://example.com/hook'\n" + repoQuery("label:bug"),
			wantErrSubstr: "https",
		},
		{
			name: "explicit listen address overrides default",
			toml: "listen = '127.0.0.1:8080'\n" + repoQuery("label:type/bug"),
			check: func(t *testing.T, cfg Config) {
				t.Helper()
				if cfg.Listen != "127.0.0.1:8080" {
					t.Fatalf("listen = %q", cfg.Listen)
				}
			},
		},
		{
			name: "tilde db path expands",
			toml: "db_path = \"~/.issuestats/custom.db\"\n[[repo]]\nname = \"owner/name\"\nquery = \"label:type/bug\"\n",
			check: func(t *testing.T, cfg Config) {
				t.Helper()
				home, err := os.UserHomeDir()
				if err != nil {
					t.Fatal(err)
				}
				if cfg.DBPath != filepath.Join(home, ".issuestats", "custom.db") {
					t.Fatalf("db path = %q", cfg.DBPath)
				}
			},
		},
		{
			name: "relative db path stays relative",
			toml: "db_path = \"data/issuestats.db\"\n[[repo]]\nname = \"owner/name\"\nquery = \"label:type/bug\"\n",
			check: func(t *testing.T, cfg Config) {
				t.Helper()
				if cfg.DBPath != "data/issuestats.db" {
					t.Fatalf("db path = %q", cfg.DBPath)
				}
			},
		},
		{
			name: "monday week start",
			toml: `
week_start = "Monday"
[[repo]]
name = "owner/name"
query = "label:type/bug"
`,
			check: func(t *testing.T, cfg Config) {
				t.Helper()
				if cfg.WeekStart != "Monday" || cfg.Weekday != time.Monday {
					t.Fatalf("week start = %q weekday %v", cfg.WeekStart, cfg.Weekday)
				}
			},
		},
		{
			name: "friday week start is canonical",
			toml: `
week_start = "friday"
[[repo]]
name = "owner/name"
query = "label:type/bug"
`,
			check: func(t *testing.T, cfg Config) {
				t.Helper()
				if cfg.WeekStart != "Friday" || cfg.Weekday != time.Friday {
					t.Fatalf("week start = %q weekday %v", cfg.WeekStart, cfg.Weekday)
				}
			},
		},
		{
			name:          "unknown timezone",
			toml:          "timezone = \"Not/AZone\"\n[[repo]]\nname = \"owner/name\"\nquery = \"label:type/bug\"\n",
			wantErrSubstr: "timezone",
		},
		{
			name:          "listen is not host:port",
			toml:          "listen = \"not-an-address\"\n[[repo]]\nname = \"owner/name\"\nquery = \"label:type/bug\"\n",
			wantErrSubstr: "listen",
		},
		{
			name:          "empty query",
			toml:          "[[repo]]\nname = \"owner/name\"\nquery = \"   \"\n",
			wantErrSubstr: "query",
		},
		{
			name:          "repo missing slash",
			toml:          "[[repo]]\nname = \"owner\"\nquery = \"label:type/bug\"\n",
			wantErrSubstr: "name",
		},
		{
			name:          "repo empty left side",
			toml:          "[[repo]]\nname = \"/b\"\nquery = \"label:type/bug\"\n",
			wantErrSubstr: "name",
		},
		{
			name:          "repo empty right side",
			toml:          "[[repo]]\nname = \"a/\"\nquery = \"label:type/bug\"\n",
			wantErrSubstr: "name",
		},
		{
			name:          "repo trailing space",
			toml:          "[[repo]]\nname = \"a/b \"\nquery = \"label:type/bug\"\n",
			wantErrSubstr: "name",
		},
		{
			name:          "repo extra slash",
			toml:          "[[repo]]\nname = \"a/b/c\"\nquery = \"label:type/bug\"\n",
			wantErrSubstr: "name",
		},
		{
			name: "valid repo",
			toml: `
[[repo]]
name = "owner/name"
query = "label:type/bug"
severity_labels = ["minor", "moderate", "major"]
component_labels = ["sql", "storage"]
`,
			check: func(t *testing.T, cfg Config) {
				t.Helper()
				if len(cfg.Repos) != 1 || cfg.Repos[0].Name != "owner/name" || cfg.Repos[0].Query != "label:type/bug" {
					t.Fatalf("repos = %+v", cfg.Repos)
				}
			},
		},
		{name: "rejects is:open", toml: repoQuery("is:open"), wantErrSubstr: "query"},
		{name: "rejects -is:closed", toml: repoQuery("-is:closed"), wantErrSubstr: "query"},
		{name: "rejects created qualifier", toml: repoQuery("(created:2020-01-01..2020-01-02"), wantErrSubstr: "query"},
		{name: "rejects repo qualifier", toml: repoQuery("repo:a/b"), wantErrSubstr: "query"},
		{name: "rejects CLOSED qualifier", toml: repoQuery("CLOSED:"), wantErrSubstr: "query"},
		{name: "allows label closed", toml: repoQuery("label:closed")},
		{name: "allows label created-at", toml: repoQuery("label:created-at")},
		{
			name: "label in both lists",
			toml: `
[[repo]]
name = "owner/name"
query = "label:type/bug"
severity_labels = ["Major"]
component_labels = ["major"]
`,
			wantErrSubstr: "label",
		},
		{
			name: "repeated severity label",
			toml: `
[[repo]]
name = "owner/name"
query = "label:type/bug"
severity_labels = ["major", "Major"]
`,
			wantErrSubstr: "label",
		},
		{
			name: "duplicate repo name",
			toml: `
[[repo]]
name = "owner/name"
query = "label:type/bug"
[[repo]]
name = "owner/name"
query = "label:type/bug"
`,
			wantErrSubstr: "name",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "issuestats.toml")
			if err := os.WriteFile(path, []byte(tt.toml), 0o644); err != nil {
				t.Fatalf("write config: %v", err)
			}
			cfg, err := LoadConfig(path)
			if tt.wantErrSubstr == "" {
				if err != nil {
					t.Fatalf("LoadConfig: %v", err)
				}
			} else if err == nil || !strings.Contains(strings.ToLower(err.Error()), tt.wantErrSubstr) {
				t.Fatalf("LoadConfig error = %v, want substring %q", err, tt.wantErrSubstr)
			}
			if tt.check != nil {
				tt.check(t, cfg)
			}
		})
	}
}

func repoQuery(query string) string {
	return "[[repo]]\nname = \"owner/name\"\nquery = '" + query + "'\n"
}
