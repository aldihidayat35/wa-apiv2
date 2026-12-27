package main

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/projekgowa/app/internal/config"
	"github.com/projekgowa/app/internal/seed"
)

func main() {
	cfg, err := config.Load("../.env.dev", ".env.dev", ".env")
	if err != nil {
		slog.Error("config error", "err", err)
		os.Exit(1)
	}
	if strings.EqualFold(cfg.AppEnv, "production") {
		slog.Error("refusing to run synthetic seed in production")
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		slog.Error("db connect failed", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	if err := seed.Run(ctx, pool); err != nil {
		slog.Error("seed failed", "err", err)
		os.Exit(1)
	}
	slog.Info("seed completed idempotently")
}
