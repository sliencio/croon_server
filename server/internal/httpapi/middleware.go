package httpapi

import (
	"net/http"
	"strings"

	"croon/server/internal/auth"
)

const bearerPrefix = "Bearer "

// requireAuth 校验 Authorization 头，把 Principal 塞进 context。
func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw := r.Header.Get("Authorization")
		if !strings.HasPrefix(raw, bearerPrefix) {
			writeError(w, http.StatusUnauthorized, "missing_token", "authorization header is required")
			return
		}
		p, err := s.tok.Verify(strings.TrimSpace(strings.TrimPrefix(raw, bearerPrefix)))
		if err != nil {
			writeError(w, http.StatusUnauthorized, "invalid_token", "token is invalid or expired")
			return
		}
		next(w, r.WithContext(auth.WithPrincipal(r.Context(), p)))
	}
}

func requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := auth.FromContext(r.Context())
		if !ok || !p.Admin {
			writeError(w, http.StatusForbidden, "admin_required", "administrator role is required")
			return
		}
		next(w, r)
	}
}

// requireAudioAuth 与 requireAuth 等价，但额外接受 ?token=<jwt>。
// 原因：音频地址要直接喂给播放器，而部分平台的播放器不支持自定义请求头。
func (s *Server) requireAudioAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw := r.Header.Get("Authorization")
		if raw == "" {
			if q := r.URL.Query().Get("token"); q != "" {
				raw = bearerPrefix + q
			}
		}
		if !strings.HasPrefix(raw, bearerPrefix) {
			writeError(w, http.StatusUnauthorized, "missing_token", "authorization header or token query is required")
			return
		}
		p, err := s.tok.Verify(strings.TrimSpace(strings.TrimPrefix(raw, bearerPrefix)))
		if err != nil {
			writeError(w, http.StatusUnauthorized, "invalid_token", "token is invalid or expired")
			return
		}
		next(w, r.WithContext(auth.WithPrincipal(r.Context(), p)))
	}
}
