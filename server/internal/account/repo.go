package account

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"croon/server/internal/store"
)

var ErrNotFound = errors.New("member not found")

type Member struct {
	ID          int64
	Handle      string
	DisplayName string
	Admin       bool
}

type Repo struct {
	db *store.DB
}

func NewRepo(db *store.DB) *Repo {
	return &Repo{db: db}
}

func (r *Repo) Count(ctx context.Context) (int64, error) {
	var n int64
	err := r.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM members`).Scan(&n)
	return n, err
}

func (r *Repo) Create(ctx context.Context, handle, secretHash, displayName string, admin bool) (Member, error) {
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO members (handle, secret_hash, display_name, is_admin, created_at)
		 VALUES (?, ?, ?, ?, ?)`,
		handle, secretHash, displayName, boolToInt(admin), time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return Member{}, fmt.Errorf("insert member: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Member{}, fmt.Errorf("last insert id: %w", err)
	}
	return Member{ID: id, Handle: handle, DisplayName: displayName, Admin: admin}, nil
}

// ByHandle 同时返回口令哈希，仅供登录流程使用。
func (r *Repo) ByHandle(ctx context.Context, handle string) (Member, string, error) {
	var m Member
	var isAdmin int
	var hash string
	err := r.db.QueryRowContext(ctx,
		`SELECT id, handle, display_name, is_admin, secret_hash
		 FROM members WHERE handle = ?`, handle,
	).Scan(&m.ID, &m.Handle, &m.DisplayName, &isAdmin, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return Member{}, "", ErrNotFound
	}
	if err != nil {
		return Member{}, "", err
	}
	m.Admin = isAdmin != 0
	return m, hash, nil
}

func (r *Repo) ByID(ctx context.Context, id int64) (Member, error) {
	var m Member
	var isAdmin int
	err := r.db.QueryRowContext(ctx,
		`SELECT id, handle, display_name, is_admin FROM members WHERE id = ?`, id,
	).Scan(&m.ID, &m.Handle, &m.DisplayName, &isAdmin)
	if errors.Is(err, sql.ErrNoRows) {
		return Member{}, ErrNotFound
	}
	if err != nil {
		return Member{}, err
	}
	m.Admin = isAdmin != 0
	return m, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
