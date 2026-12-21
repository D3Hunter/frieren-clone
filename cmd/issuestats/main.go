package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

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
	code := Run(os.Args[1:], logger)
	_ = logger.Sync()
	os.Exit(code)
}

// Run starts the issue stats service and returns the process exit code.
func Run(args []string, logger *zap.Logger) int {
	if logger == nil {
		logger = zap.NewNop()
	}
	const usage = "usage: issuestats serve [-config path]"
	if len(args) == 0 || args[0] != "serve" {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	configPath := fs.String("config", "issuestats.toml", "config file")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	cfg, err := issuestats.LoadConfig(*configPath)
	if err != nil {
		logger.Error("config", zap.Error(err))
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := issuestats.Serve(ctx, cfg, *configPath, logger); err != nil {
		logger.Error("serve", zap.Error(err))
		return 1
	}
	return 0
}
