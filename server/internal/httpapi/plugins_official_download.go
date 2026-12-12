package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"croon/server/internal/catalog"
	"golang.org/x/mod/semver"
)

const (
	// defaultOfficialPluginRepo 是官方插件 Release 所在的公开仓库。
	defaultOfficialPluginRepo = "sliencio/croon_scraper_releases"
	defaultOfficialPluginAPI  = "https://api.github.com"
	officialReleaseCacheTTL   = 5 * time.Minute
)

// officialPluginAsset 是 Release 里一个可安装的 .croonplugin。
// ID 由文件名去掉扩展名得到，和插件清单里的 official_id 一致。
type officialPluginAsset struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Size            int64  `json:"size"`
	UpdateAvailable bool   `json:"update_available"`
	asset           int64
}

type officialPluginRelease struct {
	Tag     string                `json:"tag"`
	Name    string                `json:"name"`
	Assets  []officialPluginAsset `json:"assets"`
	preview bool
}

type githubRelease struct {
	TagName    string `json:"tag_name"`
	Name       string `json:"name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Assets     []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
		Size int64  `json:"size"`
	} `json:"assets"`
}

// listOfficialPlugins 列出官方 Release 仓库里可安装的插件包。
func (s *Server) listOfficialPlugins(w http.ResponseWriter, r *http.Request) {
	releases, err := s.officialPlugins(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "official_plugins_unavailable",
			"could not load official plugins: "+err.Error())
		return
	}
	plugins, err := s.catalog.ListPlugins(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list installed plugins")
		return
	}
	installed := make(map[string]string, len(plugins))
	for _, p := range plugins {
		installed[p.OfficialID] = officialPluginVersion(p.OfficialVersion)
	}
	writeJSON(w, http.StatusOK, map[string]any{"repo": s.officialRepo, "releases": latestOfficialPlugins(releases, installed)})
}

func officialPluginVersion(tag string) string {
	return "v" + strings.TrimPrefix(tag, "v")
}

func latestOfficialPlugins(releases []officialPluginRelease, installed map[string]string) []officialPluginRelease {
	newest := make(map[string]int)
	for i, release := range releases {
		version := officialPluginVersion(release.Tag)
		if release.preview || !semver.IsValid(version) || semver.Prerelease(version) != "" {
			continue
		}
		for _, asset := range release.Assets {
			previous, found := newest[asset.ID]
			if !found || semver.Compare(version, officialPluginVersion(releases[previous].Tag)) > 0 {
				newest[asset.ID] = i
			}
		}
	}

	listed := make([]officialPluginRelease, 0)
	for i, release := range releases {
		entry := officialPluginRelease{Tag: release.Tag, Name: release.Name}
		for _, asset := range release.Assets {
			if selected, found := newest[asset.ID]; !found || selected != i {
				continue
			}
			current := installed[asset.ID]
			asset.UpdateAvailable = semver.IsValid(current) && semver.Compare(officialPluginVersion(release.Tag), current) > 0
			entry.Assets = append(entry.Assets, asset)
		}
		if len(entry.Assets) > 0 {
			listed = append(listed, entry)
		}
	}
	return listed
}

// officialProgress 把安装过程的进度按 NDJSON 逐行写给浏览器。
// 第一行发出时才落响应头，这样参数校验失败仍能返回正常的状态码和错误体。
type officialProgress struct {
	w       http.ResponseWriter
	flusher http.Flusher
	started bool
}

func (p *officialProgress) send(payload map[string]any) {
	if p == nil {
		return
	}
	if !p.started {
		p.w.Header().Set("Content-Type", "application/x-ndjson")
		p.w.Header().Set("Cache-Control", "no-store")
		p.w.Header().Set("X-Accel-Buffering", "no")
		p.w.WriteHeader(http.StatusOK)
		p.started = true
	}
	line, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_, _ = p.w.Write(append(line, '\n'))
	if p.flusher != nil {
		p.flusher.Flush()
	}
}

// installOfficialPlugin 下载指定的官方插件包并安装；replace_id 非零时按同一标识升级。
func (s *Server) installOfficialPlugin(w http.ResponseWriter, r *http.Request) {
	s.installOfficialPluginFlow(w, r, nil)
}

// installOfficialPluginStream 是 install 的流式版本：下载过程中逐行汇报字节数，
// 前端据此画进度条；最后一行带 done 表示安装完成。
func (s *Server) installOfficialPluginStream(w http.ResponseWriter, r *http.Request) {
	flusher, _ := w.(http.Flusher)
	s.installOfficialPluginFlow(w, r, &officialProgress{w: w, flusher: flusher})
}

func (s *Server) installOfficialPluginFlow(w http.ResponseWriter, r *http.Request, progress *officialProgress) {
	fail := func(status int, code, message string) {
		if progress != nil {
			progress.send(map[string]any{"error": message})
			return
		}
		writeError(w, status, code, message)
	}
	succeed := func(status int, payload map[string]any) {
		if progress != nil {
			payload["done"] = true
			progress.send(payload)
			return
		}
		writeJSON(w, status, payload)
	}

	var body struct {
		Tag       string `json:"tag"`
		Asset     string `json:"asset"`
		ReplaceID int64  `json:"replace_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Tag = strings.TrimSpace(body.Tag)
	body.Asset = strings.TrimSpace(body.Asset)
	if body.Tag == "" || body.Asset == "" {
		fail(http.StatusBadRequest, "bad_request", "tag and asset are required")
		return
	}

	releases, err := s.officialPlugins(r.Context())
	if err != nil {
		fail(http.StatusBadGateway, "official_plugins_unavailable",
			"could not load official plugins: "+err.Error())
		return
	}
	var asset *officialPluginAsset
	for _, release := range releases {
		if release.Tag != body.Tag {
			continue
		}
		for i := range release.Assets {
			if release.Assets[i].Name == body.Asset {
				asset = &release.Assets[i]
				break
			}
		}
	}
	if asset == nil {
		fail(http.StatusNotFound, "not_found", "official plugin asset is not available")
		return
	}

	progress.send(map[string]any{"stage": "download", "received": 0, "total": asset.Size})
	binary, err := s.downloadOfficialAsset(r.Context(), asset.asset, func(received, total int64) {
		progress.send(map[string]any{"stage": "download", "received": received, "total": total})
	})
	if err != nil {
		fail(http.StatusBadGateway, "official_plugins_unavailable",
			"could not download official plugin: "+err.Error())
		return
	}
	progress.send(map[string]any{"stage": "install"})
	failOfficial := func(err error) {
		status, code, message := officialPluginError(err)
		fail(status, code, message)
	}
	manifest, uploadErr := s.validatePluginUploadErr(r, binary)
	if uploadErr != nil {
		failOfficial(uploadErr)
		return
	}

	if body.ReplaceID > 0 {
		existing, err := s.catalog.GetPlugin(r.Context(), body.ReplaceID)
		if errors.Is(err, catalog.ErrNotFound) {
			fail(http.StatusNotFound, "not_found", "plugin does not exist")
			return
		}
		if err != nil {
			fail(http.StatusInternalServerError, "internal_error", "could not load plugin")
			return
		}
		if existing.OfficialID == "" || existing.OfficialID != manifest.ID {
			fail(http.StatusConflict, "official_plugin_identity",
				"官方插件只能用相同标识的官方包更新")
			return
		}
		if err := s.catalog.ReplaceOfficialPlugin(r.Context(), body.ReplaceID, binary, manifest.ID, manifest.Version); err != nil {
			failOfficial(err)
			return
		}
		succeed(http.StatusOK, map[string]any{"ok": true, "updated": true, "wasm_size": len(binary)})
		return
	}

	name := strings.TrimSuffix(asset.Name, ".croonplugin")
	var plugin catalog.Plugin
	if manifest.ID == "" {
		plugin, err = s.catalog.CreateWasmPlugin(r.Context(), name, binary, "{}")
	} else {
		plugin, err = s.catalog.CreateOfficialPlugin(r.Context(), name, binary, "{}",
			manifest.ContentType, manifest.ID, manifest.Version)
	}
	if err != nil {
		failOfficial(err)
		return
	}
	if progress != nil {
		succeed(http.StatusCreated, map[string]any{"ok": true, "wasm_size": len(binary)})
		return
	}
	writeJSON(w, http.StatusCreated, viewPlugin(plugin))
}

func writeOfficialPluginError(w http.ResponseWriter, err error) {
	status, code, message := officialPluginError(err)
	writeError(w, status, code, message)
}

// officialPluginError 把 catalog 的错误映射成状态码和提示，流式接口也要用到同一套文案。
func officialPluginError(err error) (int, string, string) {
	switch {
	case errors.Is(err, catalog.ErrInvalidWasm):
		return http.StatusBadRequest, "invalid_wasm", "file is not a wasm module"
	case errors.Is(err, catalog.ErrOfficialPluginIdentity) || strings.Contains(err.Error(), "plugin_wasm.official_id"):
		return http.StatusConflict, "official_plugin_exists", "该官方插件已经安装，请替换现有插件文件"
	case strings.Contains(err.Error(), "UNIQUE"):
		return http.StatusConflict, "name_taken", "a plugin with this name already exists"
	default:
		return http.StatusBadRequest, "bad_request", err.Error()
	}
}

// officialPlugins 返回缓存的 Release 列表；上游失败时优先用旧缓存。
func (s *Server) officialPlugins(ctx context.Context) ([]officialPluginRelease, error) {
	s.officialMu.Lock()
	if len(s.officialCache) > 0 && time.Since(s.officialAt) < officialReleaseCacheTTL {
		cached := s.officialCache
		s.officialMu.Unlock()
		return cached, nil
	}
	s.officialMu.Unlock()

	releases, err := s.fetchOfficialPlugins(ctx)
	if err != nil {
		s.officialMu.Lock()
		cached := s.officialCache
		s.officialMu.Unlock()
		if len(cached) > 0 {
			s.logger.Warn("could not refresh official plugin releases", "err", err)
			return cached, nil
		}
		return nil, err
	}
	s.officialMu.Lock()
	s.officialCache, s.officialAt = releases, time.Now()
	s.officialMu.Unlock()
	return releases, nil
}

func (s *Server) fetchOfficialPlugins(ctx context.Context) ([]officialPluginRelease, error) {
	endpoint := strings.TrimRight(s.officialAPI, "/") + "/repos/" + s.officialRepo + "/releases?per_page=20"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "croon-server")
	resp, err := s.officialHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		message, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("GitHub 返回 %d：%s", resp.StatusCode, strings.TrimSpace(string(message)))
	}
	var raw []githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&raw); err != nil {
		return nil, fmt.Errorf("无法解析 Release 列表：%w", err)
	}
	releases := make([]officialPluginRelease, 0, len(raw))
	for _, release := range raw {
		var assets []officialPluginAsset
		for _, asset := range release.Assets {
			if !strings.HasSuffix(asset.Name, ".croonplugin") || asset.Size <= 0 || asset.Size > int64(maxPluginUpload) {
				continue
			}
			assets = append(assets, officialPluginAsset{
				ID:    strings.TrimSuffix(asset.Name, ".croonplugin"),
				Name:  asset.Name,
				Size:  asset.Size,
				asset: asset.ID,
			})
		}
		if len(assets) == 0 {
			continue
		}
		releases = append(releases, officialPluginRelease{
			Tag: release.TagName, Name: release.Name, Assets: assets, preview: release.Draft || release.Prerelease,
		})
	}
	return releases, nil
}

func (s *Server) downloadOfficialAsset(ctx context.Context, id int64, onProgress func(received, total int64)) ([]byte, error) {
	if id <= 0 {
		return nil, errors.New("unknown asset")
	}
	endpoint := fmt.Sprintf("%s/repos/%s/releases/assets/%d",
		strings.TrimRight(s.officialAPI, "/"), s.officialRepo, id)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/octet-stream")
	req.Header.Set("User-Agent", "croon-server")
	resp, err := s.officialHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub 返回 %d", resp.StatusCode)
	}
	total := resp.ContentLength
	buf := make([]byte, 32<<10)
	var binary []byte
	var received int64
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			received += int64(n)
			if received > int64(maxPluginUpload) {
				return nil, errors.New("官方插件包过大")
			}
			binary = append(binary, buf[:n]...)
			if onProgress != nil {
				onProgress(received, total)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return nil, readErr
		}
	}
	return binary, nil
}
