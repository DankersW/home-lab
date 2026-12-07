package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
)

// Snapshot writes a consistent copy of the database at srcPath to destPath
// using VACUUM INTO, which is safe while the server is writing.
func Snapshot(ctx context.Context, srcPath, destPath string) error {
	// Opening a missing file would silently create an empty database.
	if _, err := os.Stat(srcPath); err != nil {
		return fmt.Errorf("store: snapshot source: %w", err)
	}
	db, err := sql.Open("sqlite", fmt.Sprintf("file:%s?_pragma=busy_timeout(10000)", srcPath))
	if err != nil {
		return fmt.Errorf("store: open for snapshot: %w", err)
	}
	// VACUUM INTO takes no bound parameters; the path is ours, not user input.
	stmt := "VACUUM INTO '" + strings.ReplaceAll(destPath, "'", "''") + "'"
	if _, err := db.ExecContext(ctx, stmt); err != nil {
		return errors.Join(fmt.Errorf("store: vacuum into %q: %w", destPath, err), db.Close())
	}
	if err := db.Close(); err != nil {
		return fmt.Errorf("store: close after snapshot: %w", err)
	}
	return nil
}
