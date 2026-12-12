package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"croon/server/internal/catalog"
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
				Singer []struct {
					Name string `json:"name"`
					MID  string `json:"mid"`
				} `json:"singer"`
			} `json:"list"`
		} `json:"song"`
	} `json:"data"`
}

func (result qqAvatarSearch) avatarFor(artist string) string {
	key := musicArtistKey(artist)
	var match string
	for _, song := range result.Data.Song.List {
		for _, singer := range song.Singer {
			if key == "" || musicArtistKey(singer.Name) != key {
				continue
			}
			image := qqArtistAvatarPrefix + singer.MID + ".jpg"
			if !qqArtistAvatarURL.MatchString(image) {
				continue
			}
			if match != "" && match != image {
				return ""
			}
			match = image
		}
	}
	return match
}

func lookupQQArtistAvatar(ctx context.Context, artist string) (string, error) {
	query := url.Values{"format": {"json"}, "p": {"1"}, "n": {"20"}, "cr": {"1"}, "w": {artist}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://c.y.qq.com/soso/fcgi-bin/client_search_cp?"+query.Encode(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", "https://y.qq.com/")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("QQ music search: HTTP %d", resp.StatusCode)
	}
	var result qqAvatarSearch
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return "", err
	}
	if result.Code != 0 {
		return "", fmt.Errorf("QQ music search: code %d", result.Code)
	}
	return result.avatarFor(artist), nil
}

func (s *Server) resolveMusicArtistAvatar(ctx context.Context, artist, avatarURL string) (catalog.MusicArtistAvatar, error) {
	avatar, err := s.catalog.StoredMusicArtistAvatar(ctx, artist)
	if err != nil || avatar.Path != "" || len(artist) > 320 {
		return avatar, err
	}
	if avatarURL == "" && avatar.RetryAfter > time.Now().Unix() {
		return avatar, nil
	}
	done := make(chan struct{})
	if current, exists := s.artistAvatarDownloads.LoadOrStore(artist, done); exists {
		select {
		case <-current.(chan struct{}):
			return s.catalog.StoredMusicArtistAvatar(ctx, artist)
		case <-ctx.Done():
			return avatar, ctx.Err()
		}
	}
	defer func() {
		close(done)
		s.artistAvatarDownloads.Delete(artist)
	}()
	if avatarURL == "" {
		// Browsing a large library must not start an unbounded number of external requests.
		wait, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		select {
		case s.artistAvatarLookup <- struct{}{}:
			defer func() { <-s.artistAvatarLookup }()
		case <-wait.Done():
			return avatar, wait.Err()
		}
		search, cancelSearch := context.WithTimeout(ctx, 4*time.Second)
		avatarURL, err = lookupQQArtistAvatar(search, artist)
		cancelSearch()
		if avatarURL == "" {
			delay := 24 * time.Hour
			if err != nil {
				delay = 5 * time.Minute
			}
			_ = s.catalog.DeferMusicArtistAvatarLookup(ctx, artist, time.Now().Add(delay).Unix())
			return avatar, err
		}
	}
	download, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	path, hash, err := s.storeScrapeCover(download, "artist-"+coverHash([]byte(artist)), avatarURL)
	if err != nil {
		_ = s.catalog.DeferMusicArtistAvatarLookup(ctx, artist, time.Now().Add(5*time.Minute).Unix())
		return avatar, err
	}
	if err := s.catalog.SaveMusicArtistAvatar(ctx, artist, path, hash); err != nil {
		return avatar, err
	}
	return catalog.MusicArtistAvatar{Path: path, Hash: hash}, nil
}
