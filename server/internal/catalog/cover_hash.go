package catalog

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"os"
	"path/filepath"
)

// BackfillCoverHashes 给迁移前入库的封面补上内容指纹。
// 老库只有 cover_path，没有 cover_hash；补不上（文件已丢）的留着空串，
// 接口会退回短缓存，不影响使用。返回补好的条数。
func (r *Repo) BackfillCoverHashes(ctx context.Context, dataDir string) (int, error) {
	if dataDir == "" {
		return 0, nil
	}

	fixed := 0
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, cover_path FROM works WHERE cover_path IS NOT NULL AND cover_path <> '' AND cover_hash = ''`)
	if err != nil {
		return 0, err
	}
	type entry struct {
		id   int64
		path string
	}
	var pending []entry
	for rows.Next() {
		var e entry
		if err := rows.Scan(&e.id, &e.path); err != nil {
			rows.Close()
			return 0, err
		}
		pending = append(pending, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, e := range pending {
		hash, ok := hashCoverFile(dataDir, e.path)
		if !ok {
			continue
		}
		if _, err := r.db.ExecContext(ctx, `UPDATE works SET cover_hash = ? WHERE id = ? AND cover_hash = ''`, hash, e.id); err != nil {
			return fixed, err
		}
		fixed++
	}

	rows, err = r.db.QueryContext(ctx,
		`SELECT track_id, cover_path FROM music_metadata WHERE cover_path IS NOT NULL AND cover_path <> '' AND cover_hash = ''`)
	if err != nil {
		return fixed, err
	}
	var pendingTracks []entry
	for rows.Next() {
		var e entry
		if err := rows.Scan(&e.id, &e.path); err != nil {
			rows.Close()
			return fixed, err
		}
		pendingTracks = append(pendingTracks, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fixed, err
	}
	for _, e := range pendingTracks {
		hash, ok := hashCoverFile(dataDir, e.path)
		if !ok {
			continue
		}
		if _, err := r.db.ExecContext(ctx, `UPDATE music_metadata SET cover_hash = ? WHERE track_id = ? AND cover_hash = ''`, hash, e.id); err != nil {
			return fixed, err
		}
		fixed++
	}
	return fixed, nil
}

func hashCoverFile(dataDir, rel string) (string, bool) {
	full := filepath.Join(dataDir, filepath.Clean(rel))
	base := filepath.Join(dataDir, "covers") + string(os.PathSeparator)
	if len(full) <= len(base) || full[:len(base)] != base {
		return "", false
	}
	data, err := os.ReadFile(full)
	if err != nil || len(data) == 0 {
		return "", false
	}
	sum := md5.Sum(data)
	return hex.EncodeToString(sum[:]), true
}
