-- 刮削插件分两种：
--   http  独立进程/服务，服务端 POST {base_url}/scrape
--   wasm  进程内沙箱执行，服务端调用插件导出的 scrape 函数
ALTER TABLE plugins ADD COLUMN kind   TEXT NOT NULL DEFAULT 'http';
-- 插件配置（镜像站地址之类的），JSON，由插件自己解释。
ALTER TABLE plugins ADD COLUMN config TEXT NOT NULL DEFAULT '{}';

-- wasm 二进制单独存一张表：
-- 列表查询不用把几 MB 的字节读出来；备份/恢复只涉及数据库文件，插件不会丢。
CREATE TABLE plugin_wasm (
    plugin_id  INTEGER PRIMARY KEY REFERENCES plugins(id) ON DELETE CASCADE,
    binary     BLOB    NOT NULL,
    size       INTEGER NOT NULL,
    updated_at TEXT    NOT NULL
);
