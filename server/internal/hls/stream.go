package hls

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
)

// errStreamClosed 标记客户端主动断开，用于把日志和真正的转码失败区分开。
var errStreamClosed = errors.New("stream closed by client")

// OpenStream 边转边发：ffmpeg 的标准输出直接交给调用方读取。
//
// 和 EnsureFile 的区别是不等整段转完。远程音源（.strm 指向的网盘地址）
// 往往要先把整集下载下来才能出第一个字节，客户端就会长时间停在"正在加载"。
// 流式转码只等第一个编码块，通常一两秒就能开播。
//
// start 大于 0 时用输入定位跳过前面的内容，断点续听不必从头转。
func (m *Manager) OpenStream(ctx context.Context, trackID int64, input string, format Format, start float64) (io.ReadCloser, error) {
	if !m.ffmpegOK {
		return nil, ErrFFmpegUnavailable
	}
	if format != FormatMP3 {
		format = FormatAAC
	}

	cmd := exec.CommandContext(ctx, m.ffmpeg, streamArgs(format, input, start)...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr := &boundedBuffer{limit: 4096}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}

	m.logger.Info("transcode stream started",
		"track_id", trackID, "format", string(format), "start", start)
	return &streamReader{
		r: stdout, cmd: cmd, stderr: stderr,
		logger: m.logger, trackID: trackID, format: format,
	}, nil
}

func streamArgs(format Format, input string, start float64) []string {
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin"}
	if start > 0 {
		// 放在 -i 之前是输入定位：http(s) 源会用 Range 直接跳过前面的内容。
		args = append(args, "-ss", strconv.FormatFloat(start, 'f', 3, 64))
	}
	args = append(args, "-i", input, "-vn")
	if format == FormatMP3 {
		// MP3 本身就是逐帧可播的，直接吐字节流即可。
		return append(args,
			"-c:a", "libmp3lame", "-b:a", "128k", "-f", "mp3", "pipe:1")
	}
	// AAC 在 MP4 里要分片才能边写边播：moov 前置且每个分片自带索引。
	return append(args,
		"-c:a", "aac", "-b:a", "128k",
		"-movflags", "frag_keyframe+empty_moov+default_base_moof",
		"-f", "mp4", "pipe:1")
}

// streamReader 在读结束时回收 ffmpeg 进程。
// 必须由读的一方触发 Wait：StdoutPipe 的约定是读取完成之前不能 Wait。
type streamReader struct {
	r       io.ReadCloser
	cmd     *exec.Cmd
	stderr  *boundedBuffer
	logger  *slog.Logger
	trackID int64
	format  Format

	once sync.Once
}

func (s *streamReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if err != nil {
		s.finish(err)
	}
	return n, err
}

func (s *streamReader) Close() error {
	s.finish(errStreamClosed)
	return nil
}

func (s *streamReader) finish(readErr error) {
	s.once.Do(func() {
		if readErr != nil && !errors.Is(readErr, io.EOF) && s.cmd.Process != nil {
			// 读端已经不要数据了，与其等 ffmpeg 写完，不如直接结束它。
			_ = s.cmd.Process.Kill()
		}
		waitErr := s.cmd.Wait()
		switch {
		case errors.Is(readErr, errStreamClosed):
			s.logger.Info("transcode stream closed", "track_id", s.trackID)
		case waitErr != nil:
			s.logger.Warn("transcode stream failed", "track_id", s.trackID,
				"format", string(s.format), "err", waitErr, "stderr", s.stderr.String())
		default:
			s.logger.Info("transcode stream finished", "track_id", s.trackID, "format", string(s.format))
		}
	})
}

// CacheWriter 把流式转码的字节同时落盘，正常结束才替换成正式缓存。
// 这样"第一次听"是流式，第二次起就是可拖动的完整文件。
type CacheWriter struct {
	file   *os.File
	tmp    string
	target string
	closed bool
}

func (m *Manager) CacheWriter(trackID int64, format Format) (*CacheWriter, error) {
	target := m.cachePath(trackID, format)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return nil, err
	}
	// 临时文件必须唯一：同一集被两个客户端同时播时，共用一个 .part
	// 会互相截断，最后拼出一份坏缓存。
	f, err := os.CreateTemp(filepath.Dir(target), filepath.Base(target)+".*.part")
	if err != nil {
		return nil, err
	}
	return &CacheWriter{file: f, tmp: f.Name(), target: target}, nil
}

func (w *CacheWriter) Write(p []byte) (int, error) {
	return w.file.Write(p)
}

// Commit 把临时文件换成正式缓存。
func (w *CacheWriter) Commit() error {
	if w.closed {
		return os.ErrClosed
	}
	w.closed = true
	if err := w.file.Close(); err != nil {
		_ = os.Remove(w.tmp)
		return err
	}
	return os.Rename(w.tmp, w.target)
}

// Abort 丢弃这次没转完的内容，绝不留下能被当成完整文件的半截缓存。
func (w *CacheWriter) Abort() {
	if w.closed {
		return
	}
	w.closed = true
	_ = w.file.Close()
	_ = os.Remove(w.tmp)
}

// boundedBuffer 只保留最后一段 stderr，避免长转码把内存吃满。
type boundedBuffer struct {
	limit int
	buf   []byte
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.limit {
		b.buf = b.buf[len(b.buf)-b.limit:]
	}
	return len(p), nil
}

func (b *boundedBuffer) String() string {
	return string(b.buf)
}
