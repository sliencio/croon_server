-- 内容类型：区分有声书与音乐。
--
-- 归属规则：
--   * 媒体源决定默认类型（sources.content_type）；
--   * 扫描时把源的类型写到作品上（works.content_type），之后可按类型查询；
--   * 管理员可以单独改某部作品的类型（PATCH /works/{id}），
--     改源的类型会把它下面所有作品一起改回源的类型。
--
-- 旧数据：所有已有源和作品一律按有声书处理（默认值即回填）。
-- 音乐库的模型约定：目录 = 专辑（作品），文件 = 歌曲（音轨），
-- 所以音乐源默认 layout = 'dir'；artist 复用 works.author。

ALTER TABLE sources ADD COLUMN content_type TEXT NOT NULL DEFAULT 'audiobook';
ALTER TABLE works   ADD COLUMN content_type TEXT NOT NULL DEFAULT 'audiobook';

CREATE INDEX idx_works_content_type ON works (content_type);
