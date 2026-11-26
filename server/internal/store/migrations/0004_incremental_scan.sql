-- 增量扫描：给作品存指纹，给音轨存源文件 mtime

ALTER TABLE works  ADD COLUMN scan_stamp   TEXT    NOT NULL DEFAULT '';
ALTER TABLE tracks ADD COLUMN source_mtime INTEGER NOT NULL DEFAULT 0;
