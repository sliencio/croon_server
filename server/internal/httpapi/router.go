package httpapi

import (
	"net/http"

	"croon/server/internal/account"
	"croon/server/internal/auth"
	"croon/server/internal/catalog"
	"croon/server/internal/events"
	"croon/server/internal/scanner"
	"croon/server/internal/store"
)

type Options struct {
	DB          *store.DB
	Tokens      *auth.Tokenizer
	Scanner     *scanner.Scanner
	DataDir     string
	AllowSignup bool
}

type Server struct {
	db          *store.DB
	members     *account.Repo
	catalog     *catalog.Repo
	scanner     *scanner.Scanner
	tok         *auth.Tokenizer
	events      *events.Hub
	dataDir     string
	allowSignup bool
}

func New(opts Options) http.Handler {
	s := &Server{
		db:          opts.DB,
		members:     account.NewRepo(opts.DB),
		catalog:     catalog.NewRepo(opts.DB),
		scanner:     opts.Scanner,
		tok:         opts.Tokens,
		events:      events.NewHub(),
		dataDir:     opts.DataDir,
		allowSignup: opts.AllowSignup,
	}

	mux := http.NewServeMux()

	// --- 公开 ---
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("POST /session", s.login)
	mux.HandleFunc("POST /signup", s.signup)

	// --- 当前账号 ---
	mux.HandleFunc("GET /me", s.requireAuth(s.me))
	mux.HandleFunc("PATCH /me", s.requireAuth(s.patchSelf))

	// --- 成员管理 ---
	mux.HandleFunc("GET /members", s.requireAuth(requireAdmin(s.listMembers)))
	mux.HandleFunc("POST /members", s.requireAuth(requireAdmin(s.createMember)))
	mux.HandleFunc("PATCH /members/{id}", s.requireAuth(s.patchMember))
	mux.HandleFunc("DELETE /members/{id}", s.requireAuth(requireAdmin(s.deleteMember)))

	// --- 媒体源 ---
	mux.HandleFunc("GET /library/sources", s.requireAuth(s.listSources))
	mux.HandleFunc("POST /library/sources", s.requireAuth(requireAdmin(s.createSource)))
	mux.HandleFunc("DELETE /library/sources/{id}", s.requireAuth(requireAdmin(s.deleteSource)))
	mux.HandleFunc("POST /library/sources/{id}/scan", s.requireAuth(requireAdmin(s.scanSource)))

	// --- 作品 ---
	mux.HandleFunc("GET /works", s.requireAuth(s.listWorks))
	mux.HandleFunc("GET /works/{id}", s.requireAuth(s.getWorkDetail))
	mux.HandleFunc("PATCH /works/{id}", s.requireAuth(requireAdmin(s.patchWork)))
	mux.HandleFunc("GET /works/{id}/tracks", s.requireAuth(s.listWorkTracks))
	mux.HandleFunc("GET /works/{id}/cover", s.requireAuth(s.serveCover))
	mux.HandleFunc("POST /works/{id}/cover", s.requireAuth(requireAdmin(s.uploadCover)))

	// --- 进度 ---
	mux.HandleFunc("GET /works/{id}/position", s.requireAuth(s.getPosition))
	mux.HandleFunc("PUT /works/{id}/position", s.requireAuth(s.putPosition))

	// --- 书签 ---
	mux.HandleFunc("GET /works/{id}/bookmarks", s.requireAuth(s.listBookmarks))
	mux.HandleFunc("POST /works/{id}/bookmarks", s.requireAuth(s.createBookmark))
	mux.HandleFunc("DELETE /bookmarks/{id}", s.requireAuth(s.deleteBookmark))

	// --- 已读标记 ---
	mux.HandleFunc("GET /works/{id}/read-marks", s.requireAuth(s.listReadMarks))
	mux.HandleFunc("PUT /works/{id}/read-marks/{track}", s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		s.setReadMark(w, r, true)
	}))
	mux.HandleFunc("DELETE /works/{id}/read-marks/{track}", s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		s.setReadMark(w, r, false)
	}))

	// --- 标签 ---
	mux.HandleFunc("GET /labels", s.requireAuth(s.listLabels))
	mux.HandleFunc("POST /labels", s.requireAuth(requireAdmin(s.createLabel)))
	mux.HandleFunc("DELETE /labels/{id}", s.requireAuth(requireAdmin(s.deleteLabel)))
	mux.HandleFunc("GET /works/{id}/labels", s.requireAuth(s.listWorkLabels))
	mux.HandleFunc("PUT /works/{id}/labels", s.requireAuth(requireAdmin(s.setWorkLabels)))

	// --- 系列 ---
	mux.HandleFunc("GET /collections", s.requireAuth(s.listCollections))
	mux.HandleFunc("POST /collections", s.requireAuth(requireAdmin(s.createCollection)))
	mux.HandleFunc("PATCH /collections/{id}", s.requireAuth(requireAdmin(s.patchCollection)))
	mux.HandleFunc("DELETE /collections/{id}", s.requireAuth(requireAdmin(s.deleteCollection)))

	// --- 个人列表 ---
	mux.HandleFunc("GET /favorites", s.requireAuth(s.listFavorites))
	mux.HandleFunc("PUT /favorites/{id}", s.requireAuth(s.addFavorite))
	mux.HandleFunc("DELETE /favorites/{id}", s.requireAuth(s.removeFavorite))
	mux.HandleFunc("GET /recent", s.requireAuth(s.listRecent))
	mux.HandleFunc("DELETE /recent", s.requireAuth(s.clearRecent))

	// --- 统计 ---
	mux.HandleFunc("GET /stats", s.requireAuth(s.stats))

	// --- 长连接：音频与事件流 ---
	// 都额外接受 ?token=，因为播放器和 EventSource 都不方便加请求头。
	mux.HandleFunc("GET /tracks/{id}/audio", s.requireAudioAuth(s.streamTrack))
	mux.HandleFunc("GET /events", s.requireAudioAuth(s.streamEvents))

	// --- 内嵌 Web 界面 ---
	// 放在最后：更具体的路由优先匹配，这里兜底静态资源。
	mux.Handle("GET /", s.serveWeb())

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
