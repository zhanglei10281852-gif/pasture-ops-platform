CREATE TABLE herds (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL COLLATE NOCASE UNIQUE,
    capacity INTEGER NOT NULL CHECK (capacity > 0),
    occupancy INTEGER NOT NULL DEFAULT 0 CHECK (occupancy >= 0 AND occupancy <= capacity),
    version INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE TABLE animals (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    tag TEXT NOT NULL COLLATE NOCASE UNIQUE,
    name TEXT NOT NULL DEFAULT '',
    herd_id INTEGER NOT NULL REFERENCES herds(id) ON DELETE RESTRICT,
    birth_date TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('active', 'isolated', 'dry', 'sold')),
    version INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX idx_animals_herd_status ON animals(herd_id, status, tag);
CREATE TABLE lactations (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    animal_id INTEGER NOT NULL REFERENCES animals(id) ON DELETE RESTRICT,
    calved_at TEXT NOT NULL,
    dried_at TEXT,
    closed_at TEXT,
    status TEXT NOT NULL CHECK (status IN ('open', 'dry', 'closed')),
    version INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX idx_lactations_one_active ON lactations(animal_id) WHERE status IN ('open', 'dry');
