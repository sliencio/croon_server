package backup

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"
)

var scheduledName = regexp.MustCompile(`^croon-auto-\d{8}T\d{6}\.\d{9}Z\.tar\.gz$`)

type Database interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func CreateSnapshot(ctx context.Context, w io.Writer, dataDir string, db Database) error {
	temp, err := os.MkdirTemp("", "croon-backup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	dbPath := filepath.Join(temp, "croon.db")
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", dbPath); err != nil {
		return fmt.Errorf("snapshot database: %w", err)
	}
	return create(ctx, w, dataDir, dbPath)
}

func Scheduled(ctx context.Context, dataDir string, db Database, keep int) error {
	dir := filepath.Join(dataDir, "backups")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	staging, err := os.CreateTemp(dir, ".backup-")
	if err != nil {
		return err
	}
	defer os.Remove(staging.Name())
	err = CreateSnapshot(ctx, staging, dataDir, db)
	closeErr := staging.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	name := "croon-auto-" + time.Now().UTC().Format("20060102T150405.000000000Z") + ".tar.gz"
	if err := os.Rename(staging.Name(), filepath.Join(dir, name)); err != nil {
		return err
	}
	names, err := ScheduledFiles(dataDir)
	if err != nil {
		return err
	}
	for _, old := range names[min(keep, len(names)):] {
		if err := os.Remove(filepath.Join(dir, old)); err != nil {
			return err
		}
	}
	return nil
}

func ScheduledFiles(dataDir string) ([]string, error) {
	list, err := os.ReadDir(filepath.Join(dataDir, "backups"))
	names := []string{}
	if os.IsNotExist(err) {
		return names, nil
	}
	if err != nil {
		return nil, err
	}
	for _, file := range list {
		if file.Type().IsRegular() && scheduledName.MatchString(file.Name()) {
			names = append(names, file.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	return names, nil
}

func OpenScheduled(dataDir, name string) (*os.File, error) {
	if !scheduledName.MatchString(name) {
		return nil, os.ErrNotExist
	}
	root, err := os.OpenRoot(filepath.Join(dataDir, "backups"))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Open(name)
}
