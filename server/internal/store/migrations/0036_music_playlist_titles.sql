-- 同一用户保留最早的歌单，按歌单创建顺序追加未收录的曲目。
CREATE TEMP TABLE music_duplicates AS
SELECT id, min(id) OVER (PARTITION BY member_id, title) AS target
FROM playlists WHERE content_type = 'music';

WITH additions AS (
 SELECT d.target, t.track_id,
        row_number() OVER (PARTITION BY d.target ORDER BY d.id, t.position, t.track_id) AS seq
 FROM music_duplicates d JOIN playlist_tracks t ON t.playlist_id = d.id
 WHERE d.id <> d.target
), tails AS (
 SELECT playlist_id, max(position) AS last_pos FROM playlist_tracks GROUP BY playlist_id
)
INSERT OR IGNORE INTO playlist_tracks (playlist_id, track_id, position)
SELECT target, track_id, coalesce(last_pos, 0) + seq
FROM additions LEFT JOIN tails ON playlist_id = target ORDER BY target, seq;

DELETE FROM playlists WHERE id IN (SELECT id FROM music_duplicates WHERE id <> target);
DROP TABLE music_duplicates;
CREATE UNIQUE INDEX unique_music_playlist_title ON playlists(member_id, title) WHERE content_type = 'music';
