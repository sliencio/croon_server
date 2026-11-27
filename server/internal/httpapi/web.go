package httpapi

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed web
var webFS embed.FS

// serveWeb 提供内嵌的单页应用。静态资源打进二进制，部署时不用额外拷文件。
//
// 页面里的资源和接口都用相对路径，所以直连端口时从 / 解析，
// 经 fnOS 网关访问（/app/croon-server/）时靠注入的 <base> 解析到前缀下。
func (s *Server) serveWeb() http.Handler {
	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		panic("embedded web assets are missing: " + err.Error())
	}
	fileServer := http.FileServer(http.FS(sub))
	prefix := s.gatewayPrefix

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 前端随二进制一起发布，禁用强缓存，升级重启后立刻生效，
		// 免得用户看到的是上一版界面。
		w.Header().Set("Cache-Control", "no-cache")

		if prefix != "" && (r.URL.Path == "/" || r.URL.Path == "/index.html") {
			s.serveIndexWithBase(w, r, sub, prefix)
			return
		}
		fileServer.ServeHTTP(w, r)
	})
}

// serveIndexWithBase 在页面 <head> 里插入 <base href="<前缀>/">，
// 让相对路径在网关前缀下也能解析正确。
func (s *Server) serveIndexWithBase(w http.ResponseWriter, r *http.Request, sub fs.FS, prefix string) {
	raw, err := fs.ReadFile(sub, "index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	base := `<base href="` + prefix + `/">`
	html := strings.Replace(string(raw), "<head>", "<head>\n"+base, 1)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(html))
}
