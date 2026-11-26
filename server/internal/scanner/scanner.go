package scanner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"croon/server/internal/catalog"
)

var audioExts = map[string]bool{
	".mp3": true, ".m4a": true, ".m4b": true, ".mp4": true,
	".wav": true, ".flac": true, ".ogg": true, ".opus": true,
	".aac": true, ".wma": true, ".ape": true, ".aiff": true,
}

const (
	strmExt = ".strm"
	// strmPrefix 标记「这是一个 .strm 指针文件」，播放时再读它指向的地址。
	strmPrefix = "strm:"

	probeTimeout = 15 * time.Second
	probeBatch   = 200
)

// Prober 抽象「读取音频时长」。没有 ffprobe 时用 NoopProber，时长留 0。
type Prober interface {
	Duration(ctx context.Context, path string) (time.Duration, error)
}

type Scanner struct {
	repo     *catalog.Repo
	prober   Prober
	workers  int
	logger   *slog.Logger
	vaultKey []byte
	probeCh  chan struct{}
	wg       sync.WaitGroup

	statusMu sync.Mutex
	status   map[int64]ScanStatus
	probe    ScanStatus
}

// ScanStatus 是给界面看的扫描进度。
type ScanStatus struct {
	Active    bool   `json:"active"`
	Phase     string `json:"phase"` // idle | index | probe | done
	Processed int    `json:"processed"`
	Total     int    `json:"total"`
	Works     int    `json:"works"`
	Tracks    int    `json:"tracks"`
	Error     string `json:"error,omitempty"`
}

func New(repo *catalog.Repo, prober Prober, workers int, logger *slog.Logger) *Scanner {
	if prober == nil {
		prober = NoopProber{}
	}
	if workers <= 0 {
		workers = 4
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Scanner{
		repo:    repo,
		prober:  prober,
		workers: workers,
		logger:  logger,
		probeCh: make(chan struct{}, 1),
		status:  map[int64]ScanStatus{},
	}
}

// WithVaultKey 注入用于解密远程凭据的密钥。只有 webdav 源需要它。
func (s *Scanner) WithVaultKey(key []byte) *Scanner {
	s.vaultKey = key
	return s
}

type Result struct {
	Works   int
	Tracks  int
	Skipped int // 指纹未变、整目录跳过的作品数
}

// fileEntry 是扫描时对单个文件的快照，够用来判断「有没有变」。
type fileEntry struct {
	Path    string
	Size    int64
	ModTime int64 // UnixNano；远程文件为 0
}

// ScanSource 只做索引：走目录、取 stat、比对指纹、落库。
// 全程不读取音频内容，所以几千个文件也是毫秒级。
//
// 时长由后台任务补（见 StartProbeWorker），播放不依赖它。
//
// 增量规则：
//   - 整目录指纹没变 → 直接跳过
//   - 指纹变了 → 按文件路径增量同步音轨，音轨 id 保持稳定
func (s *Scanner) ScanSource(ctx context.Context, sourceID int64) (Result, error) {
	src, err := s.repo.GetSource(ctx, sourceID)
	if err != nil {
		return Result{}, err
	}

	if src.Kind == "webdav" {
		return s.scanWebDAV(ctx, src)
	}

	root, err := filepath.Abs(src.RootPath)
	if err != nil {
		return Result{}, fmt.Errorf("resolve source root: %w", err)
	}

	info, err := os.Stat(root)
	if err != nil {
		return Result{}, fmt.Errorf("stat source root: %w", err)
	}
	if !info.IsDir() {
		return Result{}, fmt.Errorf("source root is not a directory: %s", root)
	}

	files, err := collectAudio(root)
	if err != nil {
		return Result{}, err
	}

	groups, err := groupByDir(root, files)
	if err != nil {
		return Result{}, err
	}

	// book 模式：源根下的一级目录各算一部作品，内部再分卷也不会被切开。
	if src.Layout == "book" {
		groups = regroupByTop(groups)
	}

	s.updateStatus(sourceID, func(st *ScanStatus) {
		*st = ScanStatus{Active: true, Phase: "index", Total: len(groups)}
	})

	var result Result
	for relDir, entries := range groups {
		result.Works++

		// 按相对源根的路径排序：001-400/001 → 401-800/001 才能接上。
		sort.Slice(entries, func(i, j int) bool {
			return naturalLess(relTo(root, entries[i].Path), relTo(root, entries[j].Path))
		})

		stamp := stampOf(entries)

		_, prevStamp, prevCount, found, err := s.repo.WorkMeta(ctx, src.ID, relDir)
		if err != nil {
			return result, err
		}
		if found && prevStamp == stamp && prevCount == len(entries) {
			result.Tracks += prevCount
			result.Skipped++
			continue
		}

		title := src.Title
		if relDir != "." {
			title = filepath.Base(relDir)
		}

		workID, err := s.repo.UpsertWork(ctx, src.ID, relDir, title)
		if err != nil {
			return result, err
		}

		tracks := make([]catalog.Track, 0, len(entries))
		for i, e := range entries {
			var size int64
			if !isStrmFile(e.Path) {
				size = e.Size // .strm 本身的字节数对用户没意义
			}

			tracks = append(tracks, catalog.Track{
				Ordinal:     i + 1,
				Title:       trackTitle(root, relDir, e.Path),
				FilePath:    trackKey(e.Path),
				ByteSize:    size,
				SourceMTime: e.ModTime,
			})
		}

		if err := s.repo.SyncTracks(ctx, workID, tracks); err != nil {
			return result, err
		}
		if err := s.repo.SetWorkStamp(ctx, workID, stamp); err != nil {
			return result, err
		}
		result.Tracks += len(tracks)

		s.updateStatus(sourceID, func(st *ScanStatus) {
			st.Processed = result.Works
			st.Works = result.Works
			st.Tracks = result.Tracks
		})
	}

	if err := s.repo.MarkScanned(ctx, src.ID); err != nil {
		return result, err
	}

	// 切换分组方式或删目录后，库里可能残留上次的作品，一并清掉。
	keep := make([]string, 0, len(groups))
	for relDir := range groups {
		keep = append(keep, relDir)
	}
	if err := s.repo.DeleteStaleWorks(ctx, src.ID, keep); err != nil {
		s.logger.Warn("delete stale works failed", "source_id", src.ID, "err", err)
	}

	s.updateStatus(sourceID, func(st *ScanStatus) {
		st.Active = false
		st.Phase = "done"
		st.Processed = st.Total
		st.Works = result.Works
		st.Tracks = result.Tracks
	})

	// 索引完成，把时长探测丢给后台，立即返回。
	s.scheduleProbe()

	s.logger.Info("scan finished",
		"source_id", src.ID,
		"works", result.Works,
		"tracks", result.Tracks,
		"skipped", result.Skipped,
	)
	return result, nil
}

// StartProbeWorker 启动后台探测协程。传进来的 ctx 应当长于单个请求。
func (s *Scanner) StartProbeWorker(ctx context.Context) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.probeCh:
				s.probePending(ctx)
			}
		}
	}()
}

// Wait 等后台任务收尾。关停时要在关闭数据库之前调用，
// 否则探测协程会撞上 "database is closed"。
func (s *Scanner) Wait() {
	s.wg.Wait()
}

func (s *Scanner) scheduleProbe() {
	select {
	case s.probeCh <- struct{}{}:
	default: // 已经有待处理的探测任务，合并
	}
}

// Status 返回某个源当前的扫描进度。探测是全局任务，会被合并进来。
func (s *Scanner) Status(sourceID int64) ScanStatus {
	s.statusMu.Lock()
	defer s.statusMu.Unlock()

	st := s.status[sourceID]
	if st.Phase == "" {
		st = ScanStatus{Phase: "idle"}
	}
	if s.probe.Active {
		st.Active = true
		st.Phase = "probe"
		st.Processed = s.probe.Processed
		st.Total = s.probe.Total
	}
	return st
}

func (s *Scanner) updateStatus(sourceID int64, mutate func(*ScanStatus)) {
	s.statusMu.Lock()
	defer s.statusMu.Unlock()
	st := s.status[sourceID]
	mutate(&st)
	s.status[sourceID] = st
}

// ProbeNow 同步跑一轮探测，仅供测试和手动触发使用。
func (s *Scanner) ProbeNow(ctx context.Context) {
	s.probePending(ctx)
}

func (s *Scanner) probePending(ctx context.Context) {
	total, err := s.repo.CountPendingProbes(ctx)
	if err != nil {
		s.logger.Warn("count pending probes failed", "err", err)
		return
	}
	if total == 0 {
		return
	}

	done := 0
	s.setProbe(ScanStatus{Active: true, Phase: "probe", Total: total})
	defer func() {
		s.setProbe(ScanStatus{Active: false, Phase: "done", Processed: done, Total: total})
	}()

	for {
		if ctx.Err() != nil {
			return
		}

		refs, err := s.repo.TracksMissingDuration(ctx, probeBatch)
		if err != nil {
			s.logger.Warn("load pending probes failed", "err", err)
			return
		}
		if len(refs) == 0 {
			return
		}

		paths := make([]string, 0, len(refs))
		for _, ref := range refs {
			paths = append(paths, ref.FilePath)
		}
		durations := s.probeAll(ctx, paths)

		works := map[int64]bool{}
		for _, ref := range refs {
			ms, ok := durations[ref.FilePath]
			state := catalog.ProbeDone
			if !ok {
				// 探测失败的文件标记为跳过，避免后台任务无限重试。
				state = catalog.ProbeSkipped
			}
			if err := s.repo.SetProbeResult(ctx, ref.TrackID, ms, state); err != nil {
				s.logger.Warn("save probe result failed", "track_id", ref.TrackID, "err", err)
				continue
			}
			works[ref.WorkID] = true
		}

		for workID := range works {
			if err := s.repo.RecomputeWorkStats(ctx, workID); err != nil {
				s.logger.Warn("recompute work stats failed", "work_id", workID, "err", err)
			}
		}

		s.logger.Info("probe batch finished", "tracks", len(refs), "works", len(works))

		done += len(refs)
		s.setProbe(ScanStatus{Active: true, Phase: "probe", Processed: done, Total: total})
	}
}

func (s *Scanner) setProbe(st ScanStatus) {
	s.statusMu.Lock()
	s.probe = st
	s.statusMu.Unlock()
}

func collectAudio(root string) ([]fileEntry, error) {
	var out []fileEntry
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // 单个目录读不了就跳过，不中断整次扫描
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(name))
		if !audioExts[ext] && ext != strmExt {
			return nil
		}

		info, statErr := d.Info()
		if statErr != nil {
			return nil
		}
		out = append(out, fileEntry{
			Path:    path,
			Size:    info.Size(),
			ModTime: info.ModTime().UnixNano(),
		})
		return nil
	})
	return out, err
}

// groupByDir 按「文件所在目录相对于源根目录的路径」分组。
// 根目录下的散文件归到 "."，其余每层目录各自成为一部作品。
func groupByDir(root string, files []fileEntry) (map[string][]fileEntry, error) {
	groups := map[string][]fileEntry{}
	for _, f := range files {
		rel, err := filepath.Rel(root, filepath.Dir(f.Path))
		if err != nil {
			return nil, fmt.Errorf("relative path for %s: %w", f.Path, err)
		}
		groups[rel] = append(groups[rel], f)
	}
	return groups, nil
}

// stampOf 对一组文件算指纹：路径 + 大小 + mtime。
// 任何一个文件被改动，指纹就变；否则整个目录可以直接跳过。
func stampOf(entries []fileEntry) string {
	h := sha256.New()
	for _, e := range entries {
		fmt.Fprintf(h, "%s|%d|%d\n", e.Path, e.Size, e.ModTime)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func isStrmFile(path string) bool {
	return strings.ToLower(filepath.Ext(path)) == strmExt
}

// regroupByTop 把「按目录分组」改成「按源根下的一级目录分组」。
// 分卷目录（001-400、401-800…）因此会合并进同一部作品。
func regroupByTop(groups map[string][]fileEntry) map[string][]fileEntry {
	out := map[string][]fileEntry{}
	for relDir, entries := range groups {
		key := "."
		if relDir != "." {
			key = strings.SplitN(filepath.ToSlash(relDir), "/", 2)[0]
		}
		out[key] = append(out[key], entries...)
	}
	return out
}

func relTo(root, filePath string) string {
	rel, err := filepath.Rel(root, filePath)
	if err != nil {
		return filePath
	}
	return filepath.ToSlash(rel)
}

// trackTitle 去掉作品目录前缀，只留章节自身的相对路径。
// dir 模式下退化成文件名；book 模式下会带上级目录，例如 "001-400/001"。
func trackTitle(root, workKey, filePath string) string {
	rel := relTo(root, filePath)
	if workKey != "." {
		rel = strings.TrimPrefix(rel, filepath.ToSlash(workKey)+"/")
	}
	return strings.TrimSuffix(rel, filepath.Ext(rel))
}

// trackKey 把文件路径映射成入库的 file_path 形式。
func trackKey(path string) string {
	if isStrmFile(path) {
		return strmPrefix + path
	}
	return path
}

func (s *Scanner) probeAll(ctx context.Context, paths []string) map[string]int64 {
	out := make(map[string]int64, len(paths))
	if len(paths) == 0 {
		return out
	}

	var mu sync.Mutex
	sem := make(chan struct{}, s.workers)
	var wg sync.WaitGroup

	for _, p := range paths {
		wg.Add(1)
		go func(p string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			// 单个文件探测加超时：挂载盘或损坏文件不能拖住整批任务。
			pctx, cancel := context.WithTimeout(ctx, probeTimeout)
			defer cancel()

			d, err := s.prober.Duration(pctx, p)
			if err != nil {
				s.logger.Debug("probe failed", "path", p, "err", err)
				return
			}
			mu.Lock()
			out[p] = d.Milliseconds()
			mu.Unlock()
		}(p)
	}
	wg.Wait()
	return out
}
