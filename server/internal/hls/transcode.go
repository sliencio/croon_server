package hls

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// Format 是整段转码的输出格式。
//
// 为什么要可选：浏览器的 <audio> 都认 AAC，但 VS Code 插件跑在自己的
// Electron 里，那份精简 ffmpeg.dll 只编进了 mp3/flac/vorbis，没有 AAC
// 解码器。给它 AAC 只会得到 MEDIA_ERR_SRC_NOT_SUPPORTED，所以插件要 MP3。
type Format string

const (
	FormatAAC Format = "aac"
	FormatMP3 Format = "mp3"
)

// ParseFormat 把查询参数规范成受支持的格式，空值按 AAC 处理。
// 第二个返回值表示参数是否合法。
func ParseFormat(raw string) (Format, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", string(FormatAAC):
		return FormatAAC, true
	case string(FormatMP3):
		return FormatMP3, true
	}
	return "", false
}

func (f Format) ext() string {
	if f == FormatMP3 {
		return "mp3"
	}
	return "m4a"
}

// contentType 是客户端拿到的 MIME。
func (f Format) ContentType() string {
	if f == FormatMP3 {
		return "audio/mpeg"
	}
	return "audio/mp4"
}

// fileKey 把音轨和格式一起做键：同一集可以同时缓存 m4a 和 mp3。
type fileKey struct {
	trackID int64
	format  Format
}

// fileSessions 记录正在进行的整段转码，保证同一音轨同一格式只跑一个 ffmpeg。
var fileSessions sync.Map // map[fileKey]*fileJob

type fileJob struct {
	done chan struct{}
	err  error
}

// EnsureFile 把音轨整段转成指定格式并返回文件路径。
// 相比 HLS，这条路所有浏览器的 <audio> 都能直接播（HLS 只有 Safari 原生支持）。
// 代价是首次要等整段转完，之后命中缓存即时返回。
func (m *Manager) EnsureFile(ctx context.Context, trackID int64, input string, format Format) (string, error) {
	if format != FormatMP3 {
		format = FormatAAC
	}
	target := m.cachePath(trackID, format)

	if _, err := os.Stat(target); err == nil {
		return target, nil
	}
	if !m.ffmpegOK {
		return "", ErrFFmpegUnavailable
	}

	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", err
	}

	key := fileKey{trackID: trackID, format: format}
	job := &fileJob{done: make(chan struct{})}
	actual, loaded := fileSessions.LoadOrStore(key, job)
	if loaded {
		// 别的地方已经在转了，等它结束。
		existing := actual.(*fileJob)
		select {
		case <-existing.done:
			if existing.err != nil {
				return "", existing.err
			}
			return target, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}

	defer func() {
		close(job.done)
		fileSessions.Delete(key)
	}()

	// 临时文件取唯一名，和流式转码的缓存写入互不干扰。
	tmpFile, err := os.CreateTemp(filepath.Dir(target), filepath.Base(target)+".*.part")
	if err != nil {
		return "", err
	}
	tmp := tmpFile.Name()
	_ = tmpFile.Close()

	m.logger.Info("transcode started", "track_id", trackID, "format", string(format))
	cmd := exec.Command(m.ffmpeg, encodeArgs(format, input, tmp)...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		_ = os.Remove(tmp)
		job.err = fmt.Errorf("ffmpeg failed: %v: %s", err, truncate(string(output), 400))
		m.logger.Warn("transcode failed", "track_id", trackID, "format", string(format), "err", job.err)
		return "", job.err
	}

	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		job.err = err
		return "", err
	}

	m.logger.Info("transcode finished", "track_id", trackID, "format", string(format), "path", target)
	return target, nil
}

// cachePath 是整段转码的缓存位置，格式不同文件不同。
func (m *Manager) cachePath(trackID int64, format Format) string {
	if format != FormatMP3 {
		format = FormatAAC
	}
	return filepath.Join(m.dataDir, "transcode", fmt.Sprintf("%d.%s", trackID, format.ext()))
}

// CachedPath 返回已经转好的整段文件；没有缓存时第二个返回值为 false。
func (m *Manager) CachedPath(trackID int64, format Format) (string, bool) {
	path := m.cachePath(trackID, format)
	if _, err := os.Stat(path); err != nil {
		return "", false
	}
	return path, true
}

func encodeArgs(format Format, input, output string) []string {
	if format == FormatMP3 {
		// libmp3lame 而不是 mp3_mf：后者只在 Windows 上可用，服务端跑在 Linux。
		return []string{
			"-hide_banner", "-loglevel", "error", "-y",
			"-i", input, "-vn", "-c:a", "libmp3lame", "-b:a", "128k",
			"-write_xing", "1", "-f", "mp3", output,
		}
	}
	return aacArgs(input, output)
}

func aacArgs(input, output string) []string {
	return []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-i", input, "-vn", "-c:a", "aac", "-b:a", "128k",
		"-movflags", "+faststart", "-f", "mp4", output,
	}
}

func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "…"
}
