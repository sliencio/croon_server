-- 用户手动指定的书籍资料与封面，一键刮削不能覆盖。
-- 位掩码：1 书名 2 作者 4 演播 8 简介 16 封面。
ALTER TABLE works ADD COLUMN metadata_locked INTEGER NOT NULL DEFAULT 0;
