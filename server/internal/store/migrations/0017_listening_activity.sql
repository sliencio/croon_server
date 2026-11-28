CREATE TABLE server_identity (
    id TEXT NOT NULL
);
INSERT INTO server_identity (id) VALUES (lower(hex(randomblob(16))));

CREATE TABLE listening_activity (
    member_id INTEGER NOT NULL REFERENCES members(id) ON DELETE CASCADE,
    event_id TEXT NOT NULL,
    track_id INTEGER NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
    started_at TEXT NOT NULL,
    touched_at TEXT NOT NULL,
    listened_ms INTEGER NOT NULL CHECK (listened_ms > 0),
    offset_ms INTEGER NOT NULL CHECK (offset_ms >= 0),
    platform TEXT NOT NULL DEFAULT '',
    device_name TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (member_id, event_id)
);
CREATE INDEX listening_activity_recent ON listening_activity(member_id, touched_at DESC);
CREATE INDEX listening_activity_track ON listening_activity(member_id, track_id);
CREATE INDEX listening_activity_track_fk ON listening_activity(track_id);
