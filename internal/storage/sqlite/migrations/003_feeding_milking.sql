CREATE TABLE feed_plans (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    herd_id INTEGER NOT NULL REFERENCES herds(id) ON DELETE RESTRICT,
    service_date TEXT NOT NULL,
    formula TEXT NOT NULL,
    total_kg REAL NOT NULL CHECK (total_kg > 0),
    status TEXT NOT NULL CHECK (status IN ('draft', 'published', 'completed', 'cancelled')),
    version INTEGER NOT NULL DEFAULT 1,
    created_by INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE(herd_id, service_date)
);
CREATE TABLE feed_allocations (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    feed_plan_id INTEGER NOT NULL REFERENCES feed_plans(id) ON DELETE CASCADE,
    animal_id INTEGER NOT NULL REFERENCES animals(id) ON DELETE RESTRICT,
    allocated_kg REAL NOT NULL CHECK (allocated_kg > 0),
    delivered_kg REAL NOT NULL DEFAULT 0 CHECK (delivered_kg >= 0),
    delivered_at TEXT,
    created_at TEXT NOT NULL,
    UNIQUE(feed_plan_id, animal_id)
);
CREATE INDEX idx_feed_allocations_plan_delivery ON feed_allocations(feed_plan_id, delivered_at);
CREATE TABLE milking_batches (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    herd_id INTEGER NOT NULL REFERENCES herds(id) ON DELETE RESTRICT,
    shift_key TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('planned', 'running', 'completed', 'cancelled')),
    expected_animals INTEGER NOT NULL CHECK (expected_animals > 0),
    recorded_animals INTEGER NOT NULL DEFAULT 0 CHECK (recorded_animals >= 0),
    total_liters REAL NOT NULL DEFAULT 0 CHECK (total_liters >= 0),
    version INTEGER NOT NULL DEFAULT 1,
    started_at TEXT,
    completed_at TEXT,
    created_by INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE(herd_id, shift_key)
);
CREATE TABLE milk_records (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    batch_id INTEGER NOT NULL REFERENCES milking_batches(id) ON DELETE CASCADE,
    animal_id INTEGER NOT NULL REFERENCES animals(id) ON DELETE RESTRICT,
    liters REAL NOT NULL CHECK (liters > 0),
    temperature REAL NOT NULL,
    recorded_by INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    recorded_at TEXT NOT NULL,
    UNIQUE(batch_id, animal_id)
);
CREATE INDEX idx_milk_records_animal_time ON milk_records(animal_id, recorded_at);
