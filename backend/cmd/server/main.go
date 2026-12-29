package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	_ "time/tzdata" // embed timezone data for Europe/Berlin

	"github.com/verspaetungsbegleiter/backend/internal/app"
	"github.com/verspaetungsbegleiter/backend/internal/config"
	_ "github.com/verspaetungsbegleiter/backend/internal/metrics" // register Prometheus metrics
)

func main() {
	cfg := config.Load()
	logger := app.NewLogger(cfg.LogLevel)
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	if err := app.Run(ctx, cfg, logger); err != nil {
		logger.Error("server exited with error", "error", err)
		os.Exit(1)
	}
}
