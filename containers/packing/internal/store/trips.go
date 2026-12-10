package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const itemColumns = `id, name, quantity, person, position`

func (s *Store) ListTrips(ctx context.Context) ([]Trip, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT t.id, t.name, t.destination, t.icon, t.start_date, t.end_date,
		       COUNT(i.id), COALESCE(SUM(i.is_packed), 0)
		FROM trips t
		LEFT JOIN sections s ON s.trip_id = t.id
		LEFT JOIN items i ON i.section_id = s.id
		GROUP BY t.id
		ORDER BY t.start_date, t.id`)
	if err != nil {
		return nil, fmt.Errorf("store: list trips: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var trips []Trip
	for rows.Next() {
		var trip Trip
		var start, end string
		if err := rows.Scan(&trip.ID, &trip.Name, &trip.Destination, &trip.Icon, &start, &end,
			&trip.Total, &trip.Packed); err != nil {
			return nil, fmt.Errorf("store: scan trip: %w", err)
		}
		if trip.Start, err = parseDate(start); err != nil {
			return nil, err
		}
		if trip.End, err = parseDate(end); err != nil {
			return nil, err
		}
		trips = append(trips, trip)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate trips: %w", err)
	}
	return trips, nil
}

// GetTrip returns the trip with all its sections and items, in display order.
func (s *Store) GetTrip(ctx context.Context, id int64) (Trip, error) {
	trip := Trip{ID: id}
	var start, end string
	err := s.db.QueryRowContext(ctx,
		`SELECT name, destination, icon, start_date, end_date FROM trips WHERE id = ?`, id).
		Scan(&trip.Name, &trip.Destination, &trip.Icon, &start, &end)
	if errors.Is(err, sql.ErrNoRows) {
		return Trip{}, ErrNotFound
	}
	if err != nil {
		return Trip{}, fmt.Errorf("store: get trip %d: %w", id, err)
	}
	if trip.Start, err = parseDate(start); err != nil {
		return Trip{}, err
	}
	if trip.End, err = parseDate(end); err != nil {
		return Trip{}, err
	}
	if trip.Sections, err = s.listSections(ctx, id); err != nil {
		return Trip{}, err
	}
	for _, section := range trip.Sections {
		trip.Total += len(section.Items)
		trip.Packed += section.Packed()
	}
	return trip, nil
}

func (s *Store) listSections(ctx context.Context, tripID int64) ([]Section, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name FROM sections WHERE trip_id = ? ORDER BY position, id`, tripID)
	if err != nil {
		return nil, fmt.Errorf("store: list sections: %w", err)
	}
	var sections []Section
	indexByID := map[int64]int{}
	for rows.Next() {
		var section Section
		if err := rows.Scan(&section.ID, &section.Name); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("store: scan section: %w", err)
		}
		indexByID[section.ID] = len(sections)
		sections = append(sections, section)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, fmt.Errorf("store: iterate sections: %w", err)
	}

	itemRows, err := s.db.QueryContext(ctx, `
		SELECT i.section_id, i.id, i.name, i.quantity, i.person, i.position, i.is_packed
		FROM items i JOIN sections s ON s.id = i.section_id
		WHERE s.trip_id = ?
		ORDER BY i.position, i.id`, tripID)
	if err != nil {
		return nil, fmt.Errorf("store: list items: %w", err)
	}
	defer func() { _ = itemRows.Close() }()
	for itemRows.Next() {
		var sectionID int64
		var item Item
		if err := itemRows.Scan(&sectionID, &item.ID, &item.Name, &item.Quantity, &item.Person,
			&item.Position, &item.IsPacked); err != nil {
			return nil, fmt.Errorf("store: scan item: %w", err)
		}
		i := indexByID[sectionID]
		sections[i].Items = append(sections[i].Items, item)
	}
	if err := itemRows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate items: %w", err)
	}
	return sections, nil
}

// CreateTrip inserts a trip, optionally copying every section and item of
// sourceTripID (all unpacked), then merges in the given presets.
func (s *Store) CreateTrip(ctx context.Context, in TripInput, sourceTripID int64, presetIDs []int64) (int64, error) {
	in, err := in.normalized()
	if err != nil {
		return 0, err
	}
	var tripID int64
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `
			INSERT INTO trips (name, destination, icon, start_date, end_date, created_at)
			VALUES (?, ?, ?, ?, ?, ?)`,
			in.Name, in.Destination, in.Icon, in.Start.Format(dateLayout), in.End.Format(dateLayout),
			time.Now().UTC().Format(time.RFC3339))
		if err != nil {
			return fmt.Errorf("store: insert trip: %w", err)
		}
		if tripID, err = res.LastInsertId(); err != nil {
			return fmt.Errorf("store: trip id: %w", err)
		}
		if sourceTripID != 0 {
			if err := cloneSections(ctx, tx, sourceTripID, tripID); err != nil {
				return err
			}
		}
		return importPresets(ctx, tx, tripID, presetIDs)
	})
	return tripID, err
}

func cloneSections(ctx context.Context, tx *sql.Tx, fromTripID, toTripID int64) error {
	if err := requireTrip(ctx, tx, fromTripID); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx,
		`SELECT id, name, position FROM sections WHERE trip_id = ? ORDER BY position, id`, fromTripID)
	if err != nil {
		return fmt.Errorf("store: list source sections: %w", err)
	}
	type sourceSection struct {
		id       int64
		name     string
		position int
	}
	var sources []sourceSection
	for rows.Next() {
		var src sourceSection
		if err := rows.Scan(&src.id, &src.name, &src.position); err != nil {
			_ = rows.Close()
			return fmt.Errorf("store: scan source section: %w", err)
		}
		sources = append(sources, src)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return fmt.Errorf("store: iterate source sections: %w", err)
	}

	for _, src := range sources {
		res, err := tx.ExecContext(ctx,
			`INSERT INTO sections (trip_id, name, position) VALUES (?, ?, ?)`, toTripID, src.name, src.position)
		if err != nil {
			return fmt.Errorf("store: clone section: %w", err)
		}
		sectionID, err := res.LastInsertId()
		if err != nil {
			return fmt.Errorf("store: cloned section id: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO items (section_id, name, quantity, person, is_packed, position)
			SELECT ?, name, quantity, person, 0, position FROM items WHERE section_id = ?`,
			sectionID, src.id); err != nil {
			return fmt.Errorf("store: clone items: %w", err)
		}
	}
	return nil
}

func (s *Store) UpdateTrip(ctx context.Context, id int64, in TripInput) error {
	in, err := in.normalized()
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE trips SET name = ?, destination = ?, icon = ?, start_date = ?, end_date = ?
		WHERE id = ?`,
		in.Name, in.Destination, in.Icon, in.Start.Format(dateLayout), in.End.Format(dateLayout), id)
	if err != nil {
		return fmt.Errorf("store: update trip %d: %w", id, err)
	}
	return requireRowsAffected(res)
}

func (s *Store) DeleteTrip(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM trips WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete trip %d: %w", id, err)
	}
	return requireRowsAffected(res)
}

// ImportPresets merges each preset into the trip section that carries the
// preset's name (created if missing), skipping items already in that section.
// A sub-preset brings its parent along and merges into the parent's section.
func (s *Store) ImportPresets(ctx context.Context, tripID int64, presetIDs []int64) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if err := requireTrip(ctx, tx, tripID); err != nil {
			return err
		}
		return importPresets(ctx, tx, tripID, presetIDs)
	})
}

// importPresets imports each preset once, a parent always before its
// sub-presets so the parent's items lead the section.
func importPresets(ctx context.Context, tx *sql.Tx, tripID int64, presetIDs []int64) error {
	imported := make(map[int64]bool, len(presetIDs))
	for _, presetID := range presetIDs {
		parentID, err := presetParentID(ctx, tx, presetID)
		if err != nil {
			return err
		}
		for _, id := range []int64{parentID, presetID} {
			if id == 0 || imported[id] {
				continue
			}
			imported[id] = true
			if err := importPreset(ctx, tx, tripID, id); err != nil {
				return err
			}
		}
	}
	return nil
}

func importPreset(ctx context.Context, tx *sql.Tx, tripID, presetID int64) error {
	var sectionName string
	err := tx.QueryRowContext(ctx, `
		SELECT COALESCE(parent.name, p.name)
		FROM presets p LEFT JOIN presets parent ON parent.id = p.parent_id
		WHERE p.id = ?`, presetID).Scan(&sectionName)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("store: get preset %d: %w", presetID, err)
	}
	sectionID, err := ensureSection(ctx, tx, tripID, sectionName)
	if err != nil {
		return err
	}

	existingRows, err := tx.QueryContext(ctx,
		`SELECT `+itemColumns+` FROM items WHERE section_id = ?`, sectionID)
	if err != nil {
		return fmt.Errorf("store: list section items: %w", err)
	}
	existing, err := scanItems(existingRows, false)
	if err != nil {
		return err
	}
	seen := make(map[string]bool, len(existing))
	for _, item := range existing {
		seen[itemKey(item.Name, item.Person)] = true
	}

	presetRows, err := tx.QueryContext(ctx,
		`SELECT `+itemColumns+` FROM preset_items WHERE preset_id = ? ORDER BY position, id`, presetID)
	if err != nil {
		return fmt.Errorf("store: list preset items: %w", err)
	}
	presetItems, err := scanItems(presetRows, false)
	if err != nil {
		return err
	}

	position, err := nextItemPosition(ctx, tx, sectionID)
	if err != nil {
		return err
	}
	for _, item := range presetItems {
		key := itemKey(item.Name, item.Person)
		if seen[key] {
			continue
		}
		seen[key] = true
		item.Position = position
		item.IsPacked = false
		if err := insertItem(ctx, tx, sectionID, item); err != nil {
			return err
		}
		position++
	}
	return nil
}

// AddSection returns the id of the trip's section with this name, creating it
// if needed.
func (s *Store) AddSection(ctx context.Context, tripID int64, name string) (int64, error) {
	name, err := normalizedName(name, "section")
	if err != nil {
		return 0, err
	}
	var sectionID int64
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		if err := requireTrip(ctx, tx, tripID); err != nil {
			return err
		}
		sectionID, err = ensureSection(ctx, tx, tripID, name)
		return err
	})
	return sectionID, err
}

func (s *Store) DeleteSection(ctx context.Context, tripID, sectionID int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sections WHERE id = ? AND trip_id = ?`, sectionID, tripID)
	if err != nil {
		return fmt.Errorf("store: delete section %d: %w", sectionID, err)
	}
	return requireRowsAffected(res)
}

// AddItem appends an item to a trip section, or inserts it at item.Position
// when set (used to undo a delete).
func (s *Store) AddItem(ctx context.Context, tripID, sectionID int64, item Item) error {
	item, err := item.normalized()
	if err != nil {
		return err
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		var found int
		err := tx.QueryRowContext(ctx,
			`SELECT 1 FROM sections WHERE id = ? AND trip_id = ?`, sectionID, tripID).Scan(&found)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("store: check section %d: %w", sectionID, err)
		}
		if item.Position <= 0 {
			if item.Position, err = nextItemPosition(ctx, tx, sectionID); err != nil {
				return err
			}
		}
		return insertItem(ctx, tx, sectionID, item)
	})
}

// SetPacked stores the desired state rather than flipping it, so two people
// tapping the same item at once both end up with what they asked for.
func (s *Store) SetPacked(ctx context.Context, tripID, itemID int64, isPacked bool) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE items SET is_packed = ?
		WHERE id = ? AND section_id IN (SELECT id FROM sections WHERE trip_id = ?)`,
		isPacked, itemID, tripID)
	if err != nil {
		return fmt.Errorf("store: set packed %d: %w", itemID, err)
	}
	return requireRowsAffected(res)
}

// DeleteItem removes an item and returns it with its section id, so the caller
// can offer an undo.
func (s *Store) DeleteItem(ctx context.Context, tripID, itemID int64) (sectionID int64, item Item, err error) {
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `
			SELECT i.section_id, i.id, i.name, i.quantity, i.person, i.position, i.is_packed
			FROM items i JOIN sections s ON s.id = i.section_id
			WHERE i.id = ? AND s.trip_id = ?`, itemID, tripID).
			Scan(&sectionID, &item.ID, &item.Name, &item.Quantity, &item.Person, &item.Position, &item.IsPacked)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("store: get item %d: %w", itemID, err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM items WHERE id = ?`, itemID); err != nil {
			return fmt.Errorf("store: delete item %d: %w", itemID, err)
		}
		return nil
	})
	return sectionID, item, err
}

// People lists every person name used on trip or preset items, for autocomplete.
func (s *Store) People(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT person FROM items WHERE person != ''
		UNION
		SELECT person FROM preset_items WHERE person != ''
		ORDER BY 1 COLLATE NOCASE`)
	if err != nil {
		return nil, fmt.Errorf("store: list people: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var people []string
	for rows.Next() {
		var person string
		if err := rows.Scan(&person); err != nil {
			return nil, fmt.Errorf("store: scan person: %w", err)
		}
		people = append(people, person)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate people: %w", err)
	}
	return people, nil
}

func requireTrip(ctx context.Context, tx *sql.Tx, tripID int64) error {
	var found int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM trips WHERE id = ?`, tripID).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("store: check trip %d: %w", tripID, err)
	}
	return nil
}

// ensureSection matches names case-insensitively (the column is COLLATE NOCASE).
func ensureSection(ctx context.Context, tx *sql.Tx, tripID int64, name string) (int64, error) {
	var sectionID int64
	err := tx.QueryRowContext(ctx,
		`SELECT id FROM sections WHERE trip_id = ? AND name = ?`, tripID, name).Scan(&sectionID)
	if err == nil {
		return sectionID, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("store: find section %q: %w", name, err)
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO sections (trip_id, name, position)
		VALUES (?, ?, (SELECT COALESCE(MAX(position), 0) + 1 FROM sections WHERE trip_id = ?))`,
		tripID, name, tripID)
	if err != nil {
		return 0, fmt.Errorf("store: insert section %q: %w", name, err)
	}
	if sectionID, err = res.LastInsertId(); err != nil {
		return 0, fmt.Errorf("store: section id: %w", err)
	}
	return sectionID, nil
}

func nextItemPosition(ctx context.Context, tx *sql.Tx, sectionID int64) (int, error) {
	var position int
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(position), 0) + 1 FROM items WHERE section_id = ?`, sectionID).
		Scan(&position); err != nil {
		return 0, fmt.Errorf("store: next item position: %w", err)
	}
	return position, nil
}

func insertItem(ctx context.Context, tx *sql.Tx, sectionID int64, item Item) error {
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO items (section_id, name, quantity, person, is_packed, position)
		VALUES (?, ?, ?, ?, ?, ?)`,
		sectionID, item.Name, item.Quantity, item.Person, item.IsPacked, item.Position); err != nil {
		return fmt.Errorf("store: insert item: %w", err)
	}
	return nil
}
