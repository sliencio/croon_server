package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// 这些目录是纯缓存，备份时跳过：解压回来也没意义，还会把包撑大。
var skipDirs = map[string]bool{
	"hls":              true,
	"transcode":        true,
	"temp":             true,
	"backups":          true,
	".restore-staging": true,
	"podcast-audio":    true,
}

// Create 把数据目录打包成 tar.gz 流。
func Create(w io.Writer, dataDir string) error {
	return create(context.Background(), w, dataDir, "")
}

func create(ctx context.Context, w io.Writer, dataDir, snapshot string) (err error) {
	gz := gzip.NewWriter(w)
	defer func() { err = errors.Join(err, gz.Close()) }()

	tw := tar.NewWriter(gz)
	defer func() { err = errors.Join(err, tw.Close()) }()

	root := filepath.Clean(dataDir)

	return filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if path == root {
			return nil
		}

		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}

		if info.IsDir() {
			if skipDirs[rel] || strings.HasPrefix(rel, ".pre-restore-") {
				return filepath.SkipDir
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}

		if strings.HasPrefix(rel, "restore-pending.tar.gz") {
			return nil
		}
		if snapshot != "" {
			switch rel {
			case "croon.db":
				path = snapshot
				info, err = os.Stat(path)
				if err != nil {
					return err
				}
			case "croon.db-wal", "croon.db-shm", "croon.db-journal":
				return nil
			}
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)

		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}

		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()

		_, err = io.Copy(tw, f)
		return err
	})
}

// Extract 把归档解到目标目录。所有条目路径都会做穿越检查，
// 拒绝绝对路径和 ".."，避免恶意归档写到数据目录之外。
func Extract(r io.Reader, dataDir string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("open gzip: %w", err)
	}
	defer gz.Close()

	dest := filepath.Clean(dataDir)
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read archive: %w", err)
		}

		name := filepath.Clean(hdr.Name)
		if filepath.IsAbs(name) || strings.HasPrefix(name, "..") {
			return fmt.Errorf("refusing unsafe path in archive: %s", hdr.Name)
		}

		target := filepath.Join(dest, name)
		if !strings.HasPrefix(target, dest+string(os.PathSeparator)) {
			return fmt.Errorf("refusing path outside data dir: %s", hdr.Name)
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			f, err := os.Create(target)
			if err != nil {
				return err
			}
			if _, err := io.Copy(f, tr); err != nil {
				f.Close()
				return err
			}
			f.Close()
		}
	}
}

// Validate 只读一遍归档的目录，确认它确实是一份 Croon 备份。
// 恢复前先过这一关：传错了文件（比如随手选了个 zip）也不该让服务起不来。
func Validate(r io.Reader) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("not a gzip archive: %w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	sawDB := false
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read archive: %w", err)
		}

		name := filepath.Clean(hdr.Name)
		if filepath.IsAbs(name) || strings.HasPrefix(name, "..") {
			return fmt.Errorf("refusing unsafe path in archive: %s", hdr.Name)
		}
		if name == "croon.db" {
			sawDB = true
		}
	}
	if !sawDB {
		return errors.New("archive does not contain a croon.db")
	}
	return nil
}
