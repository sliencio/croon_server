-- 官方加密包清单里的版本号。自建裸 WASM 保持 NULL。
-- 管理后台据此显示「官方 · v1.2.3」，升级和排查时能对上发布的插件版本。
ALTER TABLE plugin_wasm ADD COLUMN official_version TEXT;
