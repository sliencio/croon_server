-- M2：多用户、收藏、书签、已读标记

CREATE TABLE favorites (
    member_id  INTEGER NOT NULL REFERENCES members(id) ON DELETE CASCADE,
    work_id    INTEGER NOT NULL REFERENCES works(id)    ON DELETE CASCADE,
    created_at TEXT    NOT NULL,
    PRIMARY KEY (member_id, work_id)
);

CREATE TABLE bookmarks (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    member_id  INTEGER NOT NULL REFERENCES members(id) ON DELETE CASCADE,
    work_id    INTEGER NOT NULL REFERENCES works(id)   ON DELETE CASCADE,
    track_id   INTEGER REFERENCES tracks(id) ON DELETE SET NULL,
    offset_ms  INTEGER NOT NULL DEFAULT 0,
    note       TEXT    NOT NULL DEFAULT '',
    created_at TEXT    NOT NULL
);

CREATE TABLE read_marks (
    member_id INTEGER NOT NULL REFERENCES members(id) ON DELETE CASCADE,
    track_id  INTEGER NOT NULL REFERENCES tracks(id)  ON DELETE CASCADE,
    read_at   TEXT    NOT NULL,
    PRIMARY KEY (member_id, track_id)
);

CREATE INDEX idx_favorites_member ON favorites (member_id, created_at DESC);
CREATE INDEX idx_bookmarks_work    ON bookmarks (work_id, created_at DESC);
CREATE INDEX idx_bookmarks_member  ON bookmarks (member_id, created_at DESC);
