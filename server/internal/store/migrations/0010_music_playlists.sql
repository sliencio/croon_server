-- 书单与歌单分开。
--
-- playlists.content_type 决定这张列表装什么：
--   audiobook = 条目是作品（playlist_items，现有表）
--   music     = 条目是音轨（playlist_tracks，新表）
-- 两套表并存，避免同一张表里混放作品和音轨；旧书单默认 audiobook。

ALTER TABLE playlists ADD COLUMN content_type TEXT NOT NULL DEFAULT 'audiobook';

CREATE TABLE playlist_tracks (
    playlist_id INTEGER NOT NULL REFERENCES playlists(id) ON DELETE CASCADE,
    track_id    INTEGER NOT NULL REFERENCES tracks(id)    ON DELETE CASCADE,
    position    INTEGER NOT NULL,
    PRIMARY KEY (playlist_id, track_id)
);

CREATE INDEX idx_playlist_tracks ON playlist_tracks (playlist_id, position);
