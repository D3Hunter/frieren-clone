package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/D3Hunter/frieren-clone/pkg/issuestats"
	"go.uber.org/zap"
)

func TestRunUsageAndToken(t *testing.T) {
	t.Parallel()
	if code := Run([]string{"nope"}, os.Getenv, zap.NewNop()); code != 2 {
		t.Fatalf("unknown command = %d", code)
	}
	if code := Run([]string{"init", "-not-a-flag"}, os.Getenv, zap.NewNop()); code != 2 {
		t.Fatalf("bad flag = %d", code)
	}

	dir := t.TempDir()
	configPath := filepath.Join(dir, "issuestats.toml")
	body := "db_path = " + quote(filepath.Join(dir, "issuestats.db")) + "\n[[repo]]\nname = \"owner/name\"\nquery = 'label:type/bug'\n"
	if err := os.WriteFile(configPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := Run([]string{"init", "-config", configPath}, func(string) string { return "" }, zap.NewNop()); code != 1 {
		t.Fatalf("missing token = %d", code)
	}
	if _, err := os.Stat(filepath.Join(dir, "issuestats.db")); !os.IsNotExist(err) {
		t.Fatalf("database created without a token: %v", err)
	}
}

func TestRunServeSettingsMismatch(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "issuestats.db")
	store, err := issuestats.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	err = store.Within(ctx, func(tx *issuestats.Tx) error {
		return tx.SaveSettings(ctx, "UTC", "Monday")
	})
	if closeErr := store.Close(); err != nil || closeErr != nil {
		t.Fatalf("seed %v close %v", err, closeErr)
	}
	configPath := filepath.Join(dir, "issuestats.toml")
	body := "timezone = \"Asia/Shanghai\"\nweek_start = \"Friday\"\ndb_path = " + quote(dbPath) + "\nlisten = \"127.0.0.1:0\"\n[[repo]]\nname = \"owner/name\"\nquery = 'label:type/bug'\n"
	if err := os.WriteFile(configPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := Run([]string{"serve", "-config", configPath}, func(string) string { return "" }, zap.NewNop()); code != 1 {
		t.Fatalf("settings mismatch = %d", code)
	}
}

func quote(path string) string {
	return `"` + path + `"`
}
