package httpapi

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

// Feed URLs and enclosure URLs come from outside the server. Validate the
// resolved address at dial time so redirects and DNS changes get the same checks.
var nonPublicNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001::/32"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
}

func publicPodcastIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" {
		return false
	}
	for _, network := range nonPublicNetworks {
		if network.Contains(ip) {
			return false
		}
	}
	return true
}

func validatePodcastURL(u *url.URL) error {
	if (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
		return errors.New("a public HTTP or HTTPS URL is required")
	}
	if port := u.Port(); port != "" && port != "80" && port != "443" {
		return errors.New("podcast URLs must use port 80 or 443")
	}
	return nil
}

var podcastHTTP = &http.Client{
	Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil {
				return nil, err
			}
			dialer := net.Dialer{Timeout: 5 * time.Second}
			for _, ip := range ips {
				if publicPodcastIP(ip) {
					conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
					if err == nil {
						return conn, nil
					}
				}
			}
			return nil, errors.New("podcast host has no reachable public address")
		},
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		IdleConnTimeout:       30 * time.Second,
		MaxIdleConns:          8,
	},
	CheckRedirect: func(r *http.Request, previous []*http.Request) error {
		if len(previous) >= 6 {
			return errors.New("too many podcast redirects")
		}
		return validatePodcastURL(r.URL)
	},
}

func fetchPodcast(ctx context.Context, rawURL string) (*http.Response, error) {
	res, err := openPodcast(ctx, http.MethodGet, rawURL, "")
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("podcast host returned HTTP %d", res.StatusCode)
	}
	return res, nil
}

func openPodcast(ctx context.Context, method, rawURL, byteRange string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
	if err != nil {
		return nil, errors.New("invalid podcast URL")
	}
	if err := validatePodcastURL(req.URL); err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Croon podcast")
	req.Header.Set("Accept-Encoding", "identity")
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}
	res, err := podcastHTTP.Do(req)
	if err != nil {
		return nil, errors.New("could not reach public podcast host")
	}
	return res, nil
}

type rssFeed struct {
	Channel struct {
		Title string `xml:"title"`
		Items []struct {
			GUID        string `xml:"guid"`
			Title       string `xml:"title"`
			Description string `xml:"description"`
			Date        string `xml:"pubDate"`
			Enclosure   struct {
				URL  string `xml:"url,attr"`
				Type string `xml:"type,attr"`
			} `xml:"enclosure"`
		} `xml:"item"`
	} `xml:"channel"`
}

type feedEpisode struct {
	GUID, Title, Description, Published, Audio string
}

func readPodcast(ctx context.Context, feedURL string) (string, []feedEpisode, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := fetchPodcast(ctx, feedURL)
	if err != nil {
		return "", nil, err
	}
	defer res.Body.Close()
	const limit = 8 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(data) > limit {
		return "", nil, errors.New("could not read RSS feed within size limit")
	}
	var feed rssFeed
	if err := xml.Unmarshal(data, &feed); err != nil || strings.TrimSpace(feed.Channel.Title) == "" {
		return "", nil, errors.New("invalid podcast RSS feed")
	}
	episodes := make([]feedEpisode, 0)
	for _, item := range feed.Channel.Items {
		if item.Enclosure.URL == "" || (item.Enclosure.Type != "" && !strings.HasPrefix(item.Enclosure.Type, "audio/") && item.Enclosure.Type != "application/octet-stream") {
			continue
		}
		ref, err := url.Parse(item.Enclosure.URL)
		if err != nil {
			continue
		}
		absolute := res.Request.URL.ResolveReference(ref)
		if validatePodcastURL(absolute) != nil {
			continue
		}
		guid := strings.TrimSpace(item.GUID)
		if guid == "" {
			guid = absolute.String()
		}
		date := ""
		for _, layout := range []string{time.RFC1123Z, time.RFC1123, time.RFC822Z, time.RFC3339} {
			if parsed, err := time.Parse(layout, strings.TrimSpace(item.Date)); err == nil {
				date = parsed.UTC().Format(time.RFC3339)
				break
			}
		}
		episodes = append(episodes, feedEpisode{guid, strings.TrimSpace(item.Title), item.Description, date, absolute.String()})
	}
	return strings.TrimSpace(feed.Channel.Title), episodes, nil
}
