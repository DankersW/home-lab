package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// ListPresets returns the top-level presets, each with its sub-presets.
func (s *Store) ListPresets(ctx context.Context) ([]Preset, error) {
	presets, err := s.queryPresets(ctx, "TRUE")
	if err != nil {
		return nil, err
	}
	subPresets := make(map[int64][]Preset)
	var topLevel []Preset
	for _, preset := range presets {
		if preset.ParentID == 0 {
			topLevel = append(topLevel, preset)
		} else {
			subPresets[preset.ParentID] = append(subPresets[preset.ParentID], preset)
		}
	}
	for i := range topLevel {
		topLevel[i].SubPresets = subPresets[topLevel[i].ID]
	}
	return topLevel, nil
}

// queryPresets lists presets matching filter, a WHERE clause over alias p,
// with item counts but without items.
func (s *Store) queryPresets(ctx context.Context, filter string, args ...any) ([]Preset, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT p.id, COALESCE(p.parent_id, 0), p.name, p.icon, COUNT(i.id)
		FROM presets p LEFT JOIN preset_items i ON i.preset_id = p.id
		WHERE `+filter+`
		GROUP BY p.id
		ORDER BY p.name COLLATE NOCASE`, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list presets: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var presets []Preset
	for rows.Next() {
		var preset Preset
		if err := rows.Scan(&preset.ID, &preset.ParentID, &preset.Name, &preset.Icon, &preset.ItemCount); err != nil {
			return nil, fmt.Errorf("store: scan preset: %w", err)
		}
		presets = append(presets, preset)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate presets: %w", err)
	}
	return presets, nil
}

func (s *Store) GetPreset(ctx context.Context, id int64) (Preset, error) {
	preset := Preset{ID: id}
	err := s.db.QueryRowContext(ctx, `
		SELECT p.name, p.icon, COALESCE(p.parent_id, 0), COALESCE(parent.name, '')
		FROM presets p LEFT JOIN presets parent ON parent.id = p.parent_id
		WHERE p.id = ?`, id).
		Scan(&preset.Name, &preset.Icon, &preset.ParentID, &preset.ParentName)
	if errors.Is(err, sql.ErrNoRows) {
		return Preset{}, ErrNotFound
	}
	if err != nil {
		return Preset{}, fmt.Errorf("store: get preset %d: %w", id, err)
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+itemColumns+` FROM preset_items WHERE preset_id = ? ORDER BY position, id`, id)
	if err != nil {
		return Preset{}, fmt.Errorf("store: list preset items: %w", err)
	}
	if preset.Items, err = scanItems(rows, false); err != nil {
		return Preset{}, err
	}
	preset.ItemCount = len(preset.Items)
	if preset.SubPresets, err = s.queryPresets(ctx, "p.parent_id = ?", id); err != nil {
		return Preset{}, err
	}
	return preset, nil
}

// CreatePreset adds a top-level preset, or a sub-preset when parentID is set.
func (s *Store) CreatePreset(ctx context.Context, parentID int64, name, icon string) (int64, error) {
	name, err := normalizedName(name, "preset")
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		if parentID != 0 {
			if err := requireTopLevelPreset(ctx, tx, parentID); err != nil {
				return err
			}
		}
		if err := requireUniquePresetName(ctx, tx, parentID, name, 0); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx,
			`INSERT INTO presets (parent_id, name, icon) VALUES (NULLIF(?, 0), ?, ?)`, parentID, name, icon)
		if err != nil {
			return fmt.Errorf("store: insert preset: %w", err)
		}
		if id, err = res.LastInsertId(); err != nil {
			return fmt.Errorf("store: preset id: %w", err)
		}
		return nil
	})
	return id, err
}

func (s *Store) UpdatePreset(ctx context.Context, id int64, name, icon string) error {
	name, err := normalizedName(name, "preset")
	if err != nil {
		return err
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		parentID, err := presetParentID(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := requireUniquePresetName(ctx, tx, parentID, name, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE presets SET name = ?, icon = ? WHERE id = ?`, name, icon, id); err != nil {
			return fmt.Errorf("store: update preset %d: %w", id, err)
		}
		return nil
	})
}

func (s *Store) DeletePreset(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM presets WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete preset %d: %w", id, err)
	}
	return requireRowsAffected(res)
}

func (s *Store) AddPresetItem(ctx context.Context, presetID int64, item Item) error {
	item, err := item.normalized()
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO preset_items (preset_id, name, quantity, person, position)
		SELECT id, ?, ?, ?, (SELECT COALESCE(MAX(position), 0) + 1 FROM preset_items WHERE preset_id = ?)
		FROM presets WHERE id = ?`,
		item.Name, item.Quantity, item.Person, presetID, presetID)
	if err != nil {
		return fmt.Errorf("store: insert preset item: %w", err)
	}
	return requireRowsAffected(res)
}

func (s *Store) DeletePresetItem(ctx context.Context, presetID, itemID int64) error {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM preset_items WHERE id = ? AND preset_id = ?`, itemID, presetID)
	if err != nil {
		return fmt.Errorf("store: delete preset item %d: %w", itemID, err)
	}
	return requireRowsAffected(res)
}

// presetParentID returns the preset's parent, or 0 for a top-level preset.
func presetParentID(ctx context.Context, tx *sql.Tx, id int64) (int64, error) {
	var parentID int64
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(parent_id, 0) FROM presets WHERE id = ?`, id).Scan(&parentID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("store: get preset %d: %w", id, err)
	}
	return parentID, nil
}

func requireTopLevelPreset(ctx context.Context, tx *sql.Tx, id int64) error {
	parentID, err := presetParentID(ctx, tx, id)
	if err != nil {
		return err
	}
	if parentID != 0 {
		return ValidationError{"A sub-preset can't have sub-presets of its own."}
	}
	return nil
}

// requireUniquePresetName rejects a name a sibling preset already uses
// (case-insensitively), so the user gets a message instead of a constraint error.
func requireUniquePresetName(ctx context.Context, tx *sql.Tx, parentID int64, name string, exceptID int64) error {
	var existing string
	err := tx.QueryRowContext(ctx,
		`SELECT name FROM presets WHERE COALESCE(parent_id, 0) = ? AND name = ? AND id != ?`,
		parentID, name, exceptID).Scan(&existing)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("store: check preset name: %w", err)
	}
	return ValidationError{fmt.Sprintf("A preset called %q already exists here.", strings.TrimSpace(existing))}
}
