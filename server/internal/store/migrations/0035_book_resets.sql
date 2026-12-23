CREATE TABLE book_resets (
    member_id INTEGER NOT NULL REFERENCES members(id) ON DELETE CASCADE,
    work_id INTEGER NOT NULL REFERENCES works(id) ON DELETE CASCADE,
    reset_at TEXT NOT NULL,
    revision INTEGER NOT NULL,
    PRIMARY KEY (member_id, work_id)
);
CREATE INDEX book_resets_work ON book_resets(work_id);
