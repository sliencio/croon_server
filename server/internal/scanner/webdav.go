package scanner

import (
	"context"
	"errors"
	"path"
	"sort"
	"strings"

	"croon/server/internal/catalog"
	"croon/server/internal/dav"
)

// 远程音轨在 file_path 里用这个前缀标记，播放时据此决定走代理还是走本地文件。
const remotePrefix = "dav:"

const maxRemoteDepth = 8

// scanWebDAV 用 PROPFIND 递归列目录，然后走和本地一样的增量同步逻辑。
//
// 远程不做时长探测（那等于把每个文件都拉一遍），所以 duration 记为 0；
// 服务端未返回修改时间时，指纹退回路径与大小。
func (s *Scanner) scanWebDAV(ctx context.Context, src catalog.Source, ignored []string, full bool) (Result, error) {
	if len(s.vaultKey) == 0 {
		return Result{}, errors.New("vault key is not configured, cannot read remote credentials")
	}

	cfg, password, err := dav.LoadConfig(src.Config, s.vaultKey)
	if err != nil {
		return Result{}, err
	}
	client, err := dav.New(cfg, password)
	if err != nil {
		return Result{}, err
	}

	var files []fileEntry

	var walk func(dir string, depth int) error
	walk = func(dir string, depth int) error {
		if depth > maxRemoteDepth {
			return nil
		}
		entries, err := client.Propfind(ctx, dir, 1)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if strings.HasPrefix(path.Base(entry.Path), ".") {
				continue
			}
			if entry.IsDir {
				if err := walk(entry.Path, depth+1); err != nil {
					return err
				}
				continue
			}
			if audioExts[strings.ToLower(path.Ext(entry.Path))] {
				files = append(files, fileEntry{Path: entry.Path, Size: entry.Size, ModTime: entry.ModTime})
			}
		}
		return nil
	}

	if err := walk("", 0); err != nil {
		return Result{}, err
	}

	groups := map[string][]fileEntry{}
	for _, f := range files {
		dir := path.Dir(f.Path)
		groups[dir] = append(groups[dir], f)
	}
	if src.Layout == "book" {
		groups = regroupByTop(groups)
	}
	groups = dropIgnored(groups, ignored)

	var result Result
	for dir, entries := range groups {
		if err := ctx.Err(); err != nil {
			s.finishCancelled(src.ID, result)
			return result, ErrCancelled
		}
		result.Works++

		sort.Slice(entries, func(i, j int) bool {
			return naturalLess(entries[i].Path, entries[j].Path)
		})

		stamp := stampOf(entries)

		_, prevStamp, prevCount, found, err := s.repo.WorkMeta(ctx, src.ID, dir)
		if err != nil {
			return result, err
		}
		if !full && found && prevStamp == stamp && prevCount == len(entries) {
			result.Tracks += prevCount
			result.Skipped++
			continue
		}

		title := src.Title
		if dir != "." {
			title = path.Base(dir)
		}

		workID, err := s.repo.UpsertWorkTyped(ctx, src.ID, dir, title, src.ContentType)
		if err != nil {
			return result, err
		}

		tracks := make([]catalog.Track, 0, len(entries))
		for i, e := range entries {
			tracks = append(tracks, catalog.Track{
				Ordinal:  i + 1,
				Title:    remoteTrackTitle(e.Path),
				FilePath: remotePrefix + e.Path,
				ByteSize: e.Size, SourceMTime: e.ModTime,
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

	keep := make([]string, 0, len(groups))
	for dir := range groups {
		keep = append(keep, dir)
	}
	if err := s.repo.DeleteStaleWorks(ctx, src.ID, keep); err != nil {
		s.logger.Warn("delete stale works failed", "source_id", src.ID, "err", err)
	}

	s.logger.Info("webdav scan finished",
		"source_id", src.ID,
		"works", result.Works,
		"tracks", result.Tracks,
		"skipped", result.Skipped,
	)
	return result, nil
}

// remoteTrackTitle 只取文件名（去扩展名），与本地源保持一致。
func remoteTrackTitle(filePath string) string {
	base := path.Base(filePath)
	return strings.TrimSuffix(base, path.Ext(base))
}
