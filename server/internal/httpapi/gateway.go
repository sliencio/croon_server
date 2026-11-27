package httpapi

import (
	"net/http"
	"strings"
)

// withGatewayPrefix 处理 fnOS 桌面网关的转发。
//
// 网关把 /app/<名字>/... 原样转给应用，服务端如果不剥掉这个前缀，
// 所有路由都会 404，点应用图标就打不开界面。剥掉之后请求和直连端口时
// 完全一致；页面里的资源与接口都改用相对路径，配合 serveWeb 注入的
// <base> 就能在两种访问方式下都正确解析。
func withGatewayPrefix(prefix string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path

		switch {
		case path == prefix:
			// 少了结尾斜杠，相对路径会被解析到上一层目录，先补齐再继续。
			target := prefix + "/"
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, target, http.StatusMovedPermanently)

		case strings.HasPrefix(path, prefix+"/"):
			trimmed := r.Clone(r.Context())
			trimmed.URL.Path = strings.TrimPrefix(path, prefix)
			trimmed.URL.RawPath = ""
			next.ServeHTTP(w, trimmed)

		default:
			next.ServeHTTP(w, r)
		}
	})
}
