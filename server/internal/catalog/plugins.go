package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

type Plugin struct {
	ID           int64
	Name         string
	BaseURL      string
	Token        string
	Capabilities []string
	Enabled      bool
	LastSeen     *string
	CreatedAt    string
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
		var lastSeen *string
		if err := rows.Scan(&p.ID, &p.Name, &p.BaseURL, &p.Token, &caps, &enabled, &lastSeen, &p.CreatedAt); err != nil {
			return nil, err
		}
		p.Enabled = enabled != 0
		p.LastSeen = lastSeen
		_ = json.Unmarshal([]byte(caps), &p.Capabilities)
		out = append(out, p)
	}
	return out, rows.Err()
}

const pluginColumns = `id, name, base_url, token, capabilities, enabled, last_seen, created_at`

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
		`INSERT INTO plugins (name, base_url, token, capabilities, enabled, created_at)
		 VALUES (?, ?, ?, ?, 1, ?)`,
		name, baseURL, token, string(raw), nowISO())
	if err != nil {
		return Plugin{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Plugin{}, err
	}
	return Plugin{
		ID: id, Name: name, BaseURL: baseURL, Token: token,
		Capabilities: capabilities, Enabled: true,
	}, nil
}

func (r *Repo) DeletePlugin(ctx context.Context, id int64) error {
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
