-- 封面内容的指纹。图片内容一变哈希就变，客户端据此做永久缓存：
-- 哈希没变，URL 没变，浏览器和客户端都可以直接用本地缓存。
ALTER TABLE works ADD COLUMN cover_hash TEXT NOT NULL DEFAULT '';
ALTER TABLE music_metadata ADD COLUMN cover_hash TEXT NOT NULL DEFAULT '';
