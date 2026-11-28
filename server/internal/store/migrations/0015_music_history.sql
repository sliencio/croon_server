CREATE TABLE music_history (
    member_id INTEGER NOT NULL REFERENCES members(id) ON DELETE CASCADE,
    track_id INTEGER NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
    offset_ms INTEGER NOT NULL,
    touched_at TEXT NOT NULL,
    PRIMARY KEY (member_id, track_id)
);
CREATE INDEX music_history_recent ON music_history(member_id, touched_at DESC);

INSERT INTO music_history (member_id, track_id, offset_ms, touched_at)
SELECT l.member_id, t.id, l.offset_ms, substr(l.touched_at, 1, 19) || '.000000000Z' FROM listening l
JOIN tracks t ON t.id = l.track_id AND t.work_id = l.work_id
JOIN works w ON w.id = l.work_id WHERE w.content_type = 'music';
