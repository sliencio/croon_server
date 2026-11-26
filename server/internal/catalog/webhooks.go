package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

type Webhook struct {
	ID        int64
	URL       string
	Secret    string
	Events    []string
	Enabled   bool
	CreatedAt string
}

// Wants 判断是否订阅了某个事件。事件列表为空表示全订阅。
func (w Webhook) Wants(event string) bool {
	if len(w.Events) == 0 {
		return true
	}
	for _, e := range w.Events {
		if e == event || e == "*" {
			return true
		}
	}
	return false
}

func (r *Repo) ListWebhooks(ctx context.Context) ([]Webhook, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, url, secret, events, enabled, created_at FROM webhooks ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanWebhooks(rows)
}

func (r *Repo) EnabledWebhooks(ctx context.Context) ([]Webhook, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, url, secret, events, enabled, created_at FROM webhooks WHERE enabled = 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanWebhooks(rows)
}

func scanWebhooks(rows interface {
	Next() bool
	Scan(...any) error
	Err() error
}) ([]Webhook, error) {
	out := []Webhook{}
	for rows.Next() {
		var w Webhook
		var events string
		var enabled int
		if err := rows.Scan(&w.ID, &w.URL, &w.Secret, &events, &enabled, &w.CreatedAt); err != nil {
			return nil, err
		}
		w.Enabled = enabled != 0
		_ = json.Unmarshal([]byte(events), &w.Events)
		out = append(out, w)
	}
	return out, rows.Err()
}

func (r *Repo) CreateWebhook(ctx context.Context, url, secret string, events []string) (Webhook, error) {
	url = strings.TrimSpace(url)
	if url == "" {
		return Webhook{}, errors.New("webhook url is empty")
	}
	if events == nil {
		events = []string{}
	}
	raw, err := json.Marshal(events)
	if err != nil {
		return Webhook{}, err
	}

	res, err := r.db.ExecContext(ctx,
		`INSERT INTO webhooks (url, secret, events, enabled, created_at) VALUES (?, ?, ?, 1, ?)`,
		url, secret, string(raw), nowISO())
	if err != nil {
		return Webhook{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Webhook{}, err
	}
	return Webhook{ID: id, URL: url, Secret: secret, Events: events, Enabled: true}, nil
}

func (r *Repo) DeleteWebhook(ctx context.Context, id int64) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM webhooks WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repo) WebhookByID(ctx context.Context, id int64) (Webhook, error) {
	var w Webhook
	var events string
	var enabled int
	err := r.db.QueryRowContext(ctx,
		`SELECT id, url, secret, events, enabled, created_at FROM webhooks WHERE id = ?`, id,
	).Scan(&w.ID, &w.URL, &w.Secret, &events, &enabled, &w.CreatedAt)
	if err != nil {
		return Webhook{}, err
	}
	w.Enabled = enabled != 0
	_ = json.Unmarshal([]byte(events), &w.Events)
	return w, nil
}
