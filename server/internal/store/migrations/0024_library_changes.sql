-- 媒体库变更日志。客户端凭 seq 增量拉取，删除也有记录，
-- 这样作品或音轨被移除时，客端的封面缓存和离线文件才能跟着失效。
CREATE TABLE library_changes (
    seq        INTEGER PRIMARY KEY AUTOINCREMENT,
    entity     TEXT    NOT NULL,              -- work | track
    entity_id  INTEGER NOT NULL,
    work_id    INTEGER NOT NULL DEFAULT 0,
    source_id  INTEGER NOT NULL DEFAULT 0,
    kind       TEXT    NOT NULL,              -- upsert | delete
    cover_hash TEXT    NOT NULL DEFAULT '',
    changed_at TEXT    NOT NULL
);
CREATE INDEX library_changes_seq ON library_changes(seq);
