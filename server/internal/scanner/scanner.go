package scanner

import (
	"context"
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
	Works  int
	Tracks int
}

// ScanSource 遍历媒体源根目录，把每个「直接包含音频文件的目录」当作一部作品，
// 目录内的音频文件按自然序排成音轨。整个过程幂等，重复扫描不会产生重复数据。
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

	// .strm 是文本指针，ffprobe 读不出时长，别浪费一次调用。
	all := make([]string, 0, len(files))
	for _, paths := range groups {
		for _, p := range paths {
			if strings.ToLower(filepath.Ext(p)) != strmExt {
				all = append(all, p)
			}
		}
	}
	durations := s.probeAll(ctx, all)

	var result Result
	for relDir, paths := range groups {
		title := src.Title
		if relDir != "." {
			title = filepath.Base(relDir)
		}

		workID, err := s.repo.UpsertWork(ctx, src.ID, relDir, title)
		if err != nil {
			return result, err
		}

		sort.Slice(paths, func(i, j int) bool {
			return naturalLess(filepath.Base(paths[i]), filepath.Base(paths[j]))
		})

		tracks := make([]catalog.Track, 0, len(paths))
		for i, p := range paths {
			ext := strings.ToLower(filepath.Ext(p))
			filePath := p
			var size int64

			if ext == strmExt {
				// 存指针本身，播放时再解析，链接换了不用重新扫描。
				filePath = strmPrefix + p
			} else if fi, err := os.Stat(p); err == nil {
				size = fi.Size()
			}

			tracks = append(tracks, catalog.Track{
				Ordinal:    i + 1,
				Title:      strings.TrimSuffix(filepath.Base(p), filepath.Ext(p)),
				FilePath:   filePath,
				ByteSize:   size,
				DurationMS: durations[p],
			})
		}

		if err := s.repo.ReplaceTracks(ctx, workID, tracks); err != nil {
			return result, err
		}
		result.Works++
		result.Tracks += len(tracks)
	}

	if err := s.repo.MarkScanned(ctx, src.ID); err != nil {
		return result, err
	}

	s.logger.Info("scan finished",
		"source_id", src.ID, "works", result.Works, "tracks", result.Tracks)
	return result, nil
}

func collectAudio(root string) ([]string, error) {
	var out []string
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
		if audioExts[ext] || ext == strmExt {
			out = append(out, path)
		}
		return nil
	})
	return out, err
}

// groupByDir 按「文件所在目录相对于源根目录的路径」分组。
// 根目录下的散文件归到 "."，其余每层目录各自成为一部作品。
func groupByDir(root string, files []string) (map[string][]string, error) {
	groups := map[string][]string{}
	for _, f := range files {
		rel, err := filepath.Rel(root, filepath.Dir(f))
		if err != nil {
			return nil, fmt.Errorf("relative path for %s: %w", f, err)
		}
		groups[rel] = append(groups[rel], f)
	}
	return groups, nil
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

			d, err := s.prober.Duration(ctx, p)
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
