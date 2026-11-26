package httpapi

import (
	"net/http"

	"croon/server/internal/account"
	"croon/server/internal/auth"
	"croon/server/internal/catalog"
	"croon/server/internal/scanner"
	"croon/server/internal/store"
)

type Server struct {
	db      *store.DB
	members *account.Repo
	catalog *catalog.Repo
	scanner *scanner.Scanner
	tok     *auth.Tokenizer
}

func New(db *store.DB, tok *auth.Tokenizer, sc *scanner.Scanner) http.Handler {
	s := &Server{
		db:      db,
		members: account.NewRepo(db),
		catalog: catalog.NewRepo(db),
		scanner: sc,
		tok:     tok,
	}

	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("POST /session", s.login)
	mux.HandleFunc("GET /me", s.requireAuth(s.me))

	mux.HandleFunc("GET /library/sources", s.requireAuth(s.listSources))
	mux.HandleFunc("POST /library/sources", s.requireAuth(requireAdmin(s.createSource)))
	mux.HandleFunc("DELETE /library/sources/{id}", s.requireAuth(requireAdmin(s.deleteSource)))
	mux.HandleFunc("POST /library/sources/{id}/scan", s.requireAuth(requireAdmin(s.scanSource)))

	mux.HandleFunc("GET /works", s.requireAuth(s.listWorks))
	mux.HandleFunc("GET /works/{id}", s.requireAuth(s.getWork))
	mux.HandleFunc("GET /works/{id}/tracks", s.requireAuth(s.listWorkTracks))
	mux.HandleFunc("GET /works/{id}/position", s.requireAuth(s.getPosition))
	mux.HandleFunc("PUT /works/{id}/position", s.requireAuth(s.putPosition))

	// 音频流额外支持 ?token=，因为部分播放器不方便自定义请求头。
	mux.HandleFunc("GET /tracks/{id}/audio", s.requireAudioAuth(s.streamTrack))

	return recoverPanic(mux)
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.db.PingContext(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "db_unavailable", "database is not reachable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// recoverPanic 兜底：任何 handler panic 都转成 500 JSON，避免连接被直接掐断。
func recoverPanic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				writeError(w, http.StatusInternalServerError, "internal_error", "unexpected server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
