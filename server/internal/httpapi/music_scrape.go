package httpapi

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	"croon/server/internal/auth"
	"croon/server/internal/catalog"
	"croon/server/internal/plugin"
)

func (s *Server) musicTrack(w http.ResponseWriter, r *http.Request) (catalog.Track, catalog.Work, bool) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return catalog.Track{}, catalog.Work{}, false
	}
	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	track, err := s.catalog.GetTrack(ctx, id)
	if err == nil && s.canAccessWork(ctx, p, track.WorkID) {
		var work catalog.Work
		work, err = s.catalog.GetWork(ctx, track.WorkID)
		if err == nil && work.ContentType == catalog.ContentMusic {
			return track, work, true
		}
	}
	if err != nil && !errors.Is(err, catalog.ErrNotFound) {
		writeError(w, 500, "internal_error", "could not load track")
	} else {
		writeError(w, 404, "not_found", "music track does not exist")
	}
	return catalog.Track{}, catalog.Work{}, false
}

func (s *Server) getMusicMetadata(w http.ResponseWriter, r *http.Request) {
	track, _, ok := s.musicTrack(w, r)
	if !ok {
		return
	}
	metadata, err := s.catalog.TrackMusicMetadata(r.Context(), track.ID)
	if err != nil {
		writeError(w, 500, "internal_error", "could not load song metadata")
		return
	}
	writeJSON(w, 200, metadata)
}

func (s *Server) serveMusicCover(w http.ResponseWriter, r *http.Request) {
	track, _, ok := s.musicTrack(w, r)
	if !ok {
		return
	}
	metadata, err := s.catalog.TrackMusicMetadata(r.Context(), track.ID)
	if err != nil {
		writeError(w, 500, "internal_error", "could not load song cover")
		return
	}
	if metadata.CoverPath == nil {
		writeError(w, 404, "not_found", "song cover does not exist")
		return
	}
	s.serveStoredCover(w, r, *metadata.CoverPath)
}

func (s *Server) scrapeMusicTrack(w http.ResponseWriter, r *http.Request) {
	track, work, ok := s.musicTrack(w, r)
	if !ok {
		return
	}
	var request struct {
		PluginID int64 `json:"plugin_id"`
		Fallback bool  `json:"fallback"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	ctx := r.Context()
	plugins, err := s.catalog.EnabledPlugins(ctx)
	if err != nil {
		writeError(w, 500, "internal_error", "could not load plugins")
		return
	}
	var ordered []catalog.Plugin
	for _, p := range plugins {
		if p.ContentType != catalog.ContentMusic {
			continue
		}
		if p.ID == request.PluginID || (request.PluginID == 0 && p.ScrapeDefault) {
			ordered = append([]catalog.Plugin{p}, ordered...)
		} else if request.PluginID == 0 || request.Fallback {
			ordered = append(ordered, p)
		}
	}
	if len(ordered) == 0 {
		writeError(w, 400, "no_music_plugin", "没有适用的已启用音乐插件")
		return
	}

	title := displayTrackTitle(track.FilePath, track.Title)
	previous, err := s.catalog.TrackMusicMetadata(ctx, track.ID)
	if err != nil {
		writeError(w, 500, "internal_error", "could not load song metadata")
		return
	}
	query := musicQuery(title, previous)
	logger := slog.With("category", "plugin", "track_id", track.ID, "title", title)
	logger.Info("开始刮削歌曲")
	failures := []string{}
	for _, p := range ordered {
		src := plugin.Source{Plugin: p}
		if p.Kind == catalog.PluginKindWasm {
			src.Wasm, err = s.catalog.PluginWasm(ctx, p.ID)
			if err != nil {
				failures = append(failures, p.Name+": 无法读取插件文件")
				logger.Warn("无法读取插件文件", "plugin", p.Name)
				continue
			}
		}
		items, err := s.plugins.ScrapeSource(ctx, src, query)
		s.catalog.TouchPlugin(ctx, p.ID)
		if err != nil {
			failures = append(failures, p.Name+": "+err.Error())
			logger.Warn("歌曲刮削失败", "plugin", p.Name, "err", err)
			continue
		}
		c, ok := matchMusicTrack(query.Title, query.Author, items)
		if !ok && query.Title != title {
			// 带连字符的正式曲名仍然可以用完整名称匹配。
			full := query
			full.Title, full.Author = title, previous.Artist
			items, err = s.plugins.ScrapeSource(ctx, src, full)
			if err == nil {
				c, ok = matchMusicTrack(full.Title, full.Author, items)
			}
		}
		if !ok {
			continue
		}
		m := catalog.MusicMetadata{Artist: strings.TrimSpace(c.Author), AlbumTitle: strings.TrimSpace(c.Album), AlbumArtist: strings.TrimSpace(c.AlbumArtist), Lyrics: strings.TrimSpace(c.Lyrics)}
		if m.AlbumTitle != "" {
			m.AlbumKey = musicAlbumKey(work.ID, p.ID, c)
		}
		if c.CoverURL != "" {
			path, err := s.storeScrapeCover(r, fmt.Sprintf("track-%d", track.ID), c.CoverURL)
			if err != nil {
				failures = append(failures, p.Name+": 无法下载歌曲封面")
				logger.Warn("歌曲封面下载失败", "plugin", p.Name)
			} else {
				m.CoverPath = &path
			}
		}
		if m.Artist == "" && m.AlbumTitle == "" && m.Lyrics == "" && m.CoverPath == nil {
			continue
		}
		if err := s.catalog.SaveMusicMetadata(ctx, track.ID, m); err != nil {
			logger.Error("保存歌曲资料失败", "plugin", p.Name, "err", err)
			writeError(w, 500, "internal_error", "could not save song metadata")
			return
		}
		logger.Info("歌曲刮削成功", "plugin", p.Name, "album", m.AlbumTitle)
		writeJSON(w, 200, map[string]any{"matched": true, "plugin": p.Name, "album": m.AlbumTitle, "failures": failures})
		return
	}
	logger.Info("歌曲刮削未找到可用结果")
	writeJSON(w, 200, map[string]any{"matched": false, "failures": failures})
}

var musicTrackNumber = regexp.MustCompile(`^\s*[0-9]{1,3}(?:[._-]\s*|\s+-\s+)\s*`)

func musicQuery(title string, previous catalog.MusicMetadata) plugin.Query {
	name := musicTrackNumber.ReplaceAllString(title, "")
	artist, song, found := strings.Cut(name, " - ")
	if !found || strings.TrimSpace(artist) == "" || strings.TrimSpace(song) == "" {
		song = name
		artist = ""
	}
	if previous.Artist != "" {
		artist = previous.Artist
	}
	return plugin.Query{Title: strings.TrimSpace(song), Author: strings.TrimSpace(artist), ContentType: catalog.ContentMusic, Album: previous.AlbumTitle}
}

func musicKey(value string) string {
	return strings.ToLower(strings.Join(strings.Fields(value), " "))
}

func musicAlbumKey(workID, pluginID int64, c plugin.Candidate) string {
	if id := strings.TrimSpace(c.AlbumID); id != "" {
		return fmt.Sprintf("release:%d:%s", pluginID, id)
	}
	artist := musicKey(c.AlbumArtist)
	if artist == "" {
		artist = musicKey(c.Author)
	}
	album := musicKey(c.Album)
	if artist != "" {
		return fmt.Sprintf("album:%q:%q", album, artist)
	}
	return fmt.Sprintf("work:%d:%q", workID, album)
}

func matchMusicTrack(title, artist string, items []plugin.Candidate) (plugin.Candidate, bool) {
	var best plugin.Candidate
	found := false
	for _, c := range items {
		if musicKey(title) != musicKey(c.Title) || (artist != "" && musicKey(c.Author) != musicKey(artist)) {
			continue
		}
		if found && (musicKey(c.Author) != musicKey(best.Author) || musicKey(c.Album) != musicKey(best.Album) || c.AlbumID != best.AlbumID) {
			return plugin.Candidate{}, false
		}
		if !found {
			best = c
		}
		found = true
	}
	return best, found
}
