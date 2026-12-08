// Package cmd starts the reloader.
package cmd

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/neticdk/inotifywait-reloader/internal/config"
	"github.com/neticdk/inotifywait-reloader/internal/reload"
	"github.com/neticdk/inotifywait-reloader/internal/watch"
)

// procDir is where the kernel shows the processes of the pod.
const procDir = "/proc"

// Execute runs the reloader until it receives SIGINT or SIGTERM, and returns
// the exit code.
func Execute(version string) int {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, logger, version); err != nil {
		logger.ErrorContext(ctx, "exiting", "error", err)
		return 1
	}
	return 0
}

func run(ctx context.Context, logger *slog.Logger, version string) error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return fmt.Errorf("configuration: %w", err)
	}

	var reloader func(context.Context) error
	switch cfg.Method {
	case config.MethodHTTP:
		reloader = reload.HTTP(logger, cfg.HTTP)
	case config.MethodSIGHUP:
		if err := reload.CheckSharedProcessNamespace(procDir); err != nil {
			return err
		}
		reloader = reload.SIGHUP(logger, procDir, cfg.ServicePattern)
	}

	logger.InfoContext(ctx, "starting", "version", version, "method", cfg.Method, "paths", cfg.WatchPaths)
	return watch.Run(ctx, logger, cfg.WatchPaths, watch.Debounce, reloader)
}
