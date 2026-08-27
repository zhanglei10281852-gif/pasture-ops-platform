CREATE TABLE health_cases (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    animal_id INTEGER NOT NULL REFERENCES animals(id) ON DELETE RESTRICT,
    summary TEXT NOT NULL,
    severity TEXT NOT NULL CHECK (severity IN ('low', 'moderate', 'high', 'critical')),
    status TEXT NOT NULL CHECK (status IN ('open', 'triaged', 'treating', 'resolved')),
    assigned_vet INTEGER REFERENCES users(id) ON DELETE RESTRICT,
    version INTEGER NOT NULL DEFAULT 1,
    opened_by INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    resolved_at TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX idx_health_cases_animal_status ON health_cases(animal_id, status, severity);
CREATE TABLE treatments (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    health_case_id INTEGER NOT NULL REFERENCES health_cases(id) ON DELETE CASCADE,
    instruction TEXT NOT NULL,
    scheduled_at TEXT NOT NULL,
    completed_at TEXT,
    completed_by INTEGER REFERENCES users(id) ON DELETE RESTRICT,
    outcome TEXT NOT NULL DEFAULT '',
    version INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL
);
CREATE INDEX idx_treatments_case_pending ON treatments(health_case_id, completed_at, scheduled_at);
CREATE TABLE isolation_slots (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    code TEXT NOT NULL COLLATE NOCASE UNIQUE,
    animal_id INTEGER REFERENCES animals(id) ON DELETE RESTRICT,
    assigned_at TEXT,
    released_at TEXT,
    version INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX idx_isolation_one_slot_per_animal ON isolation_slots(animal_id) WHERE animal_id IS NOT NULL;
