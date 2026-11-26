-- 用户可访问的媒体源。空数组表示不限制（可访问全部）。
ALTER TABLE members ADD COLUMN allowed_sources TEXT NOT NULL DEFAULT '[]';
