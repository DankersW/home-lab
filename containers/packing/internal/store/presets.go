package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

func (s *Store) ListPresets(ctx context.Context) ([]Preset, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT p.id, p.name, p.icon, COUNT(i.id)
		FROM presets p LEFT JOIN preset_items i ON i.preset_id = p.id
		GROUP BY p.id
		ORDER BY p.name COLLATE NOCASE`)
	if err != nil {
		return nil, fmt.Errorf("store: list presets: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var presets []Preset
	for rows.Next() {
		var preset Preset
		if err := rows.Scan(&preset.ID, &preset.Name, &preset.Icon, &preset.ItemCount); err != nil {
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
	err := s.db.QueryRowContext(ctx, `SELECT name, icon FROM presets WHERE id = ?`, id).
		Scan(&preset.Name, &preset.Icon)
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
	return preset, nil
}

func (s *Store) CreatePreset(ctx context.Context, name, icon string) (int64, error) {
	name, err := normalizedName(name, "preset")
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		if err := requireUniquePresetName(ctx, tx, name, 0); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO presets (name, icon) VALUES (?, ?)`, name, icon)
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
		if err := requireUniquePresetName(ctx, tx, name, id); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE presets SET name = ?, icon = ? WHERE id = ?`, name, icon, id)
		if err != nil {
			return fmt.Errorf("store: update preset %d: %w", id, err)
		}
		return requireRowsAffected(res)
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

// requireUniquePresetName rejects a name another preset already uses
// (case-insensitively), so the user gets a message instead of a constraint error.
func requireUniquePresetName(ctx context.Context, tx *sql.Tx, name string, exceptID int64) error {
	var existing string
	err := tx.QueryRowContext(ctx,
		`SELECT name FROM presets WHERE name = ? AND id != ?`, name, exceptID).Scan(&existing)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("store: check preset name: %w", err)
	}
	return ValidationError{fmt.Sprintf("A preset called %q already exists.", strings.TrimSpace(existing))}
}
