package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"croon/server/internal/catalog"
	"croon/server/internal/officialplugin"
	"croon/server/internal/plugin"
)

type pluginView struct {
	ID              int64           `json:"id"`
	Name            string          `json:"name"`
	Kind            string          `json:"kind"`
	BaseURL         string          `json:"base_url"`
	Config          json.RawMessage `json:"config"`
	Capabilities    []string        `json:"capabilities"`
	Enabled         bool            `json:"enabled"`
	ContentType     string          `json:"content_type"`
	ScrapeDefault   bool            `json:"scrape_default"`
	OfficialID      string          `json:"official_id,omitempty"`
	OfficialVersion string          `json:"official_version,omitempty"`
	WasmSize        int64           `json:"wasm_size"`
	LastSeen        *string         `json:"last_seen"`
}

func viewPlugin(p catalog.Plugin) pluginView {
	cfg := json.RawMessage(p.Config)
	if len(cfg) == 0 || !json.Valid(cfg) {
		cfg = json.RawMessage("{}")
	}
	kind := p.Kind
	if kind == "" {
		kind = catalog.PluginKindHTTP
	}
	return pluginView{
		ID: p.ID, Name: p.Name, Kind: kind, BaseURL: p.BaseURL,
		Config: cfg, Capabilities: p.Capabilities, Enabled: p.Enabled,
		WasmSize: p.WasmSize, LastSeen: p.LastSeen, ContentType: p.ContentType, ScrapeDefault: p.ScrapeDefault,
		OfficialID: p.OfficialID, OfficialVersion: p.OfficialVersion,
	}
}

func (s *Server) listPlugins(w http.ResponseWriter, r *http.Request) {
	list, err := s.catalog.ListPlugins(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list plugins")
		return
	}
	views := make([]pluginView, 0, len(list))
	for _, p := range list {
		views = append(views, viewPlugin(p))
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugins": views})
}

// createPlugin 注册 HTTP 插件：插件是独立服务，服务端 POST {base_url}/scrape。
func (s *Server) createPlugin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name         string   `json:"name"`
		BaseURL      string   `json:"base_url"`
		Token        string   `json:"token"`
		Capabilities []string `json:"capabilities"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}

	p, err := s.catalog.CreatePlugin(r.Context(), body.Name, body.BaseURL, body.Token, body.Capabilities)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "plugin name and base_url are required")
		return
	}
	writeJSON(w, http.StatusCreated, viewPlugin(p))
}

const maxPluginUpload = catalog.MaxPluginWasm + officialplugin.MaxOverhead

// createWasmPlugin 用表单上传自定义 WASM 或官方插件包。
func (s *Server) createWasmPlugin(w http.ResponseWriter, r *http.Request) {
	// 留 1MB 给表单其它字段，二进制本身由下面的 LimitReader 再卡一次。
	r.Body = http.MaxBytesReader(baseResponseWriter(w), r.Body, int64(maxPluginUpload)+(1<<20))
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request",
			"expected multipart/form-data with a name and a file field")
		return
	}

	name := strings.TrimSpace(r.FormValue("name"))
	config := strings.TrimSpace(r.FormValue("config"))
	if name == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "name is required")
		return
	}

	file, _, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "file is required")
		return
	}
	defer file.Close()

	binary, err := io.ReadAll(io.LimitReader(file, int64(maxPluginUpload)+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "could not read the uploaded file")
		return
	}
	if len(binary) > maxPluginUpload {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "wasm module is too large")
		return
	}
	manifest, ok := s.validatePluginUpload(w, r, binary)
	if !ok {
		return
	}

	var p catalog.Plugin
	if manifest.ID == "" {
		p, err = s.catalog.CreateWasmPlugin(r.Context(), name, binary, config)
	} else {
		p, err = s.catalog.CreateOfficialPlugin(r.Context(), name, binary, config, manifest.ContentType, manifest.ID, manifest.Version)
	}
	if err != nil {
		switch {
		case errors.Is(err, catalog.ErrInvalidWasm):
			writeError(w, http.StatusBadRequest, "invalid_wasm", "file is not a wasm module")
		case strings.Contains(err.Error(), "plugin_wasm.official_id"):
			writeError(w, http.StatusConflict, "official_plugin_exists", "该官方插件已经安装，请替换现有插件文件")
		case strings.Contains(err.Error(), "UNIQUE"):
			writeError(w, http.StatusConflict, "name_taken", "a plugin with this name already exists")
		default:
			writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		}
		return
	}
	writeJSON(w, http.StatusCreated, viewPlugin(p))
}

// replacePluginWasm 直接传二进制替换已有插件（升级插件时用）。
func (s *Server) replacePluginWasm(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	r.Body = http.MaxBytesReader(baseResponseWriter(w), r.Body, int64(maxPluginUpload)+1)
	binary, err := io.ReadAll(io.LimitReader(r.Body, int64(maxPluginUpload)+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "could not read the request body")
		return
	}
	if len(binary) > maxPluginUpload {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "wasm module is too large")
		return
	}
	manifest, ok := s.validatePluginUpload(w, r, binary)
	if !ok {
		return
	}

	if manifest.ID == "" {
		err = s.catalog.ReplacePluginWasm(r.Context(), id, binary)
	} else {
		err = s.catalog.ReplaceOfficialPlugin(r.Context(), id, binary, manifest.ID, manifest.Version)
	}
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "plugin does not exist")
		return
	}
	if err != nil {
		if errors.Is(err, catalog.ErrOfficialPluginIdentity) || strings.Contains(err.Error(), "plugin_wasm.official_id") {
			writeError(w, http.StatusConflict, "official_plugin_identity", "官方插件只能用相同标识的官方包更新，且不能重复安装")
			return
		}
		if errors.Is(err, catalog.ErrInvalidWasm) {
			writeError(w, http.StatusBadRequest, "invalid_wasm", "file is not a wasm module")
			return
		}
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "wasm_size": len(binary)})
}

// pluginUploadError 让上传校验既能直接写 HTTP 错误，也能在流式接口里当成一条进度行发出。
type pluginUploadError struct {
	status  int
	code    string
	message string
}

func (e *pluginUploadError) Error() string { return e.message }

func (s *Server) validatePluginUpload(w http.ResponseWriter, r *http.Request, binary []byte) (officialplugin.Manifest, bool) {
	manifest, err := s.validatePluginUploadErr(r, binary)
	if err != nil {
		var uploadErr *pluginUploadError
		if errors.As(err, &uploadErr) {
			writeError(w, uploadErr.status, uploadErr.code, uploadErr.message)
		} else {
			writeError(w, http.StatusBadRequest, "invalid_wasm", err.Error())
		}
		return manifest, false
	}
	return manifest, true
}

func (s *Server) validatePluginUploadErr(r *http.Request, binary []byte) (officialplugin.Manifest, error) {
	var manifest officialplugin.Manifest
	wasm := binary
	if officialplugin.IsPackage(binary) {
		var err error
		manifest, wasm, err = s.official.Open(binary, catalog.MaxPluginWasm)
		if err != nil {
			return manifest, &pluginUploadError{http.StatusBadRequest, "invalid_official_plugin", err.Error()}
		}
		defer clear(wasm)
	} else if len(binary) > catalog.MaxPluginWasm {
		return manifest, &pluginUploadError{http.StatusRequestEntityTooLarge, "too_large", "wasm module is too large"}
	}
	if err := s.plugins.ValidateWasm(r.Context(), wasm); err != nil {
		return manifest, &pluginUploadError{http.StatusBadRequest, "invalid_wasm", err.Error()}
	}
	return manifest, nil
}

func (s *Server) pluginWasm(ctx context.Context, id int64) ([]byte, error) {
	binary, err := s.catalog.PluginWasm(ctx, id)
	if err != nil || !officialplugin.IsPackage(binary) {
		return binary, err
	}
	_, wasm, err := s.official.Open(binary, catalog.MaxPluginWasm)
	return wasm, err
}

// patchPlugin 改启用状态或配置。配置是插件自定义的 JSON，服务端不解释。
func (s *Server) patchPlugin(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	var body struct {
		Enabled       *bool           `json:"enabled"`
		Config        json.RawMessage `json:"config"`
		ContentType   *string         `json:"content_type"`
		ScrapeDefault *bool           `json:"scrape_default"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}

	patch := catalog.PluginPatch{Enabled: body.Enabled, ContentType: body.ContentType, ScrapeDefault: body.ScrapeDefault}
	if len(body.Config) > 0 {
		cfg := string(body.Config)
		patch.Config = &cfg
	}

	p, err := s.catalog.UpdatePlugin(r.Context(), id, patch)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "plugin does not exist")
		return
	}
	if errors.Is(err, catalog.ErrOfficialContentType) {
		writeError(w, http.StatusConflict, "official_plugin_content_type", err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, viewPlugin(p))
}

func (s *Server) deletePlugin(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	err := s.catalog.DeletePlugin(r.Context(), id)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "plugin does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not delete plugin")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// scrapeWork 向所有启用的插件询问这本书的元数据候选。
func (s *Server) scrapeWork(w http.ResponseWriter, r *http.Request) {
	workID, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	work, err := s.catalog.GetWork(r.Context(), workID)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "work does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load work")
		return
	}

	plugins, err := s.catalog.EnabledPlugins(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load plugins")
		return
	}

	var request scrapeOptions
	if r.ContentLength != 0 && !decodeJSON(w, r, &request) {
		return
	}
	ctx := r.Context()
	rules, ok := s.readScrapeNameRules(w, r, work.ContentType)
	if !ok {
		return
	}
	request.nameRules = rules
	providers := workScrapePlugins(plugins, work.ContentType, request)
	candidates, failures, _ := s.scrapeWorkCandidates(ctx, work, providers, request)
	if work.ContentType == catalog.ContentAudiobook && len(providers) > 0 && len(candidates) == 0 && ctx.Err() == nil {
		reason := scrapeFailureReason("没有匹配的有声书", failures, nil)
		if err := s.recordScrapeResult(ctx, catalog.ScrapeTarget{WorkID: work.ID}, reason); err != nil {
			writeError(w, 500, "internal_error", "could not save scrape result")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"candidates": candidates, "failures": failures})
}

type scrapeOptions struct {
	PluginID  int64 `json:"plugin_id"`
	Fallback  bool  `json:"fallback"`
	nameRules []compiledScrapeNameRule
}

func workScrapePlugins(plugins []catalog.Plugin, contentType string, request scrapeOptions) []catalog.Plugin {
	var sources []catalog.Plugin
	for _, p := range plugins {
		if p.ContentType != contentType || (request.PluginID != 0 && !request.Fallback && p.ID != request.PluginID) {
			continue
		}
		sources = append(sources, p)
	}
	if request.PluginID != 0 && request.Fallback || request.PluginID == 0 && contentType == catalog.ContentAudiobook {
		for i, p := range sources {
			if p.ID == request.PluginID || request.PluginID == 0 && p.ScrapeDefault {
				sources[0], sources[i] = sources[i], sources[0]
				break
			}
		}
	}
	return sources
}

func (s *Server) lookupWorkCandidates(ctx context.Context, work catalog.Work, sources []catalog.Plugin, request scrapeOptions) ([]plugin.Candidate, []string, *plugin.Query) {
	s.logger.Info("开始刮削", "category", "plugin", "work_id", work.ID, "title", work.Title)
	failures := []string{}
	if len(sources) == 0 {
		failures = append(failures, "no scrape plugins are enabled")
		s.logger.Warn("刮削失败：没有适用的已启用插件", "category", "plugin", "work_id", work.ID, "title", work.Title)
	}
	candidates := []plugin.Candidate{}
	names := workScrapeNameQueries(work, request.nameRules)
	// 已经保存为纯书名的作品，再次刮削时仍用已知演播账号核对。
	if len(names) == 0 && work.ContentType == catalog.ContentAudiobook && strings.TrimSpace(work.Narrator) != "" {
		title, credit := audiobookCompatibilityLookup(work.Title, work.Narrator)
		names = []plugin.Query{{Title: title, Narrator: credit}}
	}
	var unsigned []plugin.Candidate
	var fallbackName *plugin.Query
	for _, query := range names {
		for _, p := range sources {
			if ctx.Err() != nil {
				break
			}
			matches, pending, err := s.scrapeNamedWork(ctx, work, p, query)
			if len(pending) > 0 && (fallbackName == nil || *fallbackName == query) {
				fallbackName = &query
				unsigned = append(unsigned, pending...)
			}
			if err != nil {
				failures = append(failures, p.Name+": "+err.Error())
				continue
			}
			candidates = append(candidates, matches...)
			if request.PluginID != 0 && request.Fallback && len(matches) > 0 {
				break
			}
		}
		if len(candidates) > 0 {
			s.logger.Info("自定义规则找到刮削候选", "category", "plugin", "work_id", work.ID, "title", work.Title, "query_title", query.Title, "candidates", len(candidates))
			return candidates, failures, &query
		}
	}
	if fallbackName != nil {
		return unsigned, failures, fallbackName
	}
	// 已拆分的目录名不能再作为书名发给插件，否则作者又会混入检索词。
	if len(names) > 0 {
		return candidates, failures, nil
	}
	for _, p := range sources {
		if ctx.Err() != nil {
			break
		}
		src, err := s.workScrapeSource(ctx, p)
		if err != nil {
			failures = append(failures, p.Name+": "+err.Error())
			continue
		}
		queries := []string{work.Title}
		if key := scrapeTitleKey(work.Title); key != "" && !strings.EqualFold(key, strings.TrimSpace(work.Title)) {
			queries = append(queries, key)
		}
		if series := scrapeSeriesQuery(work.Title); series != "" {
			seen := false
			for _, q := range queries {
				if strings.EqualFold(strings.TrimSpace(q), series) {
					seen = true
					break
				}
			}
			if !seen {
				queries = append(queries, series)
			}
		}
		var matched []plugin.Candidate
		for _, title := range queries {
			items, err := s.plugins.ScrapeSource(ctx, src, plugin.Query{Title: title, Narrator: work.Narrator})
			if err != nil {
				failures = append(failures, src.Plugin.Name+": "+err.Error())
				break
			}
			for _, item := range items {
				if sameScrapeTitle(work.Title, item.Title) && matchesBookVolume(work.Title, item.Title) && !derivedBook(work.Title, item.Title) {
					if !item.ReferenceOnly {
						fillAudiobookCredits(work, &item)
					} else if normalizeScrapeScore(work.Title) != normalizeScrapeScore(item.Title) {
						continue
					}
					matched = append(matched, item)
				}
			}
			if len(matched) > 0 {
				break
			}
		}
		s.catalog.TouchPlugin(ctx, src.Plugin.ID)
		if len(matched) == 0 {
			s.logger.Info("插件未找到匹配结果", "category", "plugin", "work_id", work.ID, "title", work.Title, "plugin", src.Plugin.Name)
		}
		candidates = append(candidates, matched...)
		if request.PluginID != 0 && request.Fallback && len(matched) > 0 {
			break
		}
	}
	if len(candidates) == 0 && work.ContentType == catalog.ContentAudiobook {
		if title, credit := audiobookCompatibilityLookup(work.Title, work.Narrator); credit != "" {
			for _, p := range sources {
				if ctx.Err() != nil {
					break
				}
				if !supportsAudiobookCreditLookup(p) {
					continue
				}
				item, err := s.scrapeAudiobookByCredit(ctx, work, p, title, credit)
				if err != nil {
					failures = append(failures, p.Name+": "+err.Error())
					continue
				}
				if item != nil {
					candidates = append(candidates, *item)
					break
				}
			}
		}
	}
	for _, failure := range failures {
		s.logger.Warn("插件刮削失败", "category", "plugin", "work_id", work.ID, "title", work.Title, "error", failure)
	}
	if len(candidates) == 0 {
		s.logger.Info("刮削完成：没有同名结果", "category", "plugin", "work_id", work.ID, "title", work.Title)
	} else {
		s.logger.Info("刮削完成：找到候选", "category", "plugin", "work_id", work.ID, "title", work.Title, "candidates", len(candidates))
	}

	return candidates, failures, nil
}

func (s *Server) scrapeNamedWork(ctx context.Context, work catalog.Work, p catalog.Plugin, query plugin.Query) ([]plugin.Candidate, []plugin.Candidate, error) {
	// 官方插件先按书名和主播账号核对，简介中的演播署名未必是账号名。
	if query.Narrator != "" && supportsAudiobookCreditLookup(p) {
		item, err := s.scrapeAudiobookByCredit(ctx, work, p, query.Title, query.Narrator)
		if err != nil {
			return nil, nil, err
		}
		if item != nil {
			applyNamedCredits(item, query)
			s.catalog.TouchPlugin(ctx, p.ID)
			return []plugin.Candidate{*item}, nil, nil
		}
	}
	source, err := s.workScrapeSource(ctx, p)
	if err != nil {
		return nil, nil, err
	}
	// 作者只属于本地资料，不传给插件，也不参与候选校验。
	items, err := s.plugins.ScrapeSource(ctx, source, plugin.Query{Title: query.Title, Narrator: query.Narrator})
	s.catalog.TouchPlugin(ctx, p.ID)
	if err != nil {
		return nil, nil, err
	}
	matches, unsigned := matchNamedCandidates(work, query, items)
	// 部分平台对「书名+演播」这类长检索词经常直接空手而归，
	// 插件在带演播时又会过滤掉没写署名的版本；两边都落空时再按纯书名检索一遍，
	// 没写署名的结果只会进 unsigned，留到所有规则都试完再兜底。
	if len(matches) == 0 && len(unsigned) == 0 && work.ContentType == catalog.ContentAudiobook && query.Narrator != "" {
		retried, retryErr := s.plugins.ScrapeSource(ctx, source, plugin.Query{Title: query.Title})
		if retryErr != nil && len(items) == 0 {
			return nil, nil, retryErr
		}
		items = append(items, retried...)
		more, pending := matchNamedCandidates(work, query, retried)
		matches = append(matches, more...)
		unsigned = append(unsigned, pending...)
	}
	// 同名分册可能挤掉整套结果，只在官方插件返回多册且未核实演播者时补查一次合集。
	if len(matches) == 0 && supportsAudiobookCreditLookup(p) && query.Narrator != "" && !strings.Contains(query.Title, "合集") && numberedBook.FindString(query.Title) == "" {
		volumes := 0
		for _, item := range items {
			if strings.HasPrefix(item.Title, query.Title+"|") {
				volumes++
			}
		}
		if volumes >= 2 {
			series, retryErr := s.plugins.ScrapeSource(ctx, source, plugin.Query{Title: query.Title + "系列大合集", Narrator: query.Narrator})
			if retryErr != nil && len(unsigned) == 0 {
				return nil, nil, retryErr
			}
			matches, _ = matchNamedCandidates(work, query, series)
		}
	}
	return matches, unsigned, nil
}

func matchNamedCandidates(work catalog.Work, query plugin.Query, items []plugin.Candidate) ([]plugin.Candidate, []plugin.Candidate) {
	var matches, unsigned []plugin.Candidate
	for _, item := range items {
		if !sameScrapeTitle(query.Title, item.Title) || !matchesBookVolume(query.Title, item.Title) || derivedBook(query.Title, item.Title) {
			continue
		}
		// 参考书目只按完整书名匹配，保留资料来源，不把讲书人当成原著演播者。
		if item.ReferenceOnly {
			if normalizeScrapeScore(query.Title) == normalizeScrapeScore(item.Title) {
				item.Narrator = ""
				unsigned = append(unsigned, item)
			}
			continue
		}
		fillAudiobookCredits(work, &item)
		// 发布账号只作核对，不用它覆盖作品已有的演播署名。
		if item.Narrator == "" && query.Narrator != "" && normalizeScrapeScore(item.Publisher) == normalizeScrapeScore(query.Narrator) {
			item.Narrator = query.Narrator
		}
		// 标题里点名的演播者比简介里抠出来的更可靠，即使已经填过也以标题为准。
		if query.Narrator != "" && work.ContentType == catalog.ContentAudiobook && titleNamesCredit(item.Title, query.Narrator) {
			item.Narrator = query.Narrator
		}
		if item.Narrator == "" && query.Narrator != "" && work.ContentType == catalog.ContentAudiobook {
			parts := strings.FieldsFunc(item.Title, func(r rune) bool { return strings.ContainsRune("|｜丨（()）【】", r) })
			edition := false
			for i, part := range parts {
				if i == 0 {
					continue
				}
				label := strings.TrimSpace(part)
				if rest, ok := cutScrapeCredit(label, query.Narrator); ok && narratorTitleTail(rest) {
					item.Narrator = query.Narrator
					break
				}
				if strings.HasSuffix(label, "经典版") || strings.Contains(label, "工作室") || strings.HasSuffix(label, "有声版") {
					edition = true
				}
			}
			// 缺少署名不等于署名冲突：同名但没写演播的版本先留着，
			// 等所有规则和插件核对完，没有更合适的再拿出来。
			if item.Narrator == "" && !edition {
				unsigned = append(unsigned, item)
				continue
			}
		}
		if !matchesNameCredit(query.Narrator, item.Narrator) {
			// 别的账号明确署名时直接排除，避免把别的版本当成这本书。
			continue
		}
		item.MatchScore = bookMatchScore(query.Title, query.Narrator, item)
		applyNamedCredits(&item, query)
		matches = append(matches, item)
	}
	return matches, unsigned
}

// 标题里演播账号后面常跟「演播」「播讲」「工作室」「经典版」这类说明，
// 或者直接跟 &、/ 等分隔符列出其他演播者。
func narratorTitleTail(rest string) bool {
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return true
	}
	for _, separator := range []string{"&", "＆", "+", "＋", "/", "／", "、", "，", ",", "和", "与", "及"} {
		if strings.HasPrefix(rest, separator) {
			return true
		}
	}
	for _, tail := range []string{"经典版", "有声版", "工作室", "领衔", "执导", "导演", "献声", "演播", "播讲", "主播", "主讲", "讲述", "朗读", "领读", "配音", "单播", "多播", "演绎", "出品", "版"} {
		if strings.HasPrefix(rest, tail) {
			return true
		}
	}
	return false
}

// cutScrapeCredit 从标题片段开头切出演播账号。
// 目录里常写完整账号名（「讲故事的周默」「小嘛小安可」），标题只写核心名字
// （「周默」「安可」），所以除了完整名字，也按前缀逐段尝试账号名的后缀。
func cutScrapeCredit(label, narrator string) (string, bool) {
	if rest, ok := strings.CutPrefix(label, narrator); ok {
		return rest, true
	}
	runes := []rune(narrator)
	for i := 1; i+2 <= len(runes); i++ {
		if rest, ok := strings.CutPrefix(label, string(runes[i:])); ok {
			return rest, true
		}
	}
	return "", false
}

func applyNamedCredits(item *plugin.Candidate, name plugin.Query) {
	if name.Author != "" {
		item.Author = name.Author
	}
	if name.Narrator != "" {
		item.Narrator = name.Narrator
	}
}

func matchesNameCredit(wanted, actual string) bool {
	if wanted == "" {
		return true
	}
	wanted = scrapeCreditName(wanted)
	if similarScrapeCredit(wanted, normalizeScrapeScore(actual)) {
		return true
	}
	// 平台常把多人署名写成「子铭&陌上&莱兮」，逐个比对才不会判成冲突。
	for _, name := range scrapeCreditNames(actual) {
		if similarScrapeCredit(wanted, name) {
			return true
		}
	}
	return false
}

// scrapeCreditName 去掉署名里不成名的前缀（CV、声优），只留名字本身。
func scrapeCreditName(credit string) string {
	name := normalizeScrapeScore(credit)
	for _, prefix := range []string{"cv", "声优", "配音员", "配音"} {
		name = strings.TrimPrefix(name, prefix)
	}
	return name
}

// scrapeCreditNames 把多人署名拆成单个名字。
func scrapeCreditNames(credit string) []string {
	fields := strings.FieldsFunc(credit, func(r rune) bool {
		return strings.ContainsRune("&＆、/／,，+＋和与及|｜丨 ()（）【】", r)
	})
	names := make([]string, 0, len(fields))
	for _, field := range fields {
		if name := scrapeCreditName(field); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// titleNamesCredit 判断专辑标题的片段里是否点名了这位演播者。
func titleNamesCredit(title, narrator string) bool {
	if narrator == "" {
		return false
	}
	parts := strings.FieldsFunc(title, func(r rune) bool { return strings.ContainsRune("|｜丨（()）【】", r) })
	for i, part := range parts {
		if i == 0 {
			continue
		}
		if rest, ok := cutScrapeCredit(strings.TrimSpace(part), narrator); ok && narratorTitleTail(rest) {
			return true
		}
	}
	return false
}

func (s *Server) workScrapeSource(ctx context.Context, p catalog.Plugin) (plugin.Source, error) {
	source := plugin.Source{Plugin: p}
	var err error
	if p.Kind == catalog.PluginKindWasm {
		source.Wasm, err = s.pluginWasm(ctx, p.ID)
	}
	return source, err
}

func supportsAudiobookCreditLookup(p catalog.Plugin) bool {
	return p.Kind == catalog.PluginKindWasm && (p.OfficialID == "croon-audiobook-scraper" || p.OfficialID == "audiobook")
}

func (s *Server) scrapeAudiobookByCredit(ctx context.Context, work catalog.Work, p catalog.Plugin, title, credit string) (*plugin.Candidate, error) {
	bin, err := s.pluginWasm(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	items, err := s.plugins.ScrapeSource(ctx, plugin.Source{Plugin: p, Wasm: bin}, plugin.Query{
		Title: title, Narrator: credit, Compatibility: true,
	})
	if err != nil {
		return nil, err
	}
	// Older official versions may ignore the query flag.
	if len(items) == 1 && items[0].Compatibility && strings.EqualFold(items[0].Title, title) {
		fillAudiobookCredits(work, &items[0])
		items[0].Narrator = credit
		return &items[0], nil
	}
	return nil, nil
}

type scrapeWorkUpdate struct {
	ReferenceOnly   bool   `json:"reference_only,omitempty"`
	Title           string `json:"title"`
	Author          string `json:"author"`
	Narrator        string `json:"narrator"`
	Summary         string `json:"summary"`
	CoverURL        string `json:"cover_url"`
	ReplaceMetadata bool   `json:"replace_metadata"`
}

func (s *Server) applyScrape(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var body scrapeWorkUpdate
	if !decodeJSON(w, r, &body) {
		return
	}
	work, err := s.catalog.GetWork(r.Context(), id)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, 404, "not_found", "work does not exist")
		return
	}
	if err != nil {
		writeError(w, 500, "internal_error", "could not load work")
		return
	}
	rules, ok := s.readScrapeNameRules(w, r, work.ContentType)
	if !ok {
		return
	}
	var name *plugin.Query
	for _, q := range workScrapeNameQueries(work, rules) {
		if sameScrapeTitle(q.Title, body.Title) {
			name = &q
			break
		}
	}
	if name == nil && !sameScrapeTitle(work.Title, body.Title) {
		writeError(w, 400, "title_mismatch", "candidate title does not match work")
		return
	}
	ctx := r.Context()
	updated, err := s.applyWorkScrape(ctx, work, body, name)
	if work.ContentType == catalog.ContentAudiobook && ctx.Err() == nil {
		if saveErr := s.recordScrapeResult(ctx, catalog.ScrapeTarget{WorkID: id}, scrapeFailureReason("", nil, err)); saveErr != nil && err == nil {
			writeError(w, 500, "internal_error", "could not save scrape result")
			return
		}
	}
	if err != nil {
		var coverError *scrapeCoverError
		if errors.As(err, &coverError) {
			writeError(w, 400, "cover_error", err.Error())
		} else {
			writeError(w, 500, "internal_error", "could not apply metadata")
		}
		return
	}
	writeJSON(w, 200, s.viewWork(updated))
}

type scrapeCoverError struct{ cause error }

func (e *scrapeCoverError) Error() string { return "could not download cover: " + e.cause.Error() }

func (s *Server) applyWorkScrape(ctx context.Context, work catalog.Work, body scrapeWorkUpdate, name *plugin.Query) (catalog.Work, error) {
	candidate := plugin.Candidate{Title: body.Title, Author: body.Author, Narrator: body.Narrator, Summary: body.Summary}
	if body.ReferenceOnly {
		candidate.Narrator = ""
	} else {
		fillAudiobookCredits(work, &candidate)
	}
	patch := catalog.WorkPatch{}
	locked := work.MetadataLocked
	if name != nil && work.ContentType == catalog.ContentAudiobook && locked&catalog.LockTitle == 0 {
		applyNamedCredits(&candidate, *name)
		// 只把「书名-演播者」这种原始目录名截成书名，不拿目录名改写已经正确的书名。
		if work.Title != name.Title && strings.HasPrefix(strings.TrimSpace(work.Title), name.Title) {
			patch.Title = &name.Title
		}
	} else if name != nil && work.ContentType == catalog.ContentAudiobook {
		applyNamedCredits(&candidate, *name)
	}
	body.Author, body.Narrator = candidate.Author, candidate.Narrator
	if locked&catalog.LockAuthor == 0 && (body.ReplaceMetadata || strings.TrimSpace(work.Author) == "") && strings.TrimSpace(body.Author) != "" {
		patch.Author = &body.Author
	}
	if locked&catalog.LockNarrator == 0 && (body.ReplaceMetadata || strings.TrimSpace(work.Narrator) == "") && strings.TrimSpace(body.Narrator) != "" {
		patch.Narrator = &body.Narrator
	}
	if locked&catalog.LockSummary == 0 && (body.ReplaceMetadata || strings.TrimSpace(work.Summary) == "") && strings.TrimSpace(body.Summary) != "" {
		patch.Summary = &body.Summary
	}
	if body.CoverURL != "" && locked&catalog.LockCover == 0 {
		path, hash, err := s.storeScrapeCover(ctx, fmt.Sprint(work.ID), body.CoverURL)
		if err != nil {
			s.logger.Warn("应用封面失败", "category", "plugin", "work_id", work.ID, "title", work.Title, "error", err.Error())
			return catalog.Work{}, &scrapeCoverError{err}
		}
		patch.CoverPath = &path
		patch.CoverHash = &hash
	}
	updated, err := s.catalog.UpdateWork(ctx, work.ID, patch)
	if err != nil {
		return catalog.Work{}, fmt.Errorf("could not apply metadata: %w", err)
	}
	if patch.CoverPath != nil || patch.Title != nil || patch.Author != nil || patch.Narrator != nil || patch.Summary != nil {
		if err := s.catalog.RecordWorkUpsert(ctx, updated, updated.CoverHash); err != nil {
			s.logger.Warn("记录作品资料变更失败", "category", "plugin", "work_id", work.ID, "error", err.Error())
		}
	}
	s.logger.Info("刮削结果已应用", "category", "plugin", "work_id", work.ID, "title", work.Title, "cover", body.CoverURL != "")
	s.emit(ctx, "work.updated", map[string]any{"work_id": work.ID})
	return updated, nil
}

func (s *Server) storeScrapeCover(ctx context.Context, key, raw string) (string, string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", "", fmt.Errorf("invalid URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", "", err
	}
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCoverBytes+1))
	if err != nil || len(data) > maxCoverBytes {
		return "", "", fmt.Errorf("invalid image size")
	}
	ext := map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/gif": ".gif", "image/webp": ".webp"}[http.DetectContentType(data)]
	if ext == "" {
		return "", "", fmt.Errorf("unsupported image")
	}
	dir := filepath.Join(s.dataDir, "covers")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", "", err
	}
	f, err := os.CreateTemp(dir, ".scrape-*")
	if err != nil {
		return "", "", err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		f.Close()
		return "", "", err
	}
	if err = f.Close(); err != nil {
		return "", "", err
	}
	name := key + ext
	if err = os.Rename(f.Name(), filepath.Join(dir, name)); err != nil {
		return "", "", err
	}
	return "covers/" + name, coverHash(data), nil
}
