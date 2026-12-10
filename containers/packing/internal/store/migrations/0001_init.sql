CREATE TABLE trips (
    id          INTEGER PRIMARY KEY,
    name        TEXT    NOT NULL,
    destination TEXT    NOT NULL DEFAULT '',
    icon        TEXT    NOT NULL,
    start_date  TEXT    NOT NULL, -- YYYY-MM-DD
    end_date    TEXT    NOT NULL, -- YYYY-MM-DD
    created_at  TEXT    NOT NULL
);

-- Section names are unique per trip, case-insensitively: importing a preset
-- merges into the section that carries its name.
CREATE TABLE sections (
    id       INTEGER PRIMARY KEY,
    trip_id  INTEGER NOT NULL REFERENCES trips (id) ON DELETE CASCADE,
    name     TEXT    NOT NULL COLLATE NOCASE,
    position INTEGER NOT NULL,
    UNIQUE (trip_id, name)
);

-- quantity 0 and person '' mean "not specified".
CREATE TABLE items (
    id         INTEGER PRIMARY KEY,
    section_id INTEGER NOT NULL REFERENCES sections (id) ON DELETE CASCADE,
    name       TEXT    NOT NULL,
    quantity   INTEGER NOT NULL DEFAULT 0,
    person     TEXT    NOT NULL DEFAULT '',
    is_packed  INTEGER NOT NULL DEFAULT 0,
    position   INTEGER NOT NULL
);

CREATE INDEX items_section_id ON items (section_id);

-- Presets nest one level deep: a sub-preset (parent_id set) is always added to
-- trips together with its parent. Names are unique among siblings.
CREATE TABLE presets (
    id        INTEGER PRIMARY KEY,
    parent_id INTEGER REFERENCES presets (id) ON DELETE CASCADE,
    name      TEXT    NOT NULL COLLATE NOCASE,
    icon      TEXT    NOT NULL
);

CREATE INDEX presets_parent_id ON presets (parent_id);
CREATE UNIQUE INDEX presets_sibling_name ON presets (COALESCE(parent_id, 0), name);

CREATE TABLE preset_items (
    id        INTEGER PRIMARY KEY,
    preset_id INTEGER NOT NULL REFERENCES presets (id) ON DELETE CASCADE,
    name      TEXT    NOT NULL,
    quantity  INTEGER NOT NULL DEFAULT 0,
    person    TEXT    NOT NULL DEFAULT '',
    position  INTEGER NOT NULL
);

CREATE INDEX preset_items_preset_id ON preset_items (preset_id);
