package httpapi

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"croon/server/internal/backup"
)

// backupAll 把数据目录打成一个 tar.gz 直接下载。
// 注意：备份期间会读 SQLite 文件，建议在无人写入时操作，或用 SQLite 的备份 API。
func (s *Server) backupAll(w http.ResponseWriter, r *http.Request) {
	name := fmt.Sprintf("croon-backup-%s.tar.gz", time.Now().UTC().Format("20060102-150405"))

	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")

	if err := backup.Create(w, s.dataDir); err != nil {
		// 已经开始写响应，无法再改状态码，只能记日志。
		s.emit(r.Context(), "backup.failed", map[string]any{"error": err.Error()})
	}
}

const pendingRestoreName = "restore-pending.tar.gz"

// restoreBackup 接收上传的备份包，校验通过后落成「待恢复」文件，
// 然后让进程退出——下次启动会在打开数据库之前把它换上。
//
// 为什么不在运行中直接覆盖：SQLite 的连接、WAL、内存里的扫描状态全都对着旧文件，
// 边跑边换等于把库搞坏。重启是最省事也最安全的做法。
func (s *Server) restoreBackup(w http.ResponseWriter, r *http.Request) {
	if s.dataDir == "" {
		writeError(w, http.StatusNotImplemented, "restore_unavailable", "data directory is not configured")
		return
	}

	r.Body = http.MaxBytesReader(baseResponseWriter(w), r.Body, 2<<30) // 2 GiB
	file, _, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "expected a multipart field named file")
		return
	}
	defer file.Close()

	tmp := filepath.Join(s.dataDir, pendingRestoreName+".tmp")
	out, err := os.Create(tmp)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not write pending backup")
		return
	}

	// 边写边算，先落地再校验，校验失败就把临时文件删掉。
	if _, err := io.Copy(out, file); err != nil {
		out.Close()
		os.Remove(tmp)
		writeError(w, http.StatusBadRequest, "bad_request", "could not read uploaded file")
		return
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		writeError(w, http.StatusInternalServerError, "internal_error", "could not save uploaded file")
		return
	}

	if err := validateArchiveFile(tmp); err != nil {
		os.Remove(tmp)
		writeError(w, http.StatusBadRequest, "invalid_backup", err.Error())
		return
	}

	final := filepath.Join(s.dataDir, pendingRestoreName)
	if err := os.Rename(tmp, final); err != nil {
		os.Remove(tmp)
		writeError(w, http.StatusInternalServerError, "internal_error", "could not stage restore")
		return
	}

	s.emit(r.Context(), "backup.restore_scheduled", map[string]any{"file": final})
	writeJSON(w, http.StatusAccepted, map[string]any{
		"restart_required": true,
		"message":          localizedMessage(w, "备份已接收，服务即将重启并恢复，稍后重新登录"),
	})

	// 先把响应发出去，再触发退出，否则前端拿不到这条消息。
	if s.shutdown != nil {
		go func() {
			time.Sleep(700 * time.Millisecond)
			s.shutdown()
		}()
	}
}

func validateArchiveFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	if err := backup.Validate(f); err != nil {
		return errors.New("这不是一份有效的 Croon 备份：" + err.Error())
	}
	return nil
}
