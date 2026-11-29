ALTER TABLE works ADD COLUMN series_order REAL;
ALTER TABLE works ADD COLUMN local_metadata_locked INTEGER NOT NULL DEFAULT 0;

CREATE TABLE maintenance_jobs (
    key TEXT PRIMARY KEY NOT NULL,
    interval_minutes INTEGER NOT NULL DEFAULT 0,
    keep_count INTEGER NOT NULL DEFAULT 7,
    last_attempt TEXT NOT NULL DEFAULT '',
    last_success TEXT NOT NULL DEFAULT '',
    last_error TEXT NOT NULL DEFAULT ''
);

CREATE TABLE ebook_progress (
    member_id INTEGER NOT NULL REFERENCES members(id) ON DELETE CASCADE,
    work_id INTEGER NOT NULL REFERENCES works(id) ON DELETE CASCADE,
    file TEXT NOT NULL,
    page INTEGER NOT NULL CHECK(page > 0),
    PRIMARY KEY (member_id, work_id, file)
);

CREATE TABLE podcast_feeds (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    owner_id INTEGER NOT NULL REFERENCES members(id) ON DELETE CASCADE,
    url TEXT NOT NULL,
    title TEXT NOT NULL,
    interval_minutes INTEGER NOT NULL DEFAULT 0,
    keep_count INTEGER NOT NULL DEFAULT 10,
    last_check TEXT NOT NULL DEFAULT '',
    last_error TEXT NOT NULL DEFAULT '',
    UNIQUE (owner_id, url)
);

CREATE TABLE podcast_episodes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    feed_id INTEGER NOT NULL REFERENCES podcast_feeds(id) ON DELETE CASCADE,
    guid TEXT NOT NULL,
    title TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    published TEXT NOT NULL DEFAULT '',
    audio_url TEXT NOT NULL,
    downloaded INTEGER NOT NULL DEFAULT 0,
    audio_type TEXT NOT NULL DEFAULT '',
    queued_at INTEGER NOT NULL DEFAULT 0,
    offset_seconds INTEGER NOT NULL DEFAULT 0,
    UNIQUE (feed_id, guid)
);
