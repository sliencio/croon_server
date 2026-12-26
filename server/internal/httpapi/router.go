package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"croon/server/internal/account"
	"croon/server/internal/auth"
	"croon/server/internal/catalog"
	"croon/server/internal/events"
	"croon/server/internal/hls"
	"croon/server/internal/logbuf"
	"croon/server/internal/officialplugin"
	"croon/server/internal/plugin"
	"croon/server/internal/scanner"
	"croon/server/internal/store"
	"croon/server/internal/webhook"
)

type Options struct {
	Background  context.Context
	Workers     *sync.WaitGroup
	DB          *store.DB
	Tokens      *auth.Tokenizer
	Scanner     *scanner.Scanner
	Hooks       *webhook.Dispatcher
	HLS         *hls.Manager
	Logs        *logbuf.Buffer
	Logger      *slog.Logger
	VaultKey    []byte
	DataDir     string
	AllowSignup bool
	// Version 是构建时注入的版本号，关于页和启动日志用。
	Version string
	// GatewayPrefix 是 fnOS 网关转发时带的路径前缀（如 /app/croon-server），空表示直连。
	GatewayPrefix string
	// OfficialPluginRepo 是官方插件 Release 所在仓库（owner/name），空表示内置默认。
	OfficialPluginRepo string
	// OfficialPluginAPI 是 GitHub API 根地址，空表示 https://api.github.com。
	OfficialPluginAPI string
	// Shutdown 由进程入口注入：备份恢复要重启才能换掉数据库，这里只负责通知。
	Shutdown func()
}

type Server struct {
	background            context.Context
	workers               *sync.WaitGroup
	scrapeMu              sync.Mutex
	bookNameRules         atomic.Pointer[[]compiledScrapeNameRule]
	artistAvatarDownloads sync.Map
	artistAvatarLookup    chan struct{}
	musicLibraryRevision  atomic.Uint64
	scrapeBatches         map[string]*scrapeBatch
	podcastFiles          sync.Mutex
	db                    *store.DB
	members               *account.Repo
	catalog               *catalog.Repo
	scanner               *scanner.Scanner
	tok                   *auth.Tokenizer
	events                *events.Hub
	hooks                 *webhook.Dispatcher
	hls                   *hls.Manager
	logs                  *logbuf.Buffer
	logger                *slog.Logger
	transcodeTest         sync.Mutex
	plugins               *plugin.Client
	bookSearchSlots       chan struct{}
	bookSearchOnce        sync.Once
	official              officialplugin.Decoder
	officialRepo          string
	officialAPI           string
	officialHTTP          *http.Client
	officialMu            sync.Mutex
	officialCache         []officialPluginRelease
	officialAt            time.Time
	vaultKey              []byte
	dataDir               string
	allowSignup           bool
	version               string
	serverID              string
	gatewayPrefix         string
	shutdown              func()
}

// emit 是 webhook 的安全包装：测试里没挂派发器时什么都不做。
func (s *Server) emit(ctx context.Context, event string, payload any) {
	if s.hooks == nil {
		return
	}
	s.hooks.Emit(ctx, event, payload)
}

func New(opts Options) http.Handler {
	s := &Server{
		artistAvatarLookup: make(chan struct{}, 4),
		background:         opts.Background,
		workers:            opts.Workers,
		scrapeBatches:      make(map[string]*scrapeBatch),
		db:                 opts.DB,
		members:            account.NewRepo(opts.DB),
		catalog:            catalog.NewRepo(opts.DB),
		scanner:            opts.Scanner,
		tok:                opts.Tokens,
		events:             events.NewHub(),
		hooks:              opts.Hooks,
		hls:                opts.HLS,
		logs:               opts.Logs,
		logger:             opts.Logger,
		plugins:            plugin.NewClient(),
		official:           officialplugin.NewDecoder(),
		officialRepo:       opts.OfficialPluginRepo,
		officialAPI:        opts.OfficialPluginAPI,
		officialHTTP:       &http.Client{Timeout: 60 * time.Second},
		vaultKey:           opts.VaultKey,
		dataDir:            opts.DataDir,
		allowSignup:        opts.AllowSignup,
		version:            opts.Version,
		gatewayPrefix:      opts.GatewayPrefix,
		shutdown:           opts.Shutdown,
	}
	if s.background == nil {
		s.background = context.Background()
	}
	if s.logger == nil {
		s.logger = slog.Default()
	}
	if s.officialRepo == "" {
		s.officialRepo = defaultOfficialPluginRepo
	}
	if s.officialAPI == "" {
		s.officialAPI = defaultOfficialPluginAPI
	}

	_ = s.db.QueryRow("SELECT id FROM server_identity").Scan(&s.serverID)
	if rules, err := s.loadScrapeNameRules(s.background, catalog.ContentAudiobook); err == nil {
		if compiled, err := compileScrapeNameRules(catalog.ContentAudiobook, rules); err == nil {
			s.bookNameRules.Store(&compiled)
		}
	}

	if opts.Background != nil && opts.Workers != nil {
		opts.Workers.Go(func() { runPeriodically(opts.Background, s.runMaintenance) })
		opts.Workers.Go(func() { runPeriodically(opts.Background, s.runPodcasts) })
	}
	mux := http.NewServeMux()

	// --- 公开 ---
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /about", s.about)
	mux.HandleFunc("POST /session", s.login)
	mux.HandleFunc("POST /session/restore", s.restoreSession)
	mux.HandleFunc("POST /session/revoke", s.revokeSession)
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
	mux.HandleFunc("PATCH /library/sources/{id}", s.requireAuth(requireAdmin(s.patchSource)))
	mux.HandleFunc("DELETE /library/sources/{id}", s.requireAuth(requireAdmin(s.deleteSource)))
	mux.HandleFunc("POST /library/sources/test", s.requireAuth(requireAdmin(s.testSource)))
	mux.HandleFunc("POST /library/sources/{id}/scan", s.requireAuth(requireAdmin(s.scanSource)))
	mux.HandleFunc("GET /library/sources/{id}/scan", s.requireAuth(s.scanStatus))
	mux.HandleFunc("DELETE /library/sources/{id}/scan", s.requireAuth(requireAdmin(s.cancelScan)))
	mux.HandleFunc("GET /library/folders", s.requireAuth(requireAdmin(s.browseFolders)))
	mux.HandleFunc("GET /library/roots", s.requireAuth(requireAdmin(s.listRoots)))

	// --- 作品 ---
	mux.HandleFunc("GET /works", s.requireAuth(s.listWorks))
	mux.HandleFunc("GET /changes", s.requireAuth(s.listChanges))
	mux.HandleFunc("GET /works/{id}", s.requireAuth(s.getWorkDetail))
	mux.HandleFunc("PATCH /works/{id}", s.requireAuth(requireAdmin(s.patchWork)))
	mux.HandleFunc("DELETE /works/{id}", s.requireAuth(requireAdmin(s.deleteWork)))
	mux.HandleFunc("GET /works/{id}/tracks", s.requireAuth(s.listWorkTracks))
	mux.HandleFunc("PUT /works/{id}/tracks/order", s.requireAuth(requireAdmin(s.reorderTracks)))
	mux.HandleFunc("PATCH /tracks/{id}", s.requireAuth(requireAdmin(s.patchTrack)))
	mux.HandleFunc("GET /works/{id}/cover", s.requireAudioAuth(s.serveCover))
	mux.HandleFunc("POST /works/{id}/cover", s.requireAuth(requireAdmin(s.uploadCover)))

	mux.HandleFunc("GET /works/{id}/ebooks", s.requireAuth(s.listEbooks))
	mux.HandleFunc("GET /works/{id}/ebooks/{file}/pdf", s.requireAudioAuth(s.servePDF))
	mux.HandleFunc("GET /works/{id}/ebooks/{file}/chapter", s.requireAuth(s.readEPUB))
	mux.HandleFunc("PUT /works/{id}/ebooks/{file}/progress", s.requireAuth(s.saveEbookPage))

	// --- 音乐浏览：专辑即作品，这里补歌手聚合与歌曲平铺 ---
	mux.HandleFunc("GET /music/artists", s.requireAuth(s.listMusicArtists))
	mux.HandleFunc("GET /music/artists/avatar", s.requireAudioAuth(s.serveMusicArtistAvatar))
	mux.HandleFunc("GET /music/songs", s.requireAuth(s.listMusicSongs))
	mux.HandleFunc("GET /music/revision", s.requireAuth(s.musicRevision))

	// --- 进度 ---
	mux.HandleFunc("GET /works/{id}/position", s.requireAuth(s.getPosition))
	mux.HandleFunc("PUT /works/{id}/position", s.requireAuth(s.putPosition))

	// --- 书签 ---
	mux.HandleFunc("GET /works/{id}/bookmarks", s.requireAuth(s.listBookmarks))
	mux.HandleFunc("POST /works/{id}/bookmarks", s.requireAuth(s.createBookmark))
	mux.HandleFunc("PATCH /bookmarks/{id}", s.requireAuth(s.updateBookmark))
	mux.HandleFunc("DELETE /bookmarks/{id}", s.requireAuth(s.deleteBookmark))

	// --- 已读标记 ---
	for _, method := range []string{"GET", "PUT"} {
		mux.HandleFunc(method+" /works/{id}/playback-settings", s.requireAuth(s.bookPlayback))
	}
	for _, method := range []string{"PUT", "DELETE"} {
		mux.HandleFunc(method+" /works/{id}/read-marks", s.requireAuth(s.markWholeBook))
	}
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
	mux.HandleFunc("GET /collections/continue", s.requireAuth(s.continueSeries))
	mux.HandleFunc("PUT /works/{id}/series-order", s.requireAuth(requireAdmin(s.setSeriesOrder)))
	mux.HandleFunc("GET /tracks/{id}/chapters", s.requireAuth(s.trackChapters))
	mux.HandleFunc("GET /collections", s.requireAuth(s.listCollections))
	mux.HandleFunc("POST /collections", s.requireAuth(requireAdmin(s.createCollection)))
	mux.HandleFunc("POST /collections/auto-group", s.requireAuth(requireAdmin(s.autoGroupSeries)))
	mux.HandleFunc("GET /collections/{id}/works", s.requireAuth(s.listCollectionWorks))
	mux.HandleFunc("PATCH /collections/{id}", s.requireAuth(requireAdmin(s.patchCollection)))
	mux.HandleFunc("DELETE /collections/{id}", s.requireAuth(requireAdmin(s.deleteCollection)))

	// --- 个人列表 ---
	mux.HandleFunc("GET /favorites", s.requireAuth(s.listFavorites))
	mux.HandleFunc("PUT /favorites/{id}", s.requireAuth(s.addFavorite))
	mux.HandleFunc("DELETE /favorites/{id}", s.requireAuth(s.removeFavorite))
	mux.HandleFunc("GET /recent", s.requireAuth(s.listRecent))
	mux.HandleFunc("DELETE /recent", s.requireAuth(s.clearRecent))
	mux.HandleFunc("GET /history/summary", s.requireAuth(s.historySummary))
	mux.HandleFunc("GET /history/activity", s.requireAuth(s.listListeningActivity))
	mux.HandleFunc("PUT /history/activity/{event}", s.requireAuth(s.putListeningActivity))
	mux.HandleFunc("GET /history/statistics", s.requireAuth(s.listeningStatistics))

	mux.HandleFunc("GET /podcasts", s.requireAuth(s.podcasts))
	mux.HandleFunc("POST /podcasts", s.requireAuth(s.subscribePodcast))
	mux.HandleFunc("PUT /podcasts/{id}/settings", s.requireAuth(s.configurePodcast))
	mux.HandleFunc("DELETE /podcasts/{id}", s.requireAuth(s.unsubscribePodcast))
	mux.HandleFunc("POST /podcasts/{id}/refresh", s.requireAuth(s.refreshPodcast))
	mux.HandleFunc("GET /podcasts/episodes", s.requireAuth(s.podcastEpisodes))
	mux.HandleFunc("GET /podcasts/{id}/episodes", s.requireAuth(s.podcastEpisodes))
	mux.HandleFunc("GET /podcast-queue", s.requireAuth(s.podcastEpisodes))
	mux.HandleFunc("PATCH /podcast-episodes/{id}", s.requireAuth(s.updatePodcastEpisode))
	mux.HandleFunc("POST /podcast-episodes/{id}/download", s.requireAuth(s.downloadPodcast))
	mux.HandleFunc("DELETE /podcast-episodes/{id}/download", s.requireAuth(s.deleteEpisodeFile))
	mux.HandleFunc("GET /podcast-episodes/{id}/audio", s.requireAudioAuth(s.podcastAudio))

	// --- 统计 ---
	mux.HandleFunc("GET /stats", s.requireAuth(s.stats))

	// --- 书单 ---
	mux.HandleFunc("GET /playlists", s.requireAuth(s.listPlaylists))
	mux.HandleFunc("POST /playlists/{id}/songs", s.requireAuth(s.createPlaylist))
	mux.HandleFunc("POST /playlists", s.requireAuth(s.createPlaylist))
	mux.HandleFunc("GET /playlists/{id}", s.requireAuth(s.getPlaylist))
	mux.HandleFunc("PATCH /playlists/{id}", s.requireAuth(s.patchPlaylist))
	mux.HandleFunc("DELETE /playlists/{id}", s.requireAuth(s.deletePlaylist))
	mux.HandleFunc("PUT /playlists/{id}/items/{work}", s.requireAuth(s.addPlaylistItem))
	mux.HandleFunc("DELETE /playlists/{id}/items/{work}", s.requireAuth(s.removePlaylistItem))
	mux.HandleFunc("PUT /playlists/{id}/tracks/order", s.requireAuth(s.reorderPlaylistTracks))
	mux.HandleFunc("PUT /playlists/{id}/tracks/{track}", s.requireAuth(s.addPlaylistTrack))
	mux.HandleFunc("DELETE /playlists/{id}/tracks/{track}", s.requireAuth(s.removePlaylistTrack))

	// --- Webhook ---
	mux.HandleFunc("GET /webhooks", s.requireAuth(requireAdmin(s.listWebhooks)))
	mux.HandleFunc("POST /webhooks", s.requireAuth(requireAdmin(s.createWebhook)))
	mux.HandleFunc("DELETE /webhooks/{id}", s.requireAuth(requireAdmin(s.deleteWebhook)))
	mux.HandleFunc("POST /webhooks/{id}/test", s.requireAuth(requireAdmin(s.testWebhook)))

	mux.HandleFunc("GET /admin/backup/schedule", s.requireAuth(requireAdmin(s.getMaintenance)))
	mux.HandleFunc("PUT /admin/backup/schedule", s.requireAuth(requireAdmin(s.putMaintenance)))
	mux.HandleFunc("GET /admin/backup/files/{name}", s.requireAudioAuth(requireAdmin(s.downloadScheduled)))
	mux.HandleFunc("GET /library/sources/{id}/schedule", s.requireAuth(requireAdmin(s.getMaintenance)))
	mux.HandleFunc("PUT /library/sources/{id}/schedule", s.requireAuth(requireAdmin(s.putMaintenance)))

	// --- 运维 ---
	// 这两个是给浏览器直接点下载的，用 <a href> 带不了请求头，所以和音频一样接受 ?token=。
	mux.HandleFunc("GET /admin/backup", s.requireAudioAuth(requireAdmin(s.backupAll)))
	mux.HandleFunc("POST /admin/backup/restore", s.requireAuth(requireAdmin(s.restoreBackup)))
	mux.HandleFunc("GET /logs", s.requireAuth(requireAdmin(s.listLogs)))
	mux.HandleFunc("DELETE /logs", s.requireAuth(requireAdmin(s.clearLogs)))
	mux.HandleFunc("GET /logs/download", s.requireAudioAuth(requireAdmin(s.downloadLogs)))
	mux.HandleFunc("GET /admin/diagnostics", s.requireAuth(requireAdmin(s.diagnostics)))
	mux.HandleFunc("POST /admin/diagnostics/transcode", s.requireAuth(requireAdmin(s.testTranscode)))

	// --- 插件与刮削 ---
	mux.HandleFunc("GET /scrape/failures", s.requireAuth(requireAdmin(s.listScrapeFailures)))
	mux.HandleFunc("DELETE /scrape/batch/{batch}", s.requireAuth(requireAdmin(s.cancelScrapeBatch)))
	mux.HandleFunc("GET /scrape/batch", s.requireAuth(requireAdmin(s.scrapeBatchStatus)))
	mux.HandleFunc("POST /scrape/batch", s.requireAuth(requireAdmin(s.startScrapeBatch)))
	mux.HandleFunc("GET /plugins", s.requireAuth(requireAdmin(s.listPlugins)))
	mux.HandleFunc("POST /plugins", s.requireAuth(requireAdmin(s.createPlugin)))
	mux.HandleFunc("POST /plugins/wasm", s.requireAuth(requireAdmin(s.createWasmPlugin)))
	mux.HandleFunc("GET /plugins/official", s.requireAuth(requireAdmin(s.listOfficialPlugins)))
	mux.HandleFunc("POST /plugins/official/install", s.requireAuth(requireAdmin(s.installOfficialPlugin)))
	mux.HandleFunc("POST /plugins/official/install/stream", s.requireAuth(requireAdmin(s.installOfficialPluginStream)))
	mux.HandleFunc("PATCH /plugins/{id}", s.requireAuth(requireAdmin(s.patchPlugin)))
	mux.HandleFunc("GET /scrape/name-rules/{type}", s.requireAuth(requireAdmin(s.scrapeNameRules)))
	mux.HandleFunc("PUT /scrape/name-rules/{type}", s.requireAuth(requireAdmin(s.scrapeNameRules)))
	mux.HandleFunc("PUT /plugins/{id}/wasm", s.requireAuth(requireAdmin(s.replacePluginWasm)))
	mux.HandleFunc("DELETE /plugins/{id}", s.requireAuth(requireAdmin(s.deletePlugin)))
	mux.HandleFunc("POST /works/{id}/scrape", s.requireAuth(requireAdmin(s.scrapeWork)))
	mux.HandleFunc("POST /works/{id}/scrape/apply", s.requireAuth(requireAdmin(s.applyScrape)))
	// 单本试刮：和正式刮削走同一套规则、插件、匹配和挑选逻辑，只返回结果不写库。
	mux.HandleFunc("POST /scrape/test", s.requireAuth(requireAdmin(s.scrapeTestWork)))

	// --- 长连接：音频与事件流 ---
	// 都额外接受 ?token=，因为播放器和 EventSource 都不方便加请求头。
	mux.HandleFunc("GET /tracks/{id}/music-metadata", s.requireAuth(s.getMusicMetadata))
	mux.HandleFunc("GET /tracks/{id}/cover", s.requireAudioAuth(s.serveMusicCover))
	mux.HandleFunc("POST /tracks/{id}/scrape", s.requireAuth(requireAdmin(s.scrapeMusicTrack)))
	mux.HandleFunc("GET /tracks/{id}/audio", s.observeMedia("direct", s.requireAudioAuth(s.streamTrack)))
	mux.HandleFunc("GET /tracks/{id}/strm-target", s.requireAuth(s.strmTarget))
	mux.HandleFunc("GET /events", s.requireAudioAuth(s.streamEvents))

	// 服务端转码：浏览器放不了的格式走这条。
	mux.HandleFunc("GET /tracks/{id}/hls/playlist.m3u8", s.observeMedia("hls", s.requireAudioAuth(s.hlsPlaylist)))
	mux.HandleFunc("GET /tracks/{id}/hls/{segment}", s.requireAudioAuth(s.hlsSegment))
	mux.HandleFunc("GET /tracks/{id}/transcode", s.observeMedia("transcode", s.requireAudioAuth(s.transcodeTrack)))

	// --- 内嵌 Web 界面 ---
	// 放在最后：更具体的路由优先匹配，这里兜底静态资源。
	mux.Handle("GET /", s.serveWeb())

	var handler http.Handler = mux
	if s.gatewayPrefix != "" {
		handler = withGatewayPrefix(s.gatewayPrefix, handler)
	}
	return withLanguage(recoverPanic(handler))
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.db.PingContext(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "db_unavailable", "database is not reachable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// about 是公开的版本信息：登录页和关于页都要用，不含任何敏感内容。
func (s *Server) about(w http.ResponseWriter, r *http.Request) {
	version := s.version
	if version == "" {
		version = "dev"
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"name":      "croon-server",
		"server_id": s.serverID,
		"version":   version,
		"go":        runtime.Version(),
		"os":        runtime.GOOS,
		"arch":      runtime.GOARCH,
	})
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
