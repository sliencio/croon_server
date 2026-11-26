package httpapi

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed web
var webFS embed.FS

// serveWeb 提供内嵌的单页应用。静态资源打进二进制，部署时不用额外拷文件。
func (s *Server) serveWeb() http.Handler {
	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		panic("embedded web assets are missing: " + err.Error())
	}
	fileServer := http.FileServer(http.FS(sub))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 前端随二进制一起发布，禁用强缓存，升级重启后立刻生效，
		// 免得用户看到的是上一版界面。
		w.Header().Set("Cache-Control", "no-cache")
		fileServer.ServeHTTP(w, r)
	})
}
