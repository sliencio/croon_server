package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// 插件类型：http 走 HTTP 协议，wasm 在进程内沙箱执行。
const (
	PluginKindHTTP = "http"
	PluginKindWasm = "wasm"

	// MaxPluginWasm 是允许上传的 wasm 二进制上限。
	// TinyGo 产物通常在 1MB 以内，Go 的 wasip1 reactor 约 2~6MB。
	MaxPluginWasm = 32 << 20
)

// ErrInvalidWasm 表示上传的字节不是一个可执行的 wasm 模块。
var ErrInvalidWasm = errors.New("invalid wasm module")
var ErrOfficialPluginIdentity = errors.New("官方插件只能用相同标识的官方包更新")
var ErrOfficialContentType = errors.New("官方插件的适用类型由插件包决定，不能修改")

type Plugin struct {
	ID            int64
	Name          string
	Kind          string
	BaseURL       string
	Token         string
	Config        string
	Capabilities  []string
	Enabled       bool
	ContentType   string
	ScrapeDefault bool
	// OfficialID 非空表示这是官方加密包，来自包内清单；自建裸 WASM 为空。
	// OfficialVersion 是清单里的插件版本，用于显示和升级排查。
	OfficialID      string
	OfficialVersion string
	// WasmSize 是二进制大小，0 表示没有上传过（列表里只看这个，不读 BLOB）。
	WasmSize  int64
	LastSeen  *string
	CreatedAt string
}

func scanPlugins(rows interface {
	Next() bool
	Scan(...any) error
	Err() error
}) ([]Plugin, error) {
	out := []Plugin{}
	for rows.Next() {
		var p Plugin
		var caps string
		var enabled int
		var wasmSize sql.NullInt64
		var lastSeen *string
		if err := rows.Scan(
			&p.ID, &p.Name, &p.BaseURL, &p.Token, &caps, &enabled,
			&lastSeen, &p.CreatedAt, &p.Kind, &p.Config, &wasmSize, &p.ContentType, &p.ScrapeDefault,
			&p.OfficialID, &p.OfficialVersion,
		); err != nil {
			return nil, err
		}
		p.Enabled = enabled != 0
		p.LastSeen = lastSeen
		p.WasmSize = wasmSize.Int64
		if p.Kind == "" {
			p.Kind = PluginKindHTTP
		}
		if p.Config == "" {
			p.Config = "{}"
		}
		_ = json.Unmarshal([]byte(caps), &p.Capabilities)
		out = append(out, p)
	}
	return out, rows.Err()
}

const pluginColumns = `id, name, base_url, token, capabilities, enabled, last_seen, created_at, kind, config,
	COALESCE((SELECT size FROM plugin_wasm w WHERE w.plugin_id = plugins.id), 0), content_type, scrape_default,
	COALESCE((SELECT official_id FROM plugin_wasm w WHERE w.plugin_id = plugins.id), ''),
	COALESCE((SELECT official_version FROM plugin_wasm w WHERE w.plugin_id = plugins.id), '')`

func (r *Repo) ListPlugins(ctx context.Context) ([]Plugin, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+pluginColumns+` FROM plugins ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPlugins(rows)
}

func (r *Repo) EnabledPlugins(ctx context.Context) ([]Plugin, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+pluginColumns+` FROM plugins WHERE enabled = 1 ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPlugins(rows)
}

func (r *Repo) GetPlugin(ctx context.Context, id int64) (Plugin, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+pluginColumns+` FROM plugins WHERE id = ?`, id)
	if err != nil {
		return Plugin{}, err
	}
	defer rows.Close()

	list, err := scanPlugins(rows)
	if err != nil {
		return Plugin{}, err
	}
	if len(list) == 0 {
		return Plugin{}, ErrNotFound
	}
	return list[0], nil
}

// CreatePlugin 注册一个 HTTP 插件（旧的 XS 协议：POST {base_url}/scrape）。
func (r *Repo) CreatePlugin(ctx context.Context, name, baseURL, token string, capabilities []string) (Plugin, error) {
	name = strings.TrimSpace(name)
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if name == "" || baseURL == "" {
		return Plugin{}, errors.New("plugin name and base_url are required")
	}
	if capabilities == nil {
		capabilities = []string{"scrape"}
	}

	raw, err := json.Marshal(capabilities)
	if err != nil {
		return Plugin{}, err
	}

	res, err := r.db.ExecContext(ctx,
		`INSERT INTO plugins (name, kind, base_url, token, capabilities, enabled, created_at)
		 VALUES (?, ?, ?, ?, ?, 1, ?)`,
		name, PluginKindHTTP, baseURL, token, string(raw), nowISO())
	if err != nil {
		return Plugin{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Plugin{}, err
	}
	return Plugin{
		ID: id, Name: name, Kind: PluginKindHTTP, BaseURL: baseURL, Token: token,
		Config: "{}", Capabilities: capabilities, Enabled: true,
	}, nil
}

// CreateWasmPlugin 注册一个 WASM 插件，并把二进制一起存进去。
// 先校验魔数：真正的可执行性由 plugin 包负责，catalog 不引 wazero。
func (r *Repo) CreateWasmPlugin(ctx context.Context, name string, binary []byte, config string) (Plugin, error) {
	if err := checkWasmBytes(binary); err != nil {
		return Plugin{}, err
	}
	return r.createWasmPlugin(ctx, name, binary, config, ContentAudiobook, "", "")
}

// CreateOfficialPlugin 保存已验签的加密包，并记录清单里的标识和版本。
func (r *Repo) CreateOfficialPlugin(ctx context.Context, name string, binary []byte, config, contentType, officialID, officialVersion string) (Plugin, error) {
	if officialID == "" || officialVersion == "" ||
		(contentType != ContentAudiobook && contentType != ContentMusic) {
		return Plugin{}, ErrOfficialPluginIdentity
	}
	return r.createWasmPlugin(ctx, name, binary, config, contentType, officialID, officialVersion)
}

func (r *Repo) createWasmPlugin(ctx context.Context, name string, binary []byte, config, contentType, officialID, officialVersion string) (Plugin, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Plugin{}, errors.New("plugin name is required")
	}
	config, err := normalizePluginConfig(config)
	if err != nil {
		return Plugin{}, err
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return Plugin{}, err
	}
	defer tx.Rollback()

	id, err := insertWasmPlugin(ctx, tx, Plugin{
		Name: name, Config: config, Enabled: true, ContentType: contentType,
	}, binary)
	if err != nil {
		return Plugin{}, err
	}
	if officialID != "" {
		if _, err := tx.ExecContext(ctx,
			`UPDATE plugin_wasm SET official_id = ?, official_version = ? WHERE plugin_id = ?`,
			officialID, officialVersion, id); err != nil {
			return Plugin{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Plugin{}, err
	}

	return Plugin{
		ID: id, Name: name, Kind: PluginKindWasm, Config: config,
		Capabilities: []string{"scrape"}, Enabled: true, WasmSize: int64(len(binary)), ContentType: contentType,
		OfficialID: officialID, OfficialVersion: officialVersion,
	}, nil
}

func insertWasmPlugin(ctx context.Context, tx *sql.Tx, p Plugin, binary []byte) (int64, error) {
	now := nowISO()
	res, err := tx.ExecContext(ctx,
		`INSERT INTO plugins (name, kind, base_url, token, config, capabilities, enabled, created_at, content_type, scrape_default)
		 VALUES (?, ?, '', '', ?, '["scrape"]', ?, ?, ?, ?)`,
		p.Name, PluginKindWasm, p.Config, p.Enabled, now, p.ContentType, p.ScrapeDefault)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO plugin_wasm (plugin_id, binary, size, updated_at) VALUES (?, ?, ?, ?)`,
		id, binary, len(binary), now)
	return id, err
}

// ReplacePluginWasm 换掉已注册插件的二进制（升级插件用）。
func (r *Repo) ReplacePluginWasm(ctx context.Context, id int64, binary []byte) error {
	if err := checkWasmBytes(binary); err != nil {
		return err
	}
	return r.replacePluginBinary(ctx, id, binary, "", "")
}

// ReplaceOfficialPlugin 保存已验签的更新包，兼容从旧版 WASM 迁移。
func (r *Repo) ReplaceOfficialPlugin(ctx context.Context, id int64, binary []byte, officialID, officialVersion string) error {
	if officialID == "" || officialVersion == "" {
		return ErrOfficialPluginIdentity
	}
	return r.replacePluginBinary(ctx, id, binary, officialID, officialVersion)
}

func (r *Repo) replacePluginBinary(ctx context.Context, id int64, binary []byte, officialID, officialVersion string) error {

	p, err := r.GetPlugin(ctx, id)
	if err != nil {
		return err
	}
	if p.Kind != PluginKindWasm {
		return errors.New("plugin is not a wasm plugin")
	}

	res, err := r.db.ExecContext(ctx,
		`UPDATE plugin_wasm SET binary = ?, size = ?, updated_at = ?, official_id = NULLIF(?, ''),
			official_version = NULLIF(?, '')
		 WHERE plugin_id = ? AND (official_id IS NULL OR official_id = ?)`,
		binary, len(binary), nowISO(), officialID, officialVersion, id, officialID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var exists bool
		if err := r.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM plugin_wasm WHERE plugin_id = ?)`, id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrNotFound
		}
		return ErrOfficialPluginIdentity
	}
	return nil
}

// PluginWasm 取出插件二进制，只在真正要执行时调用。
func (r *Repo) PluginWasm(ctx context.Context, id int64) ([]byte, error) {
	var bin []byte
	err := r.db.QueryRowContext(ctx,
		`SELECT binary FROM plugin_wasm WHERE plugin_id = ?`, id).Scan(&bin)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return bin, nil
}

// PluginPatch 是 PATCH /plugins/{id} 能改的字段。
type PluginPatch struct {
	Enabled       *bool
	Config        *string
	ContentType   *string
	ScrapeDefault *bool
}

func (r *Repo) UpdatePlugin(ctx context.Context, id int64, patch PluginPatch) (Plugin, error) {
	if _, err := r.GetPlugin(ctx, id); err != nil {
		return Plugin{}, err
	}

	if patch.ContentType != nil || patch.ScrapeDefault != nil {
		p, err := r.GetPlugin(ctx, id)
		if err != nil {
			return Plugin{}, err
		}
		ct := p.ContentType
		if patch.ContentType != nil {
			// 官方包的适用类型写在签名清单里，改库会和清单对不上。
			if p.OfficialID != "" && *patch.ContentType != p.ContentType {
				return Plugin{}, ErrOfficialContentType
			}
			ct = *patch.ContentType
		}
		if ct != ContentAudiobook && ct != ContentMusic {
			return Plugin{}, errors.New("invalid content type")
		}
		def := p.ScrapeDefault
		if patch.ScrapeDefault != nil {
			def = *patch.ScrapeDefault
		}
		tx, err := r.db.BeginTx(ctx, nil)
		if err != nil {
			return Plugin{}, err
		}
		defer tx.Rollback()
		if def {
			if _, err = tx.ExecContext(ctx, `UPDATE plugins SET scrape_default = 0 WHERE content_type = ? AND id != ?`, ct, id); err != nil {
				return Plugin{}, err
			}
		}
		if _, err = tx.ExecContext(ctx, `UPDATE plugins SET content_type = ?, scrape_default = ? WHERE id = ?`, ct, def, id); err != nil {
			return Plugin{}, err
		}
		if err = tx.Commit(); err != nil {
			return Plugin{}, err
		}
	}
	if patch.Config != nil {
		cfg, err := normalizePluginConfig(*patch.Config)
		if err != nil {
			return Plugin{}, err
		}
		if _, err := r.db.ExecContext(ctx,
			`UPDATE plugins SET config = ? WHERE id = ?`, cfg, id); err != nil {
			return Plugin{}, err
		}
	}
	if patch.Enabled != nil {
		enabled := 0
		if *patch.Enabled {
			enabled = 1
		}
		if _, err := r.db.ExecContext(ctx,
			`UPDATE plugins SET enabled = ? WHERE id = ?`, enabled, id); err != nil {
			return Plugin{}, err
		}
	}
	return r.GetPlugin(ctx, id)
}

func (r *Repo) DeletePlugin(ctx context.Context, id int64) error {
	// plugin_wasm 上挂了 ON DELETE CASCADE，删记录时二进制一起走。
	res, err := r.db.ExecContext(ctx, `DELETE FROM plugins WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repo) TouchPlugin(ctx context.Context, id int64) {
	_, _ = r.db.ExecContext(ctx, `UPDATE plugins SET last_seen = ? WHERE id = ?`, nowISO(), id)
}

// checkWasmBytes 只做最低限度的检查，保证存进去的东西至少是个 wasm 二进制。
func checkWasmBytes(binary []byte) error {
	if len(binary) < 8 {
		return ErrInvalidWasm
	}
	if string(binary[:4]) != "\x00asm" {
		return ErrInvalidWasm
	}
	if binary[4] != 1 || binary[5] != 0 || binary[6] != 0 || binary[7] != 0 {
		return ErrInvalidWasm
	}
	if len(binary) > MaxPluginWasm {
		return errors.New("wasm module is too large")
	}
	return nil
}

func normalizePluginConfig(config string) (string, error) {
	config = strings.TrimSpace(config)
	if config == "" {
		return "{}", nil
	}
	if !json.Valid([]byte(config)) {
		return "", errors.New("plugin config must be valid JSON")
	}
	return config, nil
}
