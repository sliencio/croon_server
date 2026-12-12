package httpapi

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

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
	if lyrics := readLocalLyrics(track.FilePath); lyrics != "" {
		metadata.Lyrics = lyrics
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
	s.serveStoredCover(w, r, *metadata.CoverPath, metadata.CoverHash)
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
	rules, ok := s.readScrapeNameRules(w, r, catalog.ContentMusic)
	if !ok {
		return
	}
	result, err := s.scrapeMusic(ctx, track, work, ordered, rules)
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

func (s *Server) scrapeMusic(ctx context.Context, track catalog.Track, work catalog.Work, ordered []catalog.Plugin, rules []compiledScrapeNameRule) (musicScrapeResult, error) {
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
	var customQueries []plugin.Query
	if len(rules) > 0 {
		customQueries = scrapeNameQueries(rules, displayTrackTitle(track.FilePath, ""), title)
	}
	bareNumber := strings.TrimSpace(tags.Title) == "" && query.Author == "" && query.Album == "" && musicBareNumber.MatchString(query.Title)
	if len(customQueries) == 0 && bareNumber {
		logger.Info("歌曲文件只有编号，缺少匹配线索")
		return musicScrapeResult{Failures: failures, Reason: "歌曲文件只有编号，缺少匹配线索"}, nil
	}
	var m catalog.MusicMetadata
	var avatarURL, avatarSong string
	var matchStatus musicMatchStatus
	tryProviders := func(query plugin.Query, alternativeQueries []plugin.Query) {
		for _, p := range ordered {
			if scrapeCtx.Err() != nil {
				break
			}
			src := plugin.Source{Plugin: p}
			if p.Kind == catalog.PluginKindWasm {
				src.Wasm, err = s.pluginWasm(ctx, p.ID)
				if err != nil {
					failures = append(failures, p.Name+": "+err.Error())
					logger.Warn("无法读取插件文件", "plugin", p.Name, "err", err)
					continue
				}
			}
			var c plugin.Candidate
			var status musicMatchStatus
			matchedQuery := query
			if query.Compatibility {
				c, matchedQuery, status = matchCompatibleMusic(append([]plugin.Query{query}, alternativeQueries...), func(q plugin.Query) ([]plugin.Candidate, error) {
					return s.plugins.ScrapeSource(scrapeCtx, src, q)
				})
				matchStatus = max(matchStatus, status)
			} else {
				items, err := s.plugins.ScrapeSource(scrapeCtx, src, query)
				s.catalog.TouchPlugin(ctx, p.ID)
				if err != nil {
					failures = append(failures, p.Name+": "+err.Error())
					logger.Warn("歌曲刮削失败", "plugin", p.Name, "err", err)
					continue
				}
				c, status = matchMusicTrack(query, items)
				matchStatus = max(matchStatus, status)
				if status != musicMatched && len(sources) == 0 {
					for _, alternative := range alternativeQueries {
						items, err = s.plugins.ScrapeSource(scrapeCtx, src, alternative)
						if err == nil {
							c, status = matchMusicTrack(alternative, items)
							if status == musicMatched && query.Album != "" && alternative.Album == "" && c.DurationMS <= 0 {
								status = musicMetadataMismatch
							}
							matchStatus = max(matchStatus, status)
							matchedQuery = alternative
							if status == musicMatched {
								break
							}
						}
						if scrapeCtx.Err() != nil {
							break
						}
					}
				}
			}
			if status != musicMatched {
				continue
			}
			artist, album, lyrics := strings.TrimSpace(c.Author), strings.TrimSpace(c.Album), strings.TrimSpace(c.Lyrics)
			primary := len(sources) == 0
			contributed := false
			if m.Artist == "" && artist != "" && (primary || firstMusicValue(matchedQuery.Author, previous.Artist) == "") {
				m.Artist = artist
				contributed = true
			}
			if avatarURL == "" && qqArtistAvatarURL.MatchString(c.ArtistAvatarURL) &&
				sameMusicCredit(firstMusicValue(m.Artist, previous.Artist), artist) {
				avatarURL = c.ArtistAvatarURL
			}
			if avatarSong == "" && p.OfficialID == "croon-china-music-scraper" &&
				sameMusicCredit(firstMusicValue(m.Artist, previous.Artist), artist) {
				avatarSong = matchedQuery.Title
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
				path, hash, err := s.storeScrapeCover(coverCtx, fmt.Sprintf("track-%d", track.ID), c.CoverURL)
				cancelCover()
				if err != nil {
					failures = append(failures, p.Name+": 无法下载歌曲封面")
					logger.Warn("歌曲封面下载失败", "plugin", p.Name)
				} else {
					m.CoverPath = &path
					m.CoverHash = hash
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
			if query.Compatibility || firstMusicValue(m.Artist, previous.Artist) != "" && firstMusicValue(m.AlbumTitle, previous.AlbumTitle) != "" &&
				(m.CoverPath != nil || previous.CoverPath != nil) && hasTimedLyrics(firstMusicValue(m.Lyrics, previous.Lyrics)) {
				break
			}
		}
	}
	for _, named := range customQueries {
		named.ContentType, named.Album, named.DurationMS = query.ContentType, query.Album, query.DurationMS
		named.Author = firstMusicValue(named.Author, query.Author)
		tryProviders(named, nil)
		if len(sources) > 0 || scrapeCtx.Err() != nil {
			break
		}
	}
	if len(sources) == 0 && bareNumber && scrapeCtx.Err() == nil {
		return musicScrapeResult{Failures: failures, Reason: "歌曲文件只有编号，缺少匹配线索"}, nil
	}
	if len(sources) == 0 && scrapeCtx.Err() == nil {
		matchStatus = musicNoCandidates
		tryProviders(query, alternativeQueries)
	}
	if len(sources) == 0 && matchStatus != musicAmbiguous && scrapeCtx.Err() == nil {
		if queries := compatibilityMusicQueries(title, query, previous, tags, alternativeQueries); len(queries) > 0 {
			tryProviders(queries[0], queries[1:])
		}
	}
	if len(sources) == 0 {
		reason := matchStatus.reason()
		logger.Info("歌曲刮削未找到可用结果", "reason", reason, "query_title", query.Title, "query_artist", query.Author)
		if err := ctx.Err(); err != nil {
			return musicScrapeResult{}, err
		}
		if err := scrapeCtx.Err(); err != nil {
			failures = append(failures, err.Error())
		}
		return musicScrapeResult{Failures: failures, Reason: reason}, nil
	}
	if err := s.catalog.SaveMusicMetadata(ctx, track.ID, m); err != nil {
		logger.Error("保存歌曲资料失败", "plugins", sources, "err", err)
		return musicScrapeResult{}, fmt.Errorf("could not save song metadata: %w", err)
	}
	if avatarURL != "" || avatarSong != "" {
		artist := firstMusicValue(m.Artist, previous.Artist)
		if avatarURL == "" {
			artist = catalog.PrimaryMusicArtist(artist)
		}
		if err := s.cacheScrapedArtistAvatar(scrapeCtx, artist, avatarSong, avatarURL); err != nil {
			s.logger.Debug("歌手头像缓存失败", "err", err)
		}
	}
	album := firstMusicValue(m.AlbumTitle, previous.AlbumTitle)
	s.musicLibraryRevision.Add(1)
	logger.Info("歌曲刮削成功", "plugins", sources, "album", album)
	return musicScrapeResult{Matched: true, Plugin: sources[0], Sources: sources, Album: album, Failures: failures}, nil
}

var musicTrackNumber = regexp.MustCompile(`^\s*[0-9]{1,3}(?:[._-]\s*|\s+-\s+)\s*`)
var musicBareNumber = regexp.MustCompile(`^[0-9]{1,3}$`)
var musicQualitySuffix = regexp.MustCompile(`(?i)_(?:h|l|hq|lq|sq)$`)
var encodedMusicInitials = regexp.MustCompile(`\b[A-Z](?:_[A-Z]){1,6}_?\b`)
var musicCreditSeparator = regexp.MustCompile(`\s+_\s+|\s*[&＆、]\s*`)
var musicCopySuffix = regexp.MustCompile(`\s*\(1\)$`)

// strm 库常在文件名里保留源格式，例如 "Adele - Hello.(ogg).strm"。
// 匹配前要把这层标记剥掉，否则永远等不上正版标题。
var musicFormatSuffix = regexp.MustCompile(`(?i)\.\((ogg|mp3|flac|m4a|m4b|mp4|aac|wav|opus|ape|wma|alac|aiff?)\)$`)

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

// Underscores are used as periods in initials in some STRM filenames.
func decodeMusicInitials(value string) string {
	return encodedMusicInitials.ReplaceAllStringFunc(value, func(match string) string {
		return strings.ReplaceAll(match, "_", ".")
	})
}

func musicCreditForQuery(value string) string {
	parts := musicCreditSeparator.Split(html.UnescapeString(value), -1)
	for i, part := range parts {
		parts[i] = decodeMusicInitials(strings.TrimSpace(part))
	}
	return strings.Join(parts, " & ")
}

func musicArtistKey(value string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, html.UnescapeString(value))
}

// Bilingual artist names may be returned with either the romanized credit or
// the Chinese credit. Each component of a duet must still match.
func musicCreditAliases(value string) []string {
	full := musicArtistKey(value)
	latin := strings.TrimRightFunc(full, func(r rune) bool { return unicode.Is(unicode.Han, r) })
	han := strings.TrimPrefix(full, latin)
	if len(latin) >= 2 && han != "" {
		latinOnly := true
		for _, r := range latin {
			if r < 'a' || r > 'z' {
				latinOnly = false
				break
			}
		}
		if latinOnly {
			return []string{full, latin, han}
		}
	}
	return []string{full}
}

func sameMusicCredit(a, b string) bool {
	if musicArtistKey(a) == musicArtistKey(b) {
		return true
	}
	want, got := musicCreditSeparator.Split(html.UnescapeString(a), -1), musicCreditSeparator.Split(html.UnescapeString(b), -1)
	if len(want) != len(got) {
		return false
	}
	used := make([]bool, len(got))
	for _, part := range want {
		aliases := musicCreditAliases(part)
		found := false
		for i, candidate := range got {
			if used[i] {
				continue
			}
			if slices.ContainsFunc(musicCreditAliases(candidate), func(key string) bool {
				return key != "" && slices.Contains(aliases, key)
			}) {
				found, used[i] = true, true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

var musicTitlePunctuation = strings.NewReplacer(".", "", "_", "", "’", "'")

func musicTitleKey(title string) string {
	return musicKey(musicTitlePunctuation.Replace(cleanMusicName(title)))
}

func localizedMusicCredit(credit string) string {
	parts := musicCreditSeparator.Split(credit, -1)
	for i, part := range parts {
		aliases := musicCreditAliases(part)
		if len(aliases) == 3 {
			parts[i] = aliases[2]
		}
	}
	return strings.Join(parts, " & ")
}

// 首字母缩写用下划线表示句点（A_I_N_Y_ → A.I.N.Y.），
// 末位下划线属于标题本身，不能当文件名噪声裁掉。
func trimMusicTrailingNoise(title string) string {
	_, song, found := strings.Cut(title, " - ")
	if !found {
		song = title
	}
	if encodedMusicInitials.MatchString(song) && strings.HasSuffix(song, "_") {
		return strings.TrimRight(title, " ")
	}
	return strings.TrimRight(title, "_ ")
}

var musicTrailingBracket = regexp.MustCompile(`\s*[\(（\[【][^()（）\[\]【】]*[\)）\]】]\s*$`)
var musicTrailingPunctuation = regexp.MustCompile(`[!！?？。.、，,:：;；\s]+$`)
var musicTrailingLive = regexp.MustCompile(`(?i)(?:\s+live\b.*|(?:现场版|现场|演唱会|巡演|音乐万万岁|伴奏版|翻唱版).*)$`)

// stripMusicTitleDecorations 去掉标题末尾的版本说明与标点，
// 例如 "Song (Live)"、"再见亦是泪!"、"歌名 演唱会现场版"，供只做严格匹配的插件兜底。
func stripMusicTitleDecorations(title string) string {
	out := strings.TrimSpace(title)
	for {
		next := musicTrailingBracket.ReplaceAllString(out, "")
		next = musicTrailingLive.ReplaceAllString(next, "")
		next = musicTrailingPunctuation.ReplaceAllString(next, "")
		if next == out {
			return strings.TrimSpace(out)
		}
		out = next
	}
}

func musicQueries(title string, previous catalog.MusicMetadata, track catalog.Track, tags scanner.MusicTags) (plugin.Query, []plugin.Query) {
	title = trimMusicTrailingNoise(cleanMusicName(title))
	original := firstMusicValue(musicQualitySuffix.ReplaceAllString(title, ""), title)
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
	credit := musicCreditForQuery(firstMusicValue(tags.Artist, previous.Artist, artist))
	songTitle := decodeMusicInitials(song)
	query := plugin.Query{
		Title: firstMusicValue(tags.Title, songTitle), Author: credit,
		ContentType: catalog.ContentMusic, Album: firstMusicValue(tags.Album, previous.AlbumTitle), DurationMS: duration,
	}
	var alternatives []plugin.Query
	if localized := localizedMusicCredit(credit); localized != credit {
		fallback := query
		fallback.Author = localized
		alternatives = append(alternatives, fallback)
	}
	if strings.TrimSpace(tags.Title) != "" && strings.TrimSpace(song) != "" && musicKey(song) != musicKey(query.Title) {
		fallback := query
		fallback.Title = strings.TrimSpace(songTitle)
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
	// Keep a numbered title first. Some local filenames use "(1)" for a copy.
	if withoutCopy := musicCopySuffix.ReplaceAllString(songTitle, ""); strings.TrimSpace(tags.Title) == "" && withoutCopy != songTitle {
		fallback := query
		fallback.Title = withoutCopy
		alternatives = append(alternatives, fallback)
	}
	// 合唱、群星等过长或写法特殊的艺人会让插件直接返回空结果；
	// 最后退一步只按歌名搜索，匹配结果仍会校验曲名与时长。
	if strings.TrimSpace(query.Author) != "" {
		fallback := query
		fallback.Author = ""
		alternatives = append(alternatives, fallback)
	}
	// 只做严格匹配的插件还要求标题完全一致；去掉 "(Live)"、结尾感叹号等装饰再试一次。
	if stripped := stripMusicTitleDecorations(firstMusicValue(tags.Title, songTitle)); stripped != "" &&
		musicKey(stripped) != musicKey(query.Title) {
		fallback := query
		fallback.Title = stripped
		alternatives = append(alternatives, fallback)
		if strings.TrimSpace(fallback.Author) != "" {
			onlyTitle := fallback
			onlyTitle.Author = ""
			alternatives = append(alternatives, onlyTitle)
		}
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

var musicCompatibilitySuffix = regexp.MustCompile(`(?i)_lt$`)
var musicRemixSuffix = regexp.MustCompile(`(?i)\bremix$`)
var musicRemixVersion = regexp.MustCompile(`(?i)\bremix\)$`)

// Keep these guesses out of the normal pass. Embedded tags, existing artist
// metadata, and the original album and duration still constrain the retry.
func compatibilityMusicQueries(title string, original plugin.Query, previous catalog.MusicMetadata, tags scanner.MusicTags, alternatives []plugin.Query) []plugin.Query {
	name := musicCompatibilitySuffix.ReplaceAllString(cleanMusicName(title), "")
	left, right, found := strings.Cut(name, " - ")
	if !found && strings.Count(name, "-") == 1 {
		left, right, found = strings.Cut(name, "-")
	}
	if !found || strings.TrimSpace(left) == "" || strings.TrimSpace(right) == "" {
		return nil
	}
	left, right = strings.TrimSpace(left), strings.TrimSpace(right)
	knownArtist := musicCreditForQuery(firstMusicValue(tags.Artist, previous.Artist))
	seen := make(map[plugin.Query]bool, len(alternatives)+1)
	seen[original] = true
	for _, query := range alternatives {
		seen[query] = true
	}
	var queries []plugin.Query
	add := func(song, artist string) {
		song = decodeMusicInitials(song)
		artist = musicCreditForQuery(artist)
		if tag := strings.TrimSpace(tags.Title); tag != "" && musicTitleKey(tag) != musicTitleKey(song) {
			return
		}
		if knownArtist != "" && artist != "" && !sameMusicCredit(knownArtist, artist) {
			return
		}
		query := original
		query.Title, query.Author = song, firstMusicValue(knownArtist, artist)
		if !seen[query] {
			seen[query] = true
			query.Compatibility = true
			queries = append(queries, query)
		}
	}
	if musicRemixSuffix.MatchString(right) {
		add(left+" ("+right+")", "")
		return queries
	}
	add(right, left)
	add(left, right)
	if musicCompatibilitySuffix.MatchString(cleanMusicName(title)) && knownArtist == "" {
		for _, artist := range strings.Split(left, "_") {
			if strings.TrimSpace(artist) != "" {
				add(right, artist)
			}
		}
	}
	return queries
}

func matchCompatibleMusic(queries []plugin.Query, load func(plugin.Query) ([]plugin.Candidate, error)) (plugin.Candidate, plugin.Query, musicMatchStatus) {
	var best plugin.Candidate
	var chosen plugin.Query
	var outcome musicMatchStatus
	for _, q := range queries {
		items, err := load(q)
		if err != nil {
			continue
		}
		candidate, status := matchMusicTrack(q, items)
		if status == musicAmbiguous || status == musicMatched && outcome == musicMatched &&
			(musicTitleKey(candidate.Title) != musicTitleKey(best.Title) || !sameMusicCredit(candidate.Author, best.Author)) {
			return plugin.Candidate{}, plugin.Query{}, musicAmbiguous
		}
		if status == musicMatched && outcome != musicMatched {
			best, chosen = candidate, q
		}
		outcome = max(outcome, status)
	}
	return best, chosen, outcome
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

type musicMatchStatus int

const (
	musicNoCandidates musicMatchStatus = iota
	musicMetadataMismatch
	musicAmbiguous
	musicMatched
)

func (s musicMatchStatus) reason() string {
	switch s {
	case musicMetadataMismatch:
		return "候选的曲名、艺人、专辑或时长与音源不匹配"
	case musicAmbiguous:
		return "多个候选版本并列，无法确定对应版本"
	case musicMatched:
		return "候选已匹配，但没有可保存的资料"
	default:
		return "插件未返回候选歌曲"
	}
}

func matchMusicTrack(query plugin.Query, items []plugin.Candidate) (plugin.Candidate, musicMatchStatus) {
	title, artist, album := musicTitleKey(query.Title), strings.TrimSpace(query.Author), musicKey(query.Album)
	var best plugin.Candidate
	bestScore := 0
	ambiguous := false
	strictRemix := query.Compatibility && musicRemixVersion.MatchString(query.Title)
	for _, c := range items {
		candidateAlbum := musicKey(c.Album)
		if (strictRemix && !c.Compatibility) ||
			title != musicTitleKey(c.Title) || musicArtistKey(c.Author) == "" ||
			(artist != "" && !sameMusicCredit(artist, c.Author)) ||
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
		} else if score == bestScore && (!sameMusicCredit(c.Author, best.Author) ||
			candidateAlbum != musicKey(best.Album) || c.AlbumID != best.AlbumID) {
			ambiguous = true
		}
	}
	switch {
	case ambiguous:
		return best, musicAmbiguous
	case bestScore > 0:
		return best, musicMatched
	case len(items) > 0:
		return best, musicMetadataMismatch
	default:
		return best, musicNoCandidates
	}
}
