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

// scanWebDAV 用 PROPFIND 递归列目录。
// 远程文件不做时长探测（那等于把每个文件都拉一遍），所以 duration 记为 0。
func (s *Scanner) scanWebDAV(ctx context.Context, src catalog.Source) (Result, error) {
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

	var files []string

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
				files = append(files, entry.Path)
			}
		}
		return nil
	}

	if err := walk("", 0); err != nil {
		return Result{}, err
	}

	groups := map[string][]string{}
	for _, f := range files {
		dir := path.Dir(f)
		groups[dir] = append(groups[dir], f)
	}

	var result Result
	for dir, paths := range groups {
		title := src.Title
		if dir != "." {
			title = path.Base(dir)
		}

		workID, err := s.repo.UpsertWork(ctx, src.ID, dir, title)
		if err != nil {
			return result, err
		}

		sort.Slice(paths, func(i, j int) bool {
			return naturalLess(path.Base(paths[i]), path.Base(paths[j]))
		})

		tracks := make([]catalog.Track, 0, len(paths))
		for i, p := range paths {
			tracks = append(tracks, catalog.Track{
				Ordinal:  i + 1,
				Title:    strings.TrimSuffix(path.Base(p), path.Ext(p)),
				FilePath: remotePrefix + p,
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

	s.logger.Info("webdav scan finished",
		"source_id", src.ID, "works", result.Works, "tracks", result.Tracks)
	return result, nil
}
