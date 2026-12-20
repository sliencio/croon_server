CREATE TABLE book_playback (
    member_id INTEGER NOT NULL REFERENCES members(id) ON DELETE CASCADE,
    work_id INTEGER NOT NULL REFERENCES works(id) ON DELETE CASCADE,
    speed REAL,
    intro INTEGER,
    outro INTEGER,
    rewind INTEGER,
    forward INTEGER,
    PRIMARY KEY (member_id, work_id)
);
