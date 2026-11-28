package account

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
)

func (r *Repo) CreateDeviceSession(ctx context.Context, memberID int64, secretHash string) (string, error) {
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	token := hex.EncodeToString(random[:])
	digest := sha256.Sum256([]byte(token))
	res, err := r.db.ExecContext(ctx, `INSERT INTO device_sessions (token_hash, member_id)
		SELECT ?, id FROM members WHERE id = ? AND secret_hash = ?`, digest[:], memberID, secretHash)
	if err != nil {
		return "", err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return "", ErrNotFound
	}
	return token, nil
}

func (r *Repo) MemberForDeviceSession(ctx context.Context, token string) (Member, error) {
	digest := sha256.Sum256([]byte(token))
	var m Member
	var admin int
	err := r.db.QueryRowContext(ctx, `SELECT m.id, m.handle, m.display_name, m.is_admin
		FROM device_sessions s JOIN members m ON m.id = s.member_id WHERE s.token_hash = ?`,
		digest[:]).Scan(&m.ID, &m.Handle, &m.DisplayName, &admin)
	if errors.Is(err, sql.ErrNoRows) {
		return Member{}, ErrNotFound
	}
	m.Admin = admin != 0
	return m, err
}

func (r *Repo) RevokeDeviceSession(ctx context.Context, token string) error {
	digest := sha256.Sum256([]byte(token))
	_, err := r.db.ExecContext(ctx, `DELETE FROM device_sessions WHERE token_hash = ?`, digest[:])
	return err
}
