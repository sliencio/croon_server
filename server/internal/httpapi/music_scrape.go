package httpapi

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"regexp"
	"strings"
	"time"

	"croon/server/internal/auth"
	"croon/server/internal/catalog"
	"croon/server/internal/plugin"
	"croon/server/internal/scanner"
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
	var request scrapeOptions
	if !decodeJSON(w, r, &request) {
		return
	}
	ctx := r.Context()
	plugins, err := s.catalog.EnabledPlugins(ctx)
	if err != nil {
		writeError(w, 500, "internal_error", "could not load plugins")
		return
	}
	ordered := musicScrapePlugins(plugins, request)
	if len(ordered) == 0 {
		writeError(w, 400, "no_music_plugin", "没有适用的已启用音乐插件")
		return
	}
	result, err := s.scrapeMusic(ctx, track, work, ordered)
	var reason string
	if !result.Matched {
		reason = scrapeFailureReason(result.Reason, result.Failures, err)
	}
	if ctx.Err() == nil {
		target := catalog.ScrapeTarget{WorkID: work.ID, TrackID: track.ID}
		if saveErr := s.recordScrapeResult(ctx, target, reason); saveErr != nil && err == nil {
			writeError(w, 500, "internal_error", "could not save scrape result")
			return
		}
	}
	if err != nil {
		writeError(w, 500, "internal_error", "could not scrape song metadata")
		return
	}
	writeJSON(w, 200, result)
}

type musicScrapeResult struct {
	Matched  bool     `json:"matched"`
	Plugin   string   `json:"plugin,omitempty"`
	Sources  []string `json:"sources,omitempty"`
	Album    string   `json:"album,omitempty"`
	Failures []string `json:"failures"`
	Reason   string   `json:"reason,omitempty"`
}

func musicScrapePlugins(plugins []catalog.Plugin, request scrapeOptions) []catalog.Plugin {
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
	return ordered
}

func (s *Server) scrapeMusic(ctx context.Context, track catalog.Track, work catalog.Work, ordered []catalog.Plugin) (musicScrapeResult, error) {
	title := displayTrackTitle(track.FilePath, track.Title)
	previous, err := s.catalog.TrackMusicMetadata(ctx, track.ID)
	if err != nil {
		return musicScrapeResult{}, fmt.Errorf("could not load song metadata: %w", err)
	}
	tags := scanner.ReadMusicTags(ctx, track.FilePath)
	query, alternativeQueries := musicQueries(title, previous, track, tags)
	scrapeCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	logger := s.logger.With("category", "plugin", "track_id", track.ID, "title", title)
	logger.Info("开始刮削歌曲")
	failures := []string{}
	sources := []string{}
	if strings.TrimSpace(tags.Title) == "" && query.Author == "" && query.Album == "" && musicBareNumber.MatchString(query.Title) {
		logger.Info("歌曲文件只有编号，缺少匹配线索")
		return musicScrapeResult{Failures: failures, Reason: "歌曲文件只有编号，缺少匹配线索"}, nil
	}
	var m catalog.MusicMetadata
	for _, p := range ordered {
		if scrapeCtx.Err() != nil {
			break
		}
		src := plugin.Source{Plugin: p}
		if p.Kind == catalog.PluginKindWasm {
			src.Wasm, err = s.catalog.PluginWasm(ctx, p.ID)
			if err != nil {
				failures = append(failures, p.Name+": 无法读取插件文件")
				logger.Warn("无法读取插件文件", "plugin", p.Name)
				continue
			}
		}
		items, err := s.plugins.ScrapeSource(scrapeCtx, src, query)
		s.catalog.TouchPlugin(ctx, p.ID)
		if err != nil {
			failures = append(failures, p.Name+": "+err.Error())
			logger.Warn("歌曲刮削失败", "plugin", p.Name, "err", err)
			continue
		}
		c, ok := matchMusicTrack(query, items)
		matchedQuery := query
		if !ok && len(sources) == 0 {
			for _, alternative := range alternativeQueries {
				items, err = s.plugins.ScrapeSource(scrapeCtx, src, alternative)
				if err == nil {
					c, ok = matchMusicTrack(alternative, items)
					if query.Album != "" && alternative.Album == "" && c.DurationMS <= 0 {
						ok = false
					}
					matchedQuery = alternative
					if ok {
						break
					}
				}
				if scrapeCtx.Err() != nil {
					break
				}
			}
		}
		if !ok {
			continue
		}
		artist, album, lyrics := strings.TrimSpace(c.Author), strings.TrimSpace(c.Album), strings.TrimSpace(c.Lyrics)
		primary := len(sources) == 0
		contributed := false
		if m.Artist == "" && artist != "" && (primary || firstMusicValue(matchedQuery.Author, previous.Artist) == "") {
			m.Artist = artist
			contributed = true
		}
		if m.AlbumTitle == "" && album != "" && (primary || previous.AlbumTitle == "") {
			m.AlbumTitle = album
			m.AlbumArtist = strings.TrimSpace(c.AlbumArtist)
			m.AlbumKey = musicAlbumKey(work.ID, p.ID, c)
			contributed = true
		}
		if lyrics != "" && !hasTimedLyrics(m.Lyrics) &&
			(hasTimedLyrics(lyrics) || (m.Lyrics == "" && (previous.Lyrics == "" || primary && !hasTimedLyrics(previous.Lyrics)))) {
			m.Lyrics = lyrics
			contributed = true
		}
		expectedAlbum := firstMusicValue(m.AlbumTitle, matchedQuery.Album)
		if c.CoverURL != "" && m.CoverPath == nil && (primary || previous.CoverPath == nil) &&
			(expectedAlbum == "" || musicKey(album) == musicKey(expectedAlbum)) {
			coverCtx, cancelCover := context.WithTimeout(scrapeCtx, 6*time.Second)
			path, err := s.storeScrapeCover(coverCtx, fmt.Sprintf("track-%d", track.ID), c.CoverURL)
			cancelCover()
			if err != nil {
				failures = append(failures, p.Name+": 无法下载歌曲封面")
				logger.Warn("歌曲封面下载失败", "plugin", p.Name)
			} else {
				m.CoverPath = &path
				contributed = true
			}
		}
		if !contributed {
			continue
		}
		sources = append(sources, p.Name)
		query = matchedQuery
		query.Author = firstMusicValue(query.Author, m.Artist)
		query.Album = firstMusicValue(query.Album, m.AlbumTitle)
		if firstMusicValue(m.Artist, previous.Artist) != "" && firstMusicValue(m.AlbumTitle, previous.AlbumTitle) != "" &&
			(m.CoverPath != nil || previous.CoverPath != nil) && hasTimedLyrics(firstMusicValue(m.Lyrics, previous.Lyrics)) {
			break
		}
	}
	if len(sources) == 0 {
		logger.Info("歌曲刮削未找到可用结果")
		if err := ctx.Err(); err != nil {
			return musicScrapeResult{}, err
		}
		if err := scrapeCtx.Err(); err != nil {
			failures = append(failures, err.Error())
		}
		return musicScrapeResult{Failures: failures, Reason: "歌曲刮削未找到可用结果"}, nil
	}
	if err := s.catalog.SaveMusicMetadata(ctx, track.ID, m); err != nil {
		logger.Error("保存歌曲资料失败", "plugins", sources, "err", err)
		return musicScrapeResult{}, fmt.Errorf("could not save song metadata: %w", err)
	}
	album := firstMusicValue(m.AlbumTitle, previous.AlbumTitle)
	logger.Info("歌曲刮削成功", "plugins", sources, "album", album)
	return musicScrapeResult{Matched: true, Plugin: sources[0], Sources: sources, Album: album, Failures: failures}, nil
}

var musicTrackNumber = regexp.MustCompile(`^\s*[0-9]{1,3}(?:[._-]\s*|\s+-\s+)\s*`)
var musicBareNumber = regexp.MustCompile(`^[0-9]{1,3}$`)
var musicQualitySuffix = regexp.MustCompile(`(?i)_(?:h|hq|sq)$`)

// strm 库常在文件名里保留源格式，例如 "Adele - Hello.(ogg).strm"。
// 匹配前要把这层标记剥掉，否则永远等不上正版标题。
var musicFormatSuffix = regexp.MustCompile(`(?i)\.\((?:ogg|mp3|flac|m4a|aac|wav|opus|ape|wma|alac|aiff?)\)$`)

// cleanMusicName 去掉容器格式标记并还原 HTML 实体。
// "Hello.(ogg)" → "Hello"；"We Don&#39;t Talk Anymore" → "We Don't Talk Anymore"。
func cleanMusicName(name string) string {
	name = html.UnescapeString(strings.TrimSpace(name))
	return strings.TrimSpace(musicFormatSuffix.ReplaceAllString(name, ""))
}

var musicLyricTimestamp = regexp.MustCompile(`\[\d{1,3}:\d{2}(?:[.:]\d{1,3})?\]`)

func firstMusicValue(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func hasTimedLyrics(lyrics string) bool {
	return musicLyricTimestamp.MatchString(lyrics)
}

func musicQueries(title string, previous catalog.MusicMetadata, track catalog.Track, tags scanner.MusicTags) (plugin.Query, []plugin.Query) {
	title = cleanMusicName(title)
	original := firstMusicValue(musicQualitySuffix.ReplaceAllString(strings.TrimSpace(title), ""), title)
	name := firstMusicValue(musicTrackNumber.ReplaceAllString(original, ""), original)
	artist, song, found := strings.Cut(name, " - ")
	if !found || strings.TrimSpace(artist) == "" || strings.TrimSpace(song) == "" {
		song = name
		artist = ""
	}
	duration := track.DurationMS
	if duration <= 0 {
		duration = tags.DurationMS
	}
	credit := firstMusicValue(tags.Artist, previous.Artist, artist)
	if parts := strings.Split(artist, " _ "); len(parts) > 1 {
		for i, part := range parts {
			parts[i] = strings.TrimSpace(part)
		}
		for _, part := range parts {
			if strings.EqualFold(credit, part) || credit == artist {
				credit = strings.Join(parts, " & ")
				break
			}
		}
	}
	query := plugin.Query{
		Title: firstMusicValue(tags.Title, song), Author: credit,
		ContentType: catalog.ContentMusic, Album: firstMusicValue(tags.Album, previous.AlbumTitle), DurationMS: duration,
	}
	var alternatives []plugin.Query
	if strings.TrimSpace(tags.Title) != "" && strings.TrimSpace(song) != "" && musicKey(song) != musicKey(query.Title) {
		fallback := query
		fallback.Title = strings.TrimSpace(song)
		alternatives = append(alternatives, fallback)
	} else if strings.TrimSpace(tags.Title) == "" && (song != name || name != original) {
		fallback := query
		fallback.Title = original
		if song != name {
			fallback.Title = name
		}
		fallback.Author = firstMusicValue(tags.Artist, previous.Artist)
		alternatives = append(alternatives, fallback)
	}
	// An embedded album name may identify an edition the source does not list.
	// Require a known credit and duration before relaxing that album hint.
	if strings.TrimSpace(previous.AlbumTitle) == "" && query.Album != "" && query.Author != "" && query.DurationMS > 0 {
		for _, fallback := range append([]plugin.Query{query}, alternatives...) {
			fallback.Album = ""
			if fallback.Author != "" {
				alternatives = append(alternatives, fallback)
			}
		}
	}
	return query, alternatives
}

func musicKey(value string) string {
	return strings.ToLower(strings.Join(strings.Fields(cleanMusicName(value)), " "))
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

func matchMusicTrack(query plugin.Query, items []plugin.Candidate) (plugin.Candidate, bool) {
	title, artist, album := musicKey(query.Title), musicKey(query.Author), musicKey(query.Album)
	var best plugin.Candidate
	bestScore := 0
	ambiguous := false
	for _, c := range items {
		candidateArtist, candidateAlbum := musicKey(c.Author), musicKey(c.Album)
		if title != musicKey(c.Title) || candidateArtist == "" || (artist != "" && artist != candidateArtist) ||
			(album != "" && candidateAlbum != "" && album != candidateAlbum) {
			continue
		}
		score := 1
		if query.DurationMS > 0 && c.DurationMS > 0 {
			if c.DurationMS-query.DurationMS > 5000 || query.DurationMS-c.DurationMS > 5000 {
				continue
			}
			score++
		}
		if album != "" && candidateAlbum == album {
			score += 2
		}
		if score > bestScore {
			best, bestScore, ambiguous = c, score, false
		} else if score == bestScore && (candidateArtist != musicKey(best.Author) || candidateAlbum != musicKey(best.Album) || c.AlbumID != best.AlbumID) {
			ambiguous = true
		}
	}
	return best, bestScore > 0 && !ambiguous
}
