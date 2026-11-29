package catalog

import (
	"context"
	_ "embed"
	"fmt"
)

//go:embed presets/croon-china-music-scraper.wasm
var chinaMusicWasm []byte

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

	var configured bool
	if err := tx.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM plugins WHERE content_type = ?)`, ContentMusic).Scan(&configured); err != nil {
		return err
	}

	for _, preset := range []struct {
		name    string
		binary  []byte
		primary bool
	}{
		{"QQ 音乐 + 酷狗", chinaMusicWasm, true},
		{"LRCLIB 歌曲", lrclibWasm, false},
	} {
		if err := checkWasmBytes(preset.binary); err != nil {
			return fmt.Errorf("%s: %w", preset.name, err)
		}
		var exists bool
		if err := tx.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM plugins WHERE name = ?)
			     OR EXISTS (SELECT 1 FROM plugin_wasm WHERE size = ? AND binary = ?)`,
			preset.name, len(preset.binary), preset.binary).Scan(&exists); err != nil {
			return err
		}
		if exists {
			continue
		}
		_, err := insertWasmPlugin(ctx, tx, Plugin{
			Name:          preset.name,
			Config:        "{}",
			Enabled:       !configured,
			ContentType:   ContentMusic,
			ScrapeDefault: !configured && preset.primary,
		}, preset.binary)
		if err != nil {
			return fmt.Errorf("%s: %w", preset.name, err)
		}
	}
	return tx.Commit()
}
