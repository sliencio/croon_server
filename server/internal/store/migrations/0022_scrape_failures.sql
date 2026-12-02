CREATE TABLE scrape_failures (
    work_id INTEGER NOT NULL REFERENCES works(id) ON DELETE CASCADE,
    track_id INTEGER UNIQUE REFERENCES tracks(id) ON DELETE CASCADE,
    reason TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX scrape_failures_book ON scrape_failures(work_id) WHERE track_id IS NULL;
