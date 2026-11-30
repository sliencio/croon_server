package hls

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"croon/server/internal/toolbin"
)

var ErrFFmpegUnavailable = errors.New("ffmpeg is unavailable")

var segmentPattern = regexp.MustCompile(`^seg\d{5}\.ts$`)

const (
	defaultIdleTTL = 30 * time.Minute
	startupTimeout = 25 * time.Second
)

type Manager struct {
	dataDir  string
	ffmpeg   string
	ffmpegOK bool
	idleTTL  time.Duration
	logger   *slog.Logger

	mu       sync.Mutex
	sessions map[int64]*session
}

type session struct {
	dir      string
	cmd      *exec.Cmd
	done     chan error
	lastUsed time.Time
}

func NewManager(dataDir string, logger *slog.Logger) *Manager {
	if logger == nil {
		logger = slog.Default()
	}
	// 发布包不自带 ffmpeg，用系统安装的那份；也可以用 CROON_FFMPEG 指定。
	ffmpeg, ok := toolbin.Resolve("CROON_FFMPEG", "ffmpeg")
	if !ok {
		logger.Warn("ffmpeg not found; HLS and transcoding are unavailable",
			"hint", "install ffmpeg, put it in bin/ next to the server binary, or set CROON_FFMPEG")
	}
	return &Manager{
		dataDir:  dataDir,
		ffmpeg:   ffmpeg,
		ffmpegOK: ok,
		idleTTL:  defaultIdleTTL,
		logger:   logger,
		sessions: map[int64]*session{},
	}
}

// FFmpegHint 在找不到 ffmpeg 时说明查找顺序，便于部署方自查。
func (m *Manager) FFmpegHint() string {
	if m == nil || m.ffmpegOK {
		return ""
	}
	return "ffmpeg was not found; looked at $CROON_FFMPEG, the bin/ directory next to the server binary, and PATH"
}

// Ensure 保证某个音轨有可用的 HLS 会话，返回分片目录。
// 已经在转的会话直接复用，不会重复起 ffmpeg。
func (m *Manager) Ensure(ctx context.Context, trackID int64, input string) (string, error) {
	if !m.ffmpegOK {
		return "", ErrFFmpegUnavailable
	}
	m.mu.Lock()
	s := m.sessions[trackID]
	if s == nil {
		s = m.start(trackID, input)
		m.sessions[trackID] = s
	}
	s.lastUsed = time.Now()
	dir, done := s.dir, s.done
	m.mu.Unlock()

	playlist := filepath.Join(dir, "index.m3u8")
	if err := waitForPlaylist(ctx, playlist, done); err != nil {
		return "", err
	}
	return dir, nil
}

func (m *Manager) SegmentPath(trackID int64, name string) (string, bool) {
	if !segmentPattern.MatchString(name) {
		return "", false
	}

	m.mu.Lock()
	s := m.sessions[trackID]
	if s != nil {
		s.lastUsed = time.Now()
	}
	m.mu.Unlock()

	if s == nil {
		return "", false
	}

	full := filepath.Join(s.dir, name)
	if _, err := os.Stat(full); err != nil {
		return "", false
	}
	return full, true
}

func (m *Manager) start(trackID int64, input string) *session {
	dir := filepath.Join(m.dataDir, "hls", fmt.Sprint(trackID))
	// 重新转码前先清掉旧分片，避免残留的 segment 被当成新内容。
	_ = os.RemoveAll(dir)
	_ = os.MkdirAll(dir, 0o755)

	args := []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-i", input,
		"-vn",
		"-c:a", "aac", "-b:a", "128k",
		"-f", "hls",
		"-hls_time", "6",
		"-hls_list_size", "0",
		"-hls_playlist_type", "event",
		"-hls_segment_filename", filepath.Join(dir, "seg%05d.ts"),
		filepath.Join(dir, "index.m3u8"),
	}

	cmd := exec.Command(m.ffmpeg, args...)
	done := make(chan error, 1)

	if err := cmd.Start(); err != nil {
		m.logger.Error("start ffmpeg failed", "track_id", trackID, "err", err)
		done <- err
		close(done)
		return &session{dir: dir, done: done, lastUsed: time.Now()}
	}

	m.logger.Info("transcode started", "track_id", trackID, "pid", cmd.Process.Pid)

	go func() {
		err := cmd.Wait()
		if err != nil {
			m.logger.Warn("ffmpeg exited with error", "track_id", trackID, "err", err)
		}
		done <- err
		close(done)
	}()

	return &session{dir: dir, cmd: cmd, done: done, lastUsed: time.Now()}
}

// StartGC 定期清理长时间没人访问的会话，避免磁盘被分片吃满。
func (m *Manager) StartGC(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(2 * time.Minute)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.sweep()
			}
		}
	}()
}

func (m *Manager) sweep() {
	cutoff := time.Now().Add(-m.idleTTL)

	m.mu.Lock()
	stale := make([]*session, 0)
	for id, s := range m.sessions {
		if s.lastUsed.Before(cutoff) {
			delete(m.sessions, id)
			stale = append(stale, s)
		}
	}
	m.mu.Unlock()

	for _, s := range stale {
		if s.cmd != nil && s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
		}
		_ = os.RemoveAll(s.dir)
		m.logger.Info("hls session evicted", "dir", s.dir)
	}
}

func waitForPlaylist(ctx context.Context, playlist string, done <-chan error) error {
	deadline := time.After(startupTimeout)
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()

		case <-deadline:
			return errors.New("transcoding did not produce a playlist in time")

		case err := <-done:
			// ffmpeg 结束了：如果播放列表已经写出来，短文件照样能播。
			if _, statErr := os.Stat(playlist); statErr == nil {
				return nil
			}
			if err == nil {
				err = errors.New("ffmpeg produced no output")
			}
			return err

		case <-ticker.C:
			if _, err := os.Stat(playlist); err == nil {
				return nil
			}
		}
	}
}
