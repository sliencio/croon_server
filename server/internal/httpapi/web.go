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
	return http.FileServer(http.FS(sub))
}
