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
	return &Scanner{repo: repo, prober: prober, workers: workers, logger: logger}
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

// ScanSource 遍历媒体源根目录，把每个「直接包含音频文件的目录」当作一部作品，
// 目录内的音频文件按自然序排成音轨。
//
// 扫描是增量的：
//   - 整目录指纹没变 → 直接跳过，不读库、不探测
//   - 指纹变了 → 按文件路径增量同步音轨，只重新探测新增或大小/mtime 变化的文件
//
// 音轨行是更新而不是删了重插，所以 id 保持稳定，
// listening / bookmarks / read_marks 对它的引用不会断。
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

	var result Result
	for relDir, entries := range groups {
		result.Works++

		sort.Slice(entries, func(i, j int) bool {
			return naturalLess(filepath.Base(entries[i].Path), filepath.Base(entries[j].Path))
		})

		stamp := stampOf(entries)

		workID, prevStamp, prevCount, found, err := s.repo.WorkMeta(ctx, src.ID, relDir)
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

		workID, err = s.repo.UpsertWork(ctx, src.ID, relDir, title)
		if err != nil {
			return result, err
		}

		states, err := s.repo.TrackStates(ctx, workID)
		if err != nil {
			return result, err
		}

		// 只有新增或 size/mtime 变化的文件才值得再跑一次 ffprobe。
		need := make([]string, 0, len(entries))
		for _, e := range entries {
			if isStrmFile(e.Path) {
				continue // .strm 是文本指针，探测没意义
			}
			if st, ok := states[trackKey(e.Path)]; ok &&
				st.ByteSize == e.Size && st.ModTime == e.ModTime && st.DurationMS > 0 {
				continue
			}
			need = append(need, e.Path)
		}
		durations := s.probeAll(ctx, need)

		tracks := make([]catalog.Track, 0, len(entries))
		for i, e := range entries {
			key := trackKey(e.Path)

			dur := durations[e.Path]
			if dur == 0 {
				if st, ok := states[key]; ok && st.ByteSize == e.Size && st.ModTime == e.ModTime {
					dur = st.DurationMS // 复用上次的结果
				}
			}

			var size int64
			if !isStrmFile(e.Path) {
				size = e.Size // .strm 本身的字节数对用户没意义
			}

			tracks = append(tracks, catalog.Track{
				Ordinal:     i + 1,
				Title:       strings.TrimSuffix(filepath.Base(e.Path), filepath.Ext(e.Path)),
				FilePath:    key,
				ByteSize:    size,
				DurationMS:  dur,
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
	}

	if err := s.repo.MarkScanned(ctx, src.ID); err != nil {
		return result, err
	}

	s.logger.Info("scan finished",
		"source_id", src.ID,
		"works", result.Works,
		"tracks", result.Tracks,
		"skipped", result.Skipped,
	)
	return result, nil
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

			// 单个文件探测加超时：挂载盘或损坏文件不能拖住整次扫描。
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
