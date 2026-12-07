ALTER TABLE plugin_wasm ADD COLUMN official_id TEXT;
CREATE UNIQUE INDEX idx_plugin_wasm_official_id ON plugin_wasm(official_id) WHERE official_id IS NOT NULL;
