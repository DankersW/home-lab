// Package backup keeps dated snapshots of the packing database, taking a new
// one only when the content changed since the previous run.
package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/DankersW/home-lab/containers/packing/internal/store"
)

const (
	snapshotPrefix = "packing-"
	snapshotSuffix = ".db"
	lastHashFile   = "last.sha"
)

type Config struct {
	SQLitePath string
	Dir        string
	RetainDays int // snapshots older than this are pruned; 0 keeps everything
}

// Run performs one backup cycle and reports whether a new snapshot was kept.
func Run(ctx context.Context, cfg Config, logger *slog.Logger) (bool, error) {
	if err := os.MkdirAll(cfg.Dir, 0o755); err != nil {
		return false, fmt.Errorf("backup: create dir %q: %w", cfg.Dir, err)
	}

	tmp := filepath.Join(cfg.Dir, ".snapshot.tmp")
	if err := os.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("backup: clear stale snapshot: %w", err)
	}
	if err := store.Snapshot(ctx, cfg.SQLitePath, tmp); err != nil {
		return false, err
	}
	defer func() {
		if err := os.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
			logger.Warn("backup: remove temp snapshot", "err", err)
		}
	}()

	hash, err := sha256File(tmp)
	if err != nil {
		return false, err
	}
	lastHashPath := filepath.Join(cfg.Dir, lastHashFile)
	previous, err := os.ReadFile(lastHashPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("backup: read %s: %w", lastHashFile, err)
	}
	if strings.TrimSpace(string(previous)) == hash {
		logger.Info("backup: no change since last run; skipping")
		return false, nil
	}

	name := snapshotPrefix + time.Now().UTC().Format("20060102T150405Z") + snapshotSuffix
	if err := os.Rename(tmp, filepath.Join(cfg.Dir, name)); err != nil {
		return false, fmt.Errorf("backup: keep snapshot: %w", err)
	}
	if err := os.WriteFile(lastHashPath, []byte(hash), 0o644); err != nil {
		return false, fmt.Errorf("backup: write %s: %w", lastHashFile, err)
	}

	// Pruning only follows a fresh snapshot, so the newest backup always survives.
	pruned, err := prune(cfg.Dir, cfg.RetainDays, time.Now())
	if err != nil {
		return false, err
	}
	logger.Info("backup: complete", "snapshot", name, "snapshots_pruned", pruned)
	return true, nil
}

func prune(dir string, retainDays int, now time.Time) (int, error) {
	if retainDays <= 0 {
		return 0, nil
	}
	cutoff := now.Add(-time.Duration(retainDays) * 24 * time.Hour)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, fmt.Errorf("backup: read dir: %w", err)
	}
	pruned := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, snapshotPrefix) || !strings.HasSuffix(name, snapshotSuffix) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return pruned, fmt.Errorf("backup: stat %q: %w", name, err)
		}
		if info.ModTime().After(cutoff) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			return pruned, fmt.Errorf("backup: prune %q: %w", name, err)
		}
		pruned++
	}
	return pruned, nil
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("backup: open %q: %w", path, err)
	}
	hash := sha256.New()
	_, copyErr := io.Copy(hash, f)
	if err := errors.Join(copyErr, f.Close()); err != nil {
		return "", fmt.Errorf("backup: hash %q: %w", path, err)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
