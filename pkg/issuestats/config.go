package issuestats

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// defaultDBPath is under the user's home directory so a scan is not tied to the
// directory the command was started from.
const defaultDBPath = "~/.issuestats/issuestats.db"

// RepoConfig is one GitHub repository and the labels used to classify its issues.
type RepoConfig struct {
	Name            string   `toml:"name"`
	Query           string   `toml:"query"`
	SeverityLabels  []string `toml:"severity_labels"`
	ComponentLabels []string `toml:"component_labels"`
}

// Config is the issuestats TOML file after defaults and validation.
type Config struct {
	Timezone          string         `toml:"timezone"`
	WeekStart         string         `toml:"week_start"`
	DBPath            string         `toml:"db_path"`
	Listen            string         `toml:"listen"`
	GitHubToken       string         `toml:"github_token" json:"-"`
	LarkWebhookURL    string         `toml:"lark_webhook_url" json:"-"`
	LarkWebhookSecret string         `toml:"lark_webhook_secret" json:"-"`
	Repos             []RepoConfig   `toml:"repo"`
	Location          *time.Location `toml:"-"`
	Weekday           time.Weekday   `toml:"-"`
}

var weekdayByName = map[string]time.Weekday{
	"sunday":    time.Sunday,
	"monday":    time.Monday,
	"tuesday":   time.Tuesday,
	"wednesday": time.Wednesday,
	"thursday":  time.Thursday,
	"friday":    time.Friday,
	"saturday":  time.Saturday,
}

// LoadConfig reads path and applies defaults. Validation errors still return the
// config with defaults filled in so callers can see which values were assumed.
func LoadConfig(path string) (Config, error) {
	var cfg Config
	if _, err := toml.DecodeFile(path, &cfg); err != nil {
		// Parse errors may quote malformed credentials from the input.
		if parse, ok := err.(toml.ParseError); ok {
			return Config{}, fmt.Errorf("decode config: invalid TOML on line %d", parse.Position.Line)
		}
		return Config{}, fmt.Errorf("decode config: %w", err)
	}
	if cfg.GitHubToken != "" && !validToken(cfg.GitHubToken) {
		return Config{}, fmt.Errorf("github_token must contain only visible ASCII characters without spaces")
	}
	if strings.TrimSpace(cfg.Timezone) == "" {
		cfg.Timezone = "Asia/Shanghai"
	}
	if strings.TrimSpace(cfg.WeekStart) == "" {
		cfg.WeekStart = "Friday"
	}
	if strings.TrimSpace(cfg.DBPath) == "" {
		cfg.DBPath = defaultDBPath
	}
	// A leading ~/ is the home directory. The OS does not expand it, so leaving
	// the default as a literal path would create a directory named "~".
	expanded, err := expandHome(cfg.DBPath)
	if err != nil {
		return cfg, err
	}
	cfg.DBPath = expanded
	if strings.TrimSpace(cfg.Listen) == "" {
		cfg.Listen = "127.0.0.1:18080"
	}

	loc, err := time.LoadLocation(cfg.Timezone)
	if err != nil {
		return cfg, fmt.Errorf("timezone %q: %w", cfg.Timezone, err)
	}
	cfg.Location = loc

	weekday, ok := weekdayByName[strings.ToLower(strings.TrimSpace(cfg.WeekStart))]
	if !ok {
		return cfg, fmt.Errorf("week_start %q is not a weekday name", cfg.WeekStart)
	}
	cfg.Weekday = weekday
	cfg.WeekStart = weekday.String()

	if _, _, err := net.SplitHostPort(cfg.Listen); err != nil {
		return cfg, fmt.Errorf("listen %q: %w", cfg.Listen, err)
	}
	cfg.LarkWebhookURL = strings.TrimSpace(cfg.LarkWebhookURL)
	cfg.LarkWebhookSecret = strings.TrimSpace(cfg.LarkWebhookSecret)
	if cfg.LarkWebhookURL != "" {
		if err := validateWebhookURL(cfg.LarkWebhookURL); err != nil {
			return cfg, fmt.Errorf("lark_webhook_url: %w", err)
		}
	}
	if len(cfg.Repos) == 0 {
		return cfg, fmt.Errorf("repo is required")
	}

	seenRepos := map[string]struct{}{}
	for i := range cfg.Repos {
		repo := &cfg.Repos[i]
		repo.Query = strings.TrimSpace(repo.Query)
		if _, ok := seenRepos[repo.Name]; ok {
			return cfg, fmt.Errorf("repo name %q is duplicated", repo.Name)
		}
		seenRepos[repo.Name] = struct{}{}
		if err := validateRepoName(repo.Name); err != nil {
			return cfg, fmt.Errorf("repo name: %w", err)
		}
		if repo.Query == "" {
			return cfg, fmt.Errorf("repo %s query is empty", repo.Name)
		}
		if err := ValidateUserQuery(repo.Query); err != nil {
			return cfg, fmt.Errorf("repo %s query: %w", repo.Name, err)
		}
		if err := validateLabelLists(repo.SeverityLabels, repo.ComponentLabels); err != nil {
			return cfg, fmt.Errorf("repo %s label: %w", repo.Name, err)
		}
	}
	return cfg, nil
}

func expandHome(path string) (string, error) {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("db_path %q: %w", path, err)
	}
	if path == "~" {
		return home, nil
	}
	return filepath.Join(home, path[2:]), nil
}

func validateRepoName(name string) error {
	if strings.ContainsAny(name, " \t\r\n") || strings.Count(name, "/") != 1 {
		return fmt.Errorf("%q must be owner/name", name)
	}
	owner, rest, _ := strings.Cut(name, "/")
	if owner == "" || rest == "" {
		return fmt.Errorf("%q must be owner/name", name)
	}
	return nil
}

// ValidateUserQuery rejects search expressions that already set the repo, state, or date.
// The command adds those qualifiers itself, so a user expression that includes them would
// double-count or hide the closed and created windows.
func ValidateUserQuery(query string) error {
	forbidden := []string{"repo:", "is:open", "is:closed", "created:", "closed:"}
	for _, field := range strings.Fields(query) {
		token := strings.ToLower(strings.TrimLeft(field, "-("))
		for _, prefix := range forbidden {
			if strings.HasPrefix(token, prefix) {
				return fmt.Errorf("contains %s", prefix)
			}
		}
	}
	return nil
}

func validateLabelLists(severity, component []string) error {
	seen := map[string]string{}
	check := func(labels []string, kind string) error {
		for _, label := range labels {
			key := strings.ToLower(strings.TrimSpace(label))
			if key == "" {
				return fmt.Errorf("is empty")
			}
			if prev, ok := seen[key]; ok {
				if prev == kind {
					return fmt.Errorf("%q is repeated", label)
				}
				return fmt.Errorf("%q is listed as both severity and component", label)
			}
			seen[key] = kind
		}
		return nil
	}
	if err := check(severity, "severity"); err != nil {
		return err
	}
	return check(component, "component")
}
