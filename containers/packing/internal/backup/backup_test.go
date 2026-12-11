package backup_test

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DankersW/home-lab/containers/packing/internal/backup"
	"github.com/DankersW/home-lab/containers/packing/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func snapshots(t *testing.T, dir string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "packing-*.db"))
	require.NoError(t, err)
	return matches
}

func TestRunIsChangeGatedAndPrunes(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	dbPath := filepath.Join(t.TempDir(), "packing.db")
	s, err := store.Open(ctx, dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, s.Close()) })
	cfg := backup.Config{SQLitePath: dbPath, Dir: t.TempDir(), RetainDays: 30}

	stale := filepath.Join(cfg.Dir, "packing-20200101T000000Z.db")
	require.NoError(t, os.WriteFile(stale, []byte("old"), 0o644))
	longAgo := time.Now().AddDate(0, 0, -31)
	require.NoError(t, os.Chtimes(stale, longAgo, longAgo))

	taken, err := backup.Run(ctx, cfg, logger)
	require.NoError(t, err)
	assert.True(t, taken, "first run takes a snapshot")
	assert.NoFileExists(t, stale, "snapshots past retention are pruned")
	require.Len(t, snapshots(t, cfg.Dir), 1)

	taken, err = backup.Run(ctx, cfg, logger)
	require.NoError(t, err)
	assert.False(t, taken, "unchanged database is skipped")

	_, err = s.CreatePreset(ctx, 0, "Camping", "tent")
	require.NoError(t, err)
	time.Sleep(time.Second) // snapshot names have second resolution
	taken, err = backup.Run(ctx, cfg, logger)
	require.NoError(t, err)
	assert.True(t, taken, "changed database is snapshotted")
	assert.Len(t, snapshots(t, cfg.Dir), 2)

	restored, err := store.Open(ctx, snapshots(t, cfg.Dir)[1])
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, restored.Close()) })
	presets, err := restored.ListPresets(ctx)
	require.NoError(t, err)
	require.Len(t, presets, 1, "snapshot is a usable database with the new preset")
	assert.Equal(t, "Camping", presets[0].Name)
}

func TestRunFailsWithoutDatabase(t *testing.T) {
	cfg := backup.Config{SQLitePath: filepath.Join(t.TempDir(), "missing.db"), Dir: t.TempDir()}
	_, err := backup.Run(context.Background(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	assert.ErrorIs(t, err, os.ErrNotExist)
	assert.NoFileExists(t, cfg.SQLitePath, "a missing database must not be created")
}
