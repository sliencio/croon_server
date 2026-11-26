PRAGMA foreign_keys = ON;

CREATE TABLE members (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    handle       TEXT    NOT NULL UNIQUE,
    secret_hash  TEXT    NOT NULL,
    display_name TEXT    NOT NULL DEFAULT '',
    is_admin     INTEGER NOT NULL DEFAULT 0,
    prefs        TEXT    NOT NULL DEFAULT '{}',
    created_at   TEXT    NOT NULL
);

CREATE TABLE sources (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    title      TEXT    NOT NULL,
    kind       TEXT    NOT NULL CHECK (kind IN ('local', 'webdav')),
    root_path  TEXT    NOT NULL,
    config     TEXT    NOT NULL DEFAULT '{}',
    enabled    INTEGER NOT NULL DEFAULT 1,
    scanned_at TEXT,
    created_at TEXT    NOT NULL
);

CREATE TABLE collections (
    id    INTEGER PRIMARY KEY AUTOINCREMENT,
    title TEXT    NOT NULL UNIQUE
);

CREATE TABLE works (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    source_id     INTEGER NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
    rel_path      TEXT    NOT NULL,
    title         TEXT    NOT NULL,
    author        TEXT    NOT NULL DEFAULT '',
    narrator      TEXT    NOT NULL DEFAULT '',
    summary       TEXT    NOT NULL DEFAULT '',
    collection_id INTEGER REFERENCES collections(id) ON DELETE SET NULL,
    cover_path    TEXT,
    accent        TEXT,
    track_count   INTEGER NOT NULL DEFAULT 0,
    total_ms      INTEGER NOT NULL DEFAULT 0,
    created_at    TEXT    NOT NULL,
    updated_at    TEXT    NOT NULL,
    UNIQUE (source_id, rel_path)
);

CREATE TABLE tracks (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    work_id     INTEGER NOT NULL REFERENCES works(id) ON DELETE CASCADE,
    ordinal     INTEGER NOT NULL,
    title       TEXT    NOT NULL,
    file_path   TEXT    NOT NULL,
    byte_size   INTEGER NOT NULL DEFAULT 0,
    duration_ms INTEGER NOT NULL DEFAULT 0,
    UNIQUE (work_id, ordinal)
);

CREATE TABLE labels (
    id   INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT    NOT NULL UNIQUE
);

CREATE TABLE work_labels (
    work_id  INTEGER NOT NULL REFERENCES works(id) ON DELETE CASCADE,
    label_id INTEGER NOT NULL REFERENCES labels(id) ON DELETE CASCADE,
    PRIMARY KEY (work_id, label_id)
);

CREATE TABLE listening (
    member_id  INTEGER NOT NULL REFERENCES members(id) ON DELETE CASCADE,
    work_id    INTEGER NOT NULL REFERENCES works(id) ON DELETE CASCADE,
    track_id   INTEGER REFERENCES tracks(id) ON DELETE SET NULL,
    offset_ms  INTEGER NOT NULL DEFAULT 0,
    revision   INTEGER NOT NULL DEFAULT 1,
    finished   INTEGER NOT NULL DEFAULT 0,
    touched_at TEXT    NOT NULL,
    PRIMARY KEY (member_id, work_id)
);

CREATE INDEX idx_works_source    ON works (source_id);
CREATE INDEX idx_works_title     ON works (title);
CREATE INDEX idx_tracks_work     ON tracks (work_id);
CREATE INDEX idx_listening_member ON listening (member_id, touched_at DESC);
