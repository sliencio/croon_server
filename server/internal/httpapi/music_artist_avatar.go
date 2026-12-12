package httpapi

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

const qqArtistAvatarPrefix = "https://y.gtimg.cn/music/photo_new/T001R300x300M000"

var qqArtistAvatarURL = regexp.MustCompile(`^https://y\.gtimg\.cn/music/photo_new/T001R300x300M000[A-Za-z0-9]{1,48}\.jpg$`)
var artistAvatarCreditSeparator = regexp.MustCompile(`\s+_\s+|\s+&\s+|[＆、]`)

func firstAvatarArtist(name string) string {
	parts := artistAvatarCreditSeparator.Split(html.UnescapeString(name), 2)
	if len(parts) == 2 && strings.TrimSpace(parts[0]) != "" && strings.TrimSpace(parts[1]) != "" {
		return strings.TrimSpace(parts[0])
	}
	return name
}

type qqAvatarSearch struct {
	Code int `json:"code"`
	Data struct {
		Song struct {
			List []struct {
				Name   string `json:"songname"`
				Singer []struct {
					Name string `json:"name"`
					MID  string `json:"mid"`
				} `json:"singer"`
			} `json:"list"`
		} `json:"song"`
	} `json:"data"`
}

func (result qqAvatarSearch) avatarCandidates(artist, title string) []string {
	key, songKey := musicArtistKey(artist), musicTitleKey(title)
	if key == "" {
		return nil
	}
	type candidate struct {
		url                   string
		trackMatches, credits int
	}
	var candidates []candidate
	indexByURL := make(map[string]int)
	for _, song := range result.Data.Song.List {
		trackMatch := songKey != "" && musicTitleKey(song.Name) == songKey
		for _, singer := range song.Singer {
			if musicArtistKey(singer.Name) != key && (!trackMatch || !sameMusicCredit(artist, singer.Name)) {
				continue
			}
			image := qqArtistAvatarPrefix + singer.MID + ".jpg"
			if !qqArtistAvatarURL.MatchString(image) {
				continue
			}
			index, known := indexByURL[image]
			if !known {
				index = len(candidates)
				indexByURL[image] = index
				candidates = append(candidates, candidate{url: image})
			}
			candidates[index].credits++
			if trackMatch {
				candidates[index].trackMatches++
			}
		}
	}
	slices.SortStableFunc(candidates, func(a, b candidate) int {
		if byTrack := cmp.Compare(b.trackMatches, a.trackMatches); byTrack != 0 {
			return byTrack
		}
		return cmp.Compare(b.credits, a.credits)
	})
	urls := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		urls = append(urls, candidate.url)
	}
	return urls
}

func lookupQQArtistAvatars(ctx context.Context, keyword, artist, title string) ([]string, error) {
	query := url.Values{"format": {"json"}, "p": {"1"}, "n": {"20"}, "cr": {"1"}, "w": {keyword}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://c.y.qq.com/soso/fcgi-bin/client_search_cp?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", "https://y.qq.com/")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("QQ music search: HTTP %d", resp.StatusCode)
	}
	var result qqAvatarSearch
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return nil, err
	}
	if result.Code != 0 {
		return nil, fmt.Errorf("QQ music search: code %d", result.Code)
	}
	return result.avatarCandidates(artist, title), nil
}

func (s *Server) cacheScrapedArtistAvatar(ctx context.Context, artist, title, preferredURL string) error {
	if musicArtistKey(artist) == "" || len(artist) > 320 {
		return nil
	}
	avatar, err := s.catalog.StoredMusicArtistAvatar(ctx, artist)
	if err != nil || avatar.Path != "" {
		return err
	}
	if preferredURL == "" && avatar.RetryAfter > time.Now().Unix() {
		return nil
	}
	if _, exists := s.artistAvatarDownloads.LoadOrStore(artist, struct{}{}); exists {
		return nil
	}
	defer s.artistAvatarDownloads.Delete(artist)

	wait, stopWaiting := context.WithTimeout(ctx, 8*time.Second)
	defer stopWaiting()
	select {
	case s.artistAvatarLookup <- struct{}{}:
		defer func() { <-s.artistAvatarLookup }()
	case <-wait.Done():
		return wait.Err()
	}

	lookup, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	key := "artist-" + coverHash([]byte(artist))
	tried := make(map[string]bool)
	var lastError error
	tryImages := func(urls []string) bool {
		for _, image := range urls {
			if lookup.Err() != nil || len(tried) == 4 {
				break
			}
			if tried[image] || !qqArtistAvatarURL.MatchString(image) {
				continue
			}
			tried[image] = true
			download, stopDownload := context.WithTimeout(lookup, 3*time.Second)
			path, hash, err := s.storeScrapeCover(download, key, image)
			stopDownload()
			if err != nil {
				lastError = err
				continue
			}
			lastError = s.catalog.SaveMusicArtistAvatar(ctx, artist, path, hash)
			return true
		}
		return false
	}
	if tryImages([]string{preferredURL}) {
		return lastError
	}
	keywords := []string{artist}
	if title != "" {
		keywords = []string{artist + " " + title, artist}
	}
	for _, keyword := range keywords {
		if lookup.Err() != nil || len(tried) == 4 {
			break
		}
		search, stopSearch := context.WithTimeout(lookup, 3*time.Second)
		urls, err := lookupQQArtistAvatars(search, keyword, artist, title)
		stopSearch()
		if err != nil {
			lastError = err
			continue
		}
		if tryImages(urls) {
			return lastError
		}
	}
	_ = s.catalog.DeferMusicArtistAvatarLookup(ctx, artist, time.Now().Add(5*time.Minute).Unix())
	return lastError
}
