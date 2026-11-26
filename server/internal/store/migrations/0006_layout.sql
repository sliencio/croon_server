-- 作品切分方式 + 内容类型
-- layout: dir = 每个含音频的目录各算一部；book = 源根下的一级目录各算一部
-- media:  ''  普通音频目录；strm 以 .strm 指针为主
--
-- 注意：kind 上有 CHECK (kind IN ('local','webdav'))，SQLite 改不了 CHECK，
-- 重建表又会因外键级联把作品删光，所以 STRM 不新增 kind 值，
-- 而是用 kind='local' + media='strm' 表示。

ALTER TABLE sources ADD COLUMN layout TEXT NOT NULL DEFAULT 'book';
ALTER TABLE sources ADD COLUMN media  TEXT NOT NULL DEFAULT '';
