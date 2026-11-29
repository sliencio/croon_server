package catalog

import (
	"context"
	_ "embed"
	"fmt"
)

//go:embed presets/croon-lrclib-scraper.wasm
var lrclibWasm []byte

// InstallMusicPluginPresets initializes a database once. The preset marker
// survives deleting plugin rows so restarts honor that choice.
func (r *Repo) InstallMusicPluginPresets(ctx context.Context) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx, `INSERT INTO plugin_presets (name) VALUES ('music') ON CONFLICT DO NOTHING`)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return err
	}

	const name = "LRCLIB 歌曲"
	if err := checkWasmBytes(lrclibWasm); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	var exists bool
	if err := tx.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM plugins WHERE name = ?)
		     OR EXISTS (SELECT 1 FROM plugin_wasm WHERE size = ? AND binary = ?)`,
		name, len(lrclibWasm), lrclibWasm).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		_, err := insertWasmPlugin(ctx, tx, Plugin{
			Name:        name,
			Config:      "{}",
			ContentType: ContentMusic,
		}, lrclibWasm)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return tx.Commit()
}
