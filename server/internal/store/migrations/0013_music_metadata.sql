CREATE TABLE music_metadata (
    track_id INTEGER PRIMARY KEY REFERENCES tracks(id) ON DELETE CASCADE,
    artist TEXT NOT NULL DEFAULT '',
    album_title TEXT NOT NULL DEFAULT '',
    album_artist TEXT NOT NULL DEFAULT '',
    album_key TEXT NOT NULL DEFAULT '',
    lyrics TEXT NOT NULL DEFAULT '',
    cover_path TEXT
);
