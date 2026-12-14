ALTER TABLE maintenance_jobs ADD COLUMN auto_scrape INTEGER NOT NULL DEFAULT 0;

-- 扫描事务仅记录实际变化。更新同一目标时生成新编号，旧任务无法清除后来的变化。
CREATE TABLE pending_scrapes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    work_id INTEGER NOT NULL REFERENCES works(id) ON DELETE CASCADE,
    track_id INTEGER REFERENCES tracks(id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX pending_scrapes_target ON pending_scrapes(work_id, IFNULL(track_id, 0));
CREATE INDEX pending_scrapes_track ON pending_scrapes(track_id);

CREATE TRIGGER clear_disabled_scrapes AFTER UPDATE ON maintenance_jobs
WHEN OLD.auto_scrape = 1 AND NEW.auto_scrape = 0
BEGIN
    DELETE FROM pending_scrapes WHERE work_id IN (SELECT id FROM works WHERE 'scan:' || source_id = NEW.key);
END;
