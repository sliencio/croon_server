-- 增量刮削按「是否尝试过刮削」筛选，需要一个正向标记：
-- 空字符串表示从未尝试，成功或失败都会写上时间。
ALTER TABLE works  ADD COLUMN scraped_at TEXT NOT NULL DEFAULT '';
ALTER TABLE tracks ADD COLUMN scraped_at TEXT NOT NULL DEFAULT '';

-- 回填：已经有刮削成果的作品算作尝试过，避免升级后第一次增量刮削重扫整个库。
UPDATE works
   SET scraped_at = updated_at
 WHERE scraped_at = ''
   AND content_type <> 'music'
   AND (summary <> '' OR IFNULL(cover_path, '') <> '');

UPDATE tracks
   SET scraped_at = (SELECT w.updated_at FROM works w WHERE w.id = tracks.work_id)
 WHERE scraped_at = ''
   AND EXISTS (
        SELECT 1 FROM music_metadata m
         WHERE m.track_id = tracks.id
           AND (m.artist <> '' OR m.album_title <> '' OR IFNULL(m.cover_path, '') <> '')
   );
