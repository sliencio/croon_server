package account

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

var ErrLastAdmin = errors.New("cannot remove the last administrator")
var ErrSelfDelete = errors.New("cannot delete your own account")
var ErrHandleTaken = errors.New("handle already in use")

type Detail struct {
	Member
	CreatedAt string
}

func (r *Repo) List(ctx context.Context) ([]Detail, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, handle, display_name, is_admin, created_at FROM members ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Detail{}
	for rows.Next() {
		var d Detail
		var isAdmin int
		if err := rows.Scan(&d.ID, &d.Handle, &d.DisplayName, &isAdmin, &d.CreatedAt); err != nil {
			return nil, err
		}
		d.Admin = isAdmin != 0
		out = append(out, d)
	}
	return out, rows.Err()
}

func (r *Repo) AdminCount(ctx context.Context) (int, error) {
	var n int
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM members WHERE is_admin = 1`).Scan(&n)
	return n, err
}

func (r *Repo) SetHandle(ctx context.Context, id int64, handle string) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE members SET handle = ? WHERE id = ?`, handle, id)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return ErrHandleTaken
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repo) SetDisplayName(ctx context.Context, id int64, name string) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE members SET display_name = ? WHERE id = ?`, name, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetAdmin 拒绝把最后一个管理员降权，否则后台就再也进不去了。
func (r *Repo) SetAdmin(ctx context.Context, id int64, admin bool) error {
	if !admin {
		target, err := r.ByID(ctx, id)
		if err != nil {
			return err
		}
		if target.Admin {
			n, err := r.AdminCount(ctx)
			if err != nil {
				return err
			}
			if n <= 1 {
				return ErrLastAdmin
			}
		}
	}

	res, err := r.db.ExecContext(ctx,
		`UPDATE members SET is_admin = ? WHERE id = ?`, boolToInt(admin), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repo) SetSecret(ctx context.Context, id int64, secretHash string) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE members SET secret_hash = ? WHERE id = ?`, secretHash, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repo) Delete(ctx context.Context, id, actorID int64) error {
	if id == actorID {
		return ErrSelfDelete
	}

	target, err := r.ByID(ctx, id)
	if err != nil {
		return err
	}
	if target.Admin {
		n, err := r.AdminCount(ctx)
		if err != nil {
			return err
		}
		if n <= 1 {
			return ErrLastAdmin
		}
	}

	res, err := r.db.ExecContext(ctx, `DELETE FROM members WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repo) HandleExists(ctx context.Context, handle string) (bool, error) {
	var n int
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM members WHERE handle = ?`, handle).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return n > 0, err
}
