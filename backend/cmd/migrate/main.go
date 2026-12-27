package main

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/projekgowa/app/internal/config"
	"github.com/projekgowa/app/internal/migrate"
)

func main() {
	cfg, err := config.Load("../.env.dev", ".env.dev", ".env")
	if err != nil {
		slog.Error("config error", "err", err)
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

	applied, err := migrate.Run(ctx, pool, cfg.MigrationsDir)
	if err != nil {
		slog.Error("migrate failed", "err", err)
		os.Exit(1)
	}
	if len(applied) == 0 {
		slog.Info("migrations up to date (0 new applied)")
	} else {
		slog.Info("migrations applied", "files", applied)
	}
}
