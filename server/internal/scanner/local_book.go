package scanner

import (
	"context"
	"crypto/md5"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"croon/server/internal/toolbin"
)

type embeddedChapter struct {
	Start string            `json:"start_time"`
	End   string            `json:"end_time"`
	Tags  map[string]string `json:"tags"`
}

type audioDetails struct {
	Format  struct{ Tags map[string]string }
	Streams []struct {
		Tags        map[string]string
		Disposition struct {
			Attached int `json:"attached_pic"`
		}
	}
	Chapters []embeddedChapter
}

func probeBook(ctx context.Context, path string) (audioDetails, error) {
	var data audioDetails
	bin, ok := toolbin.Resolve("CROON_FFPROBE", "ffprobe")
	if !ok {
		return data, fmt.Errorf("ffprobe unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, bin, "-v", "error", "-protocol_whitelist", "file",
		"-show_entries", "format_tags:stream_tags:stream_disposition=attached_pic:chapter=start_time,end_time:chapter_tags=title",
		"-of", "json", path).Output()
	if err != nil {
		return data, err
	}
	err = json.Unmarshal(output, &data)
	return data, err
}

type EmbeddedChapter struct {
	Title   string `json:"title"`
	StartMS int64  `json:"start_ms"`
	EndMS   int64  `json:"end_ms"`
}

func EmbeddedChapters(ctx context.Context, path string) ([]EmbeddedChapter, error) {
	chapters := []EmbeddedChapter{}
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Ext(path), ".m4b") {
		return chapters, nil
	}
	data, err := probeBook(ctx, path)
	if err != nil {
		return chapters, err
	}
	for _, chapter := range data.Chapters {
		start, e1 := strconv.ParseFloat(chapter.Start, 64)
		end, e2 := strconv.ParseFloat(chapter.End, 64)
		if e1 == nil && e2 == nil && start >= 0 && end > start && end < 86400*365 {
			chapters = append(chapters, EmbeddedChapter{tag(chapter.Tags, "title"), int64(start * 1000), int64(end * 1000)})
		}
	}
	sort.SliceStable(chapters, func(i, j int) bool { return chapters[i].StartMS < chapters[j].StartMS })
	return chapters, nil
}

func tag(values map[string]string, names ...string) string {
	for _, name := range names {
		for key, value := range values {
			if strings.EqualFold(key, name) && strings.TrimSpace(value) != "" {
				return strings.TrimSpace(value)
			}
		}
	}
	return ""
}

func readSmall(root *os.Root, name string, limit int64) []byte {
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil
	}
	file, err := root.Open(name)
	if err != nil {
		return nil
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil
	}
	value, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(value)) > limit {
		return nil
	}
	return value
}

func (s *Scanner) WithDataDir(path string) *Scanner {
	s.dataDir = path
	return s
}

func (s *Scanner) importLocalBook(ctx context.Context, id int64, dir, audio string, changed bool) error {
	dirRoot, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer dirRoot.Close()
	work, err := s.repo.GetWork(ctx, id)
	if err != nil {
		return err
	}
	if work.Author != "" && work.Narrator != "" && work.Summary != "" && work.CoverPath != nil {
		return nil
	}
	narrator := strings.TrimSpace(string(readSmall(dirRoot, "reader.txt", 16<<10)))
	summary := strings.TrimSpace(string(readSmall(dirRoot, "desc.txt", 256<<10)))
	var opf struct {
		Metadata struct {
			Creator     string `xml:"creator"`
			Description string `xml:"description"`
			Contributor []struct {
				Role string `xml:"role,attr"`
				Name string `xml:",chardata"`
			} `xml:"contributor"`
		} `xml:"metadata"`
	}
	opfData := readSmall(dirRoot, "metadata.opf", 256<<10)
	if len(opfData) == 0 {
		if entries, err := fs.ReadDir(dirRoot.FS(), "."); err == nil {
			for _, entry := range entries {
				if strings.EqualFold(filepath.Ext(entry.Name()), ".opf") {
					opfData = readSmall(dirRoot, entry.Name(), 256<<10)
					if len(opfData) > 0 {
						break
					}
				}
			}
		}
	}
	var author string
	var image []byte
	if work.CoverPath == nil && s.dataDir != "" {
		for _, name := range []string{"cover.jpg", "cover.png", "cover.jpeg", "cover.webp", "folder.jpg"} {
			image = readSmall(dirRoot, name, 8<<20)
			if imageExtension(image) != "" {
				break
			}
			image = nil
		}
	}
	if info, err := os.Lstat(audio); changed && err == nil && info.Mode().IsRegular() && !isStrmFile(audio) {
		if data, err := probeBook(ctx, audio); err == nil {
			all := []map[string]string{data.Format.Tags}
			for _, stream := range data.Streams {
				all = append(all, stream.Tags)
				if stream.Disposition.Attached == 1 && work.CoverPath == nil && len(image) == 0 && s.dataDir != "" {
					image = extractCover(ctx, audio)
				}
			}
			for _, tags := range all {
				if author == "" {
					author = tag(tags, "author", "artist", "album_artist")
				}
				if narrator == "" {
					narrator = tag(tags, "narrator", "composer")
				}
				if summary == "" {
					summary = tag(tags, "description", "comment")
				}
			}
		}
	}
	if xml.Unmarshal(opfData, &opf) == nil {
		if author == "" {
			author = strings.TrimSpace(opf.Metadata.Creator)
		}
		if summary == "" {
			summary = strings.TrimSpace(opf.Metadata.Description)
		}
		if narrator == "" {
			for _, credit := range opf.Metadata.Contributor {
				if credit.Role == "nrt" {
					narrator = strings.TrimSpace(credit.Name)
					break
				}
			}
		}
	}
	var cover, coverHash string
	if ext := imageExtension(image); ext != "" {
		cover = fmt.Sprintf("covers/local-%d%s", id, ext)
		coverHash = fmt.Sprintf("%x", md5.Sum(image))
		dest := filepath.Join(s.dataDir, filepath.FromSlash(cover))
		if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
			return err
		}
		tmp, err := os.CreateTemp(filepath.Dir(dest), ".local-cover-")
		if err != nil {
			return err
		}
		defer os.Remove(tmp.Name())
		_, writeErr := tmp.Write(image)
		closeErr := tmp.Close()
		if writeErr != nil {
			return writeErr
		}
		if closeErr != nil {
			return closeErr
		}
		if err := os.Rename(tmp.Name(), dest); err != nil {
			return err
		}
	}
	if author == "" && narrator == "" && summary == "" && cover == "" {
		return nil
	}
	return s.repo.FillLocalBook(ctx, id, author, narrator, summary, cover, coverHash)
}

func imageExtension(data []byte) string {
	return map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/webp": ".webp"}[http.DetectContentType(data)]
}

func extractCover(ctx context.Context, path string) []byte {
	bin, ok := toolbin.Resolve("CROON_FFMPEG", "ffmpeg")
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-v", "error", "-protocol_whitelist", "file", "-i", path,
		"-map", "0:v:0", "-frames:v", "1", "-c:v", "mjpeg", "-f", "image2pipe", "pipe:1")
	pipe, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil
	}
	const limit = 8 << 20
	image, readErr := io.ReadAll(io.LimitReader(pipe, limit+1))
	if len(image) > limit {
		_ = cmd.Process.Kill()
	}
	if cmd.Wait() != nil || readErr != nil || len(image) > limit {
		return nil
	}
	return image
}
