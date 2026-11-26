package httpapi

import (
	"fmt"
	"net/http"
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
