-- 用户从库里删掉的书籍，记下它的相对路径，下次扫描跳过。
-- 只记路径不动文件：真正的音频仍然留在磁盘上，用户随时能恢复。
CREATE TABLE ignored_paths (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    source_id  INTEGER NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
    rel_path   TEXT    NOT NULL,
    created_at TEXT    NOT NULL,
    UNIQUE (source_id, rel_path)
);
