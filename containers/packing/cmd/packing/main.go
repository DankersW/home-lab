// Command packing serves shared packing lists for trips.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/DankersW/home-lab/containers/packing/internal/store"
	"github.com/DankersW/home-lab/containers/packing/internal/web"
)

type config struct {
	listenAddr  string
	sqlitePath  string
	requireAuth bool
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	if !cfg.requireAuth {
		logger.Warn("REQUIRE_AUTH=false: Cloudflare Access header is not enforced (local development only)")
	}

	ctx := context.Background()
	db, err := store.Open(ctx, cfg.sqlitePath)
	if err != nil {
		return err
	}
	defer func() {
		if err := db.Close(); err != nil {
			logger.Error("close store", "err", err)
		}
	}()

	server, err := web.New(db, logger, cfg.requireAuth)
	if err != nil {
		return fmt.Errorf("build web server: %w", err)
	}
	return serve(&http.Server{
		Addr:              cfg.listenAddr,
		Handler:           server.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}, logger)
}

func loadConfig() (config, error) {
	cfg := config{
		listenAddr:  envOr("LISTEN_ADDR", ":8080"),
		sqlitePath:  envOr("SQLITE_PATH", "./data/packing.db"),
		requireAuth: true,
	}
	if raw := os.Getenv("REQUIRE_AUTH"); raw != "" {
		requireAuth, err := strconv.ParseBool(raw)
		if err != nil {
			return config{}, fmt.Errorf("parse REQUIRE_AUTH %q: %w", raw, err)
		}
		cfg.requireAuth = requireAuth
	}
	return cfg, nil
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func serve(srv *http.Server, logger *slog.Logger) error {
	errCh := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	select {
	case err := <-errCh:
		return err
	case <-stop:
		logger.Info("shutting down")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(ctx)
	}
}
