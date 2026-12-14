package dav

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"croon/server/internal/vault"
)

// SourceConfig 是 webdav 媒体源存在 sources.config 里的结构。
// Password 落库前会被 vault 加密，字段名带 _enc 提醒这一点。
type SourceConfig struct {
	URL         string `json:"url"`
	Username    string `json:"username"`
	PasswordEnc string `json:"password_enc"`
}

// LoadConfig 解析配置并用密钥解出口令。
func LoadConfig(raw string, key []byte) (SourceConfig, string, error) {
	var cfg SourceConfig
	if strings.TrimSpace(raw) == "" {
		return cfg, "", errors.New("source has no config")
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return cfg, "", fmt.Errorf("parse source config: %w", err)
	}
	if cfg.URL == "" {
		return cfg, "", errors.New("source config is missing url")
	}
	if cfg.PasswordEnc == "" {
		return cfg, "", nil
	}
	secret, err := vault.Decrypt(key, cfg.PasswordEnc)
	if err != nil {
		return cfg, "", fmt.Errorf("decrypt source password: %w", err)
	}
	return cfg, secret, nil
}

// StoreConfig 加密口令后序列化成可以写库的 JSON。
func StoreConfig(rawURL, username, password string, key []byte) (string, error) {
	cfg := SourceConfig{URL: strings.TrimRight(strings.TrimSpace(rawURL), "/"), Username: username}
	if password != "" {
		enc, err := vault.Encrypt(key, password)
		if err != nil {
			return "", err
		}
		cfg.PasswordEnc = enc
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

type Client struct {
	base *url.URL
	user string
	pass string
	http *http.Client
}

func New(cfg SourceConfig, password string) (*Client, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("parse webdav url: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("webdav url must be http or https")
	}
	return &Client{
		base: u,
		user: cfg.Username,
		pass: password,
		http: &http.Client{Timeout: 60 * time.Second},
	}, nil
}

type Entry struct {
	Path    string // 相对于 base 的路径，不带开头斜杠
	IsDir   bool
	Size    int64
	ModTime int64
}

const propfindBody = `<?xml version="1.0" encoding="utf-8"?>
<d:propfind xmlns:d="DAV:">
  <d:prop><d:resourcetype/><d:getcontentlength/><d:getlastmodified/></d:prop>
</d:propfind>`

type multistatus struct {
	Responses []struct {
		Href     string `xml:"href"`
		Propstat []struct {
			Prop struct {
				ResourceType struct {
					Collection *struct{} `xml:"collection"`
				} `xml:"resourcetype"`
				ContentLength string `xml:"getcontentlength"`
				LastModified  string `xml:"getlastmodified"`
			} `xml:"prop"`
		} `xml:"propstat"`
	} `xml:"response"`
}

// Propfind 列目录。depth=1 只列直接子项。
func (c *Client) Propfind(ctx context.Context, rel string, depth int) ([]Entry, error) {
	target := c.resolve(rel)

	req, err := http.NewRequestWithContext(ctx, "PROPFIND", target.String(), strings.NewReader(propfindBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Depth", strconv.Itoa(depth))
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	if c.user != "" {
		req.SetBasicAuth(c.user, c.pass)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusMultiStatus && resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("webdav propfind %q: status %d", rel, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}

	return c.parseMultistatus(body, rel)
}

func (c *Client) parseMultistatus(body []byte, requested string) ([]Entry, error) {
	var ms multistatus
	if err := xml.Unmarshal(body, &ms); err != nil {
		return nil, fmt.Errorf("parse webdav response: %w", err)
	}

	basePath := strings.TrimSuffix(c.base.Path, "/")
	requested = strings.Trim(requested, "/")

	out := make([]Entry, 0, len(ms.Responses))
	for _, r := range ms.Responses {
		href := r.Href
		if u, err := url.Parse(href); err == nil {
			href = u.Path
		}
		if unescaped, err := url.PathUnescape(href); err == nil {
			href = unescaped
		}

		rel := strings.TrimPrefix(href, basePath)
		rel = strings.Trim(rel, "/")

		if rel == requested {
			continue // PROPFIND 会把请求的目录自己也返回一次
		}

		isDir := strings.HasSuffix(href, "/")
		var size, mtime int64
		for _, ps := range r.Propstat {
			if ps.Prop.ResourceType.Collection != nil {
				isDir = true
			}
			if modified, err := http.ParseTime(strings.TrimSpace(ps.Prop.LastModified)); err == nil {
				mtime = modified.UnixNano()
			}
			if ps.Prop.ContentLength != "" {
				size, _ = strconv.ParseInt(ps.Prop.ContentLength, 10, 64)
			}
		}

		out = append(out, Entry{Path: rel, IsDir: isDir, Size: size, ModTime: mtime})
	}
	return out, nil
}

// Get 发起带 Range 的 GET。调用方负责关闭 Body。
func (c *Client) Get(ctx context.Context, rel, rangeHeader string) (*http.Response, error) {
	target := c.resolve(rel)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, err
	}
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	if c.user != "" {
		req.SetBasicAuth(c.user, c.pass)
	}
	return c.http.Do(req)
}

func (c *Client) resolve(rel string) *url.URL {
	u := *c.base
	joined := path.Join(c.base.Path, rel)
	if rel == "" || strings.HasSuffix(rel, "/") {
		joined += "/"
	}
	u.Path = joined
	u.RawQuery = ""
	return &u
}
