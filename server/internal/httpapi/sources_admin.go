package httpapi

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"croon/server/internal/catalog"
	"croon/server/internal/dav"
)

// ---------- 媒体源编辑 ----------

// patchSource 支持改标题、根目录、分组方式、启用状态，以及 WebDAV 的地址与口令。
// 只改不删：换路径后需要重新扫描，旧作品在下一轮扫描里按增量规则处理。
func (s *Server) patchSource(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	var body struct {
		Title       *string `json:"title"`
		RootPath    *string `json:"root_path"`
		Layout      *string `json:"layout"`
		Enabled     *bool   `json:"enabled"`
		ContentType *string `json:"content_type"`
		URL         *string `json:"url"`
		Username    *string `json:"username"`
		Password    *string `json:"password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}

	src, err := s.catalog.GetSource(r.Context(), id)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "source does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load source")
		return
	}

	update := catalog.SourceUpdate{
		Title:       body.Title,
		Layout:      body.Layout,
		Enabled:     body.Enabled,
		ContentType: body.ContentType,
	}

	// 本地/strm 源换目录时要先确认目录真的存在，免得存了个错的路径，
	// 下次扫描才报错。
	if body.RootPath != nil && src.Kind == "local" {
		abs, err := filepath.Abs(strings.TrimSpace(*body.RootPath))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_root", "could not resolve root_path")
			return
		}
		info, err := os.Stat(abs)
		if err != nil || !info.IsDir() {
			writeError(w, http.StatusBadRequest, "invalid_root", "root_path must be an existing directory")
			return
		}
		if roots := fnosRoots(); !withinAuthorizedRoots(abs, roots) {
			writeError(w, http.StatusBadRequest, "root_not_authorized",
				"directory is outside the folders this app is authorized to access")
			return
		}
		update.RootPath = &abs
	}

	// WebDAV 源改地址或口令：重新加密存一遍。
	if src.Kind == "webdav" && (body.URL != nil || body.Username != nil || body.Password != nil) {
		if len(s.vaultKey) == 0 {
			writeError(w, http.StatusInternalServerError, "vault_unavailable", "server cannot encrypt credentials")
			return
		}

		oldCfg, oldPass, err := dav.LoadConfig(src.Config, s.vaultKey)
		if err != nil {
			oldCfg = dav.SourceConfig{URL: src.RootPath}
		}

		rawURL := oldCfg.URL
		if body.URL != nil {
			rawURL = strings.TrimSpace(*body.URL)
		}
		username := oldCfg.Username
		if body.Username != nil {
			username = *body.Username
		}
		password := oldPass
		if body.Password != nil {
			password = *body.Password
		}
		if rawURL == "" {
			writeError(w, http.StatusBadRequest, "bad_request", "url is required for webdav sources")
			return
		}

		configJSON, err := dav.StoreConfig(rawURL, username, password, s.vaultKey)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", "could not store credentials")
			return
		}
		update.Config = &configJSON

		root := rawURL
		update.RootPath = &root
	}

	updated, err := s.catalog.UpdateSource(r.Context(), id, update)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "source does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}

	writeJSON(w, http.StatusOK, viewSource(updated))
	s.emit(r.Context(), "source.updated", map[string]any{"source_id": id})
}

// ---------- 连接测试 ----------

// testSource 在保存前试一下路径/账号能不能用。
// 传 id 时用库里存的配置，只测已存在但没传口令的源。
func (s *Server) testSource(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID       int64  `json:"id"`
		Kind     string `json:"kind"`
		RootPath string `json:"root_path"`
		URL      string `json:"url"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}

	kind := strings.TrimSpace(body.Kind)
	rootPath := strings.TrimSpace(body.RootPath)
	rawURL := strings.TrimSpace(body.URL)
	username := body.Username
	password := body.Password

	if body.ID > 0 {
		src, err := s.catalog.GetSource(r.Context(), body.ID)
		if errors.Is(err, catalog.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "source does not exist")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", "could not load source")
			return
		}

		if kind == "" {
			if src.Kind == "webdav" {
				kind = "webdav"
			} else if src.Media == "strm" {
				kind = "strm"
			} else {
				kind = "local"
			}
		}
		if rootPath == "" {
			rootPath = src.RootPath
		}
		if src.Kind == "webdav" {
			cfg, storedPass, err := dav.LoadConfig(src.Config, s.vaultKey)
			if err == nil {
				if rawURL == "" {
					rawURL = cfg.URL
				}
				if username == "" {
					username = cfg.Username
				}
				if password == "" {
					password = storedPass
				}
			}
		}
	}

	switch kind {
	case "local", "strm":
		if rootPath == "" {
			writeError(w, http.StatusBadRequest, "bad_request", "root_path is required")
			return
		}
		result := probeLocalDir(w, rootPath)
		result.Message = localizedMessage(w, result.Message)
		writeJSON(w, http.StatusOK, result)

	case "webdav":
		if rawURL == "" {
			writeError(w, http.StatusBadRequest, "bad_request", "url is required")
			return
		}
		client, err := dav.New(dav.SourceConfig{URL: rawURL, Username: username}, password)
		if err != nil {
			writeJSON(w, http.StatusOK, testResult{OK: false, Message: err.Error()})
			return
		}
		entries, err := client.Propfind(r.Context(), "", 1)
		if err != nil {
			writeJSON(w, http.StatusOK, testResult{OK: false, Message: err.Error()})
			return
		}
		dirs, files := 0, 0
		for _, e := range entries {
			if e.IsDir {
				dirs++
			} else {
				files++
			}
		}
		writeJSON(w, http.StatusOK, testResult{
			OK:      true,
			Message: localizedMessage(w, "连接成功"),
			Detail:  describeCounts(w, dirs, files),
		})

	default:
		writeError(w, http.StatusBadRequest, "kind_not_supported", "kind must be local, strm or webdav")
	}
}

type testResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
	Detail  string `json:"detail,omitempty"`
	Tracks  int    `json:"tracks"`
}

func describeCounts(w http.ResponseWriter, dirs, files int) string {
	parts := make([]string, 0, 2)
	if dirs > 0 {
		parts = append(parts, strings.ReplaceAll(localizedMessage(w, "{0} 个目录"), "{0}", strconv.Itoa(dirs)))
	}
	if files > 0 {
		parts = append(parts, strings.ReplaceAll(localizedMessage(w, "{0} 个文件"), "{0}", strconv.Itoa(files)))
	}
	if len(parts) == 0 {
		return localizedMessage(w, "目录是空的")
	}
	return strings.Join(parts, " · ")
}

// probeLocalDir 检查目录能读，并数一下能扫出多少条音轨。
// 只走目录取文件名，不读音频内容，几万个文件也是毫秒级。
func probeLocalDir(w http.ResponseWriter, root string) testResult {
	abs, err := filepath.Abs(root)
	if err != nil {
		return testResult{OK: false, Message: "路径无法解析"}
	}
	info, err := os.Stat(abs)
	if err != nil {
		return testResult{OK: false, Message: "目录不存在或没有权限"}
	}
	if !info.IsDir() {
		return testResult{OK: false, Message: "这不是一个目录"}
	}

	tracks, dirs := countAudio(abs, 20000)
	return testResult{
		OK:      true,
		Message: "目录可访问",
		Detail:  describeCounts(w, dirs, tracks),
		Tracks:  tracks,
	}
}

// ---------- 目录浏览 ----------

type folderEntry struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	IsDir     bool   `json:"is_dir"`
	HasTracks bool   `json:"has_tracks"`
}

type folderListing struct {
	Path    string        `json:"path"`
	Parent  string        `json:"parent"`
	Entries []folderEntry `json:"entries"`
	Roots   []string      `json:"roots,omitempty"`
	// AudioFiles 是当前目录这一层的音频文件数，用来判断「就是这里了」。
	AudioFiles int    `json:"audio_files"`
	Error      string `json:"error,omitempty"`
}

// browseFolders 给界面上的「选目录」用：列出一层子目录，顺带标出哪些里面直接有音频。
// 不带 path 时返回可选的起点（根目录、家目录、常见的挂载点）。
func (s *Server) browseFolders(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimSpace(r.URL.Query().Get("path"))

	if raw == "" {
		// 起点用「当前账号/应用真正能访问的目录」：飞牛上就是被授权的共享目录，
		// 其它环境退回常见挂载点。
		roots := make([]string, 0, 8)
		for _, r := range accessibleRoots() {
			roots = append(roots, r.Path)
		}
		writeJSON(w, http.StatusOK, folderListing{
			Entries: []folderEntry{},
			Roots:   roots,
		})
		return
	}

	abs, err := filepath.Abs(raw)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid path")
		return
	}

	dirents, err := os.ReadDir(abs)
	if err != nil {
		writeJSON(w, http.StatusOK, folderListing{
			Path:    abs,
			Parent:  parentOf(abs),
			Entries: []folderEntry{},
			Error:   localizedMessage(w, "目录无法读取") + ": " + err.Error(),
		})
		return
	}

	entries := make([]folderEntry, 0, len(dirents))
	for _, d := range dirents {
		if !d.IsDir() {
			continue
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "$") {
			continue
		}
		p := filepath.Join(abs, name)
		entries = append(entries, folderEntry{
			Name:      name,
			Path:      p,
			IsDir:     true,
			HasTracks: hasAudioDirectly(p),
		})
		if len(entries) >= 300 {
			break
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })

	writeJSON(w, http.StatusOK, folderListing{
		Path:       abs,
		Parent:     parentOf(abs),
		Entries:    entries,
		AudioFiles: countAudioDirect(abs),
	})
}

// countAudioDirect 数这一层有多少音频文件，不做递归。
func countAudioDirect(dir string) int {
	f, err := os.Open(dir)
	if err != nil {
		return 0
	}
	defer f.Close()

	names, err := f.Readdirnames(2000)
	if err != nil && len(names) == 0 {
		return 0
	}
	n := 0
	for _, name := range names {
		if audioExt[strings.ToLower(filepath.Ext(name))] {
			n++
		}
	}
	return n
}

func parentOf(abs string) string {
	parent := filepath.Dir(abs)
	if parent == abs {
		return ""
	}
	return parent
}

func startRoots() []string {
	candidates := []string{"/", "/Volumes", "/mnt", "/media", "/data", "/volume1", "/volume2"}
	for i := 1; i <= 8; i++ {
		candidates = append(candidates, "/vol"+strconv.Itoa(i))
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, home)
	}

	seen := map[string]bool{}
	out := make([]string, 0, len(candidates))
	for _, c := range candidates {
		if seen[c] {
			continue
		}
		seen[c] = true
		if info, err := os.Stat(c); err == nil && info.IsDir() {
			out = append(out, c)
		}
	}
	return out
}

// hasAudioDirectly 只看这一层有没有音频文件，不递归——
// 用来在目录列表里提示「这个文件夹里就是书」。
func hasAudioDirectly(dir string) bool {
	f, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer f.Close()

	names, err := f.Readdirnames(64)
	if err != nil && len(names) == 0 {
		return false
	}
	for _, name := range names {
		if audioExt[strings.ToLower(filepath.Ext(name))] {
			return true
		}
	}
	return false
}

var audioExt = map[string]bool{
	".mp3": true, ".m4a": true, ".m4b": true, ".mp4": true,
	".wav": true, ".flac": true, ".ogg": true, ".opus": true,
	".aac": true, ".wma": true, ".ape": true, ".aiff": true,
	".strm": true,
}

// countAudio 递归数音轨数与子目录数，最多数到 limit 条就停。
func countAudio(root string, limit int) (tracks, dirs int) {
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			dirs++
			return nil
		}
		if audioExt[strings.ToLower(filepath.Ext(path))] {
			tracks++
			if tracks >= limit {
				return filepath.SkipAll
			}
		}
		return nil
	})
	if dirs > 0 {
		dirs-- // 不算根目录自己
	}
	return tracks, dirs
}

// cancelScan 中断正在跑的扫描。索引是逐目录推进的，
// 收到取消后当前目录做完就停，已经写进库的部分保留。
func (s *Server) cancelScan(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if !s.scanner.Cancel(id) {
		writeJSON(w, http.StatusOK, map[string]any{"cancelled": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cancelled": true})
	s.emit(r.Context(), "library.scan_cancelled", map[string]any{"source_id": id})
}
