package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/config"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/httpapi"
	"github.com/projekgowa/app/internal/queue"
	"github.com/projekgowa/app/internal/ws"
)

func main() {
	cfg, err := config.Load("../.env.dev", ".env.dev", ".env")
	if err != nil {
		slog.Error("invalid configuration", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		slog.Error("postgres connect failed", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	if err := pool.Ping(ctx); err != nil {
		slog.Error("postgres ping failed", "err", err)
		os.Exit(1)
	}

	riverClient, err := queue.NewClient(pool)
	if err != nil {
		slog.Error("river init failed", "err", err)
		os.Exit(1)
	}
	if err := riverClient.Start(ctx); err != nil {
		slog.Error("river start failed", "err", err)
		os.Exit(1)
	}
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = riverClient.Stop(sctx)
	}()

	var gw gateway.WhatsAppGateway
	if cfg.GowaMode == "live" {
		gw = gateway.NewLiveGOWAGateway(cfg.GowaBaseURL, cfg.GowaBasicAuth, cfg.GowaDeviceID, cfg.GowaBusinessPhone)
	} else {
		gw = gateway.NewSimulatorGateway(cfg.GowaDeviceID, cfg.GowaBusinessPhone)
	}

	authSvc := auth.NewService(pool, cfg.SessionTTL, cfg.CookieSecure)
	hub := ws.NewHub()
	handler := httpapi.NewServer(cfg, pool, authSvc, gw, hub)
	handler.RecoverPendingDebounceBuffers(ctx)
	handler.StartOwnerCallWatchdog(ctx)

	srv := &http.Server{
		Addr:              cfg.Addr(),
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      90 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		slog.Info("Ping! backend server starting",
			"addr", cfg.Addr(),
			"env", cfg.AppEnv,
			"timezone", cfg.Timezone,
			"simulation_mode", cfg.SimulationMode,
			"gowa_mode", cfg.GowaMode,
			"ai_mode", cfg.AIMode,
			"payment_mode", cfg.PaymentMode,
		)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("http server failed", "err", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down gracefully...")
	shCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shCtx)
}
