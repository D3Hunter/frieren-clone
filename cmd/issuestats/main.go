package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/D3Hunter/frieren-clone/pkg/issuestats"
	"github.com/D3Hunter/frieren-clone/pkg/logging"
	"go.uber.org/zap"
)

func main() {
	logger, err := logging.New(logging.Options{Level: "info", Format: "text", OutputPath: "stderr"})
	if err != nil {
		fmt.Fprintf(os.Stderr, "logger: %v\n", err)
		os.Exit(1)
	}
	defer logger.Sync()
	os.Exit(Run(os.Args[1:], os.Getenv, logger))
}

// Run executes one issuestats subcommand and returns the process exit code.
func Run(args []string, getenv func(string) string, logger *zap.Logger) int {
	if logger == nil {
		logger = zap.NewNop()
	}
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: issuestats init|sync|serve [-config path]")
		return 2
	}
	command := args[0]
	switch command {
	case "init", "sync", "serve":
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", command)
		return 2
	}
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	configPath := fs.String("config", "issuestats.toml", "config file")
	rebuild := false
	if command == "sync" {
		fs.BoolVar(&rebuild, "rebuild", false, "scan past weeks again")
	}
	if err := fs.Parse(args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	cfg, err := issuestats.LoadConfig(*configPath)
	if err != nil {
		logger.Error("config", zap.Error(err))
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch command {
	case "serve":
		if err := issuestats.Serve(ctx, cfg, *configPath, logger); err != nil {
			logger.Error("serve", zap.Error(err))
			return 1
		}
		return 0
	case "init", "sync":
		token := getenv("GITHUB_TOKEN")
		if token == "" {
			logger.Error("GITHUB_TOKEN is required")
			return 1
		}
		client := issuestats.NewGitHubClient(token, nil, nil, logger)
		store, err := issuestats.Open(cfg.DBPath)
		if err != nil {
			logger.Error("open database", zap.Error(err))
			return 1
		}
		defer store.Close()
		if command == "init" {
			err = issuestats.Init(ctx, cfg, client, store, time.Now(), logger)
		} else {
			err = issuestats.Sync(ctx, cfg, client, store, time.Now(), rebuild, logger)
		}
		if err != nil {
			logger.Error(command, zap.Error(err))
			return 1
		}
		return 0
	default:
		return 2
	}
}
