// Command backup snapshots the packing database. It ships in the same image as
// the server:
//
//	docker compose run --rm -v /backups/packing:/backup packing /usr/local/bin/backup
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strconv"

	"github.com/DankersW/home-lab/containers/packing/internal/backup"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := loadConfig()
	if err != nil {
		logger.Error("config", "err", err)
		os.Exit(1)
	}
	if _, err := backup.Run(context.Background(), cfg, logger); err != nil {
		logger.Error("backup failed", "err", err)
		os.Exit(1)
	}
}

func loadConfig() (backup.Config, error) {
	cfg := backup.Config{
		SQLitePath: envOr("SQLITE_PATH", "./data/packing.db"),
		Dir:        envOr("BACKUP_DIR", "/backup"),
		RetainDays: 30,
	}
	if raw := os.Getenv("RETAIN_DAYS"); raw != "" {
		days, err := strconv.Atoi(raw)
		if err != nil {
			return backup.Config{}, fmt.Errorf("parse RETAIN_DAYS %q: %w", raw, err)
		}
		cfg.RetainDays = days
	}
	return cfg, nil
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
