package hls

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
)

// fileSessions 记录正在进行的整段转码，保证同一音轨只跑一个 ffmpeg。
var fileSessions sync.Map // map[int64]*fileJob

type fileJob struct {
	done chan struct{}
	err  error
}

// EnsureFile 把音轨整段转成一个 AAC 容器并返回路径。
// 相比 HLS，这条路所有浏览器的 <audio> 都能直接播（HLS 只有 Safari 原生支持）。
// 代价是首次要等整段转完，之后命中缓存即时返回。
func (m *Manager) EnsureFile(ctx context.Context, trackID int64, input string) (string, error) {
	target := filepath.Join(m.dataDir, "transcode", fmt.Sprintf("%d.m4a", trackID))

	if _, err := os.Stat(target); err == nil {
		return target, nil
	}
	if !m.ffmpegOK {
		return "", ErrFFmpegUnavailable
	}

	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", err
	}

	job := &fileJob{done: make(chan struct{})}
	actual, loaded := fileSessions.LoadOrStore(trackID, job)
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
		fileSessions.Delete(trackID)
	}()

	tmp := target + ".part"
	m.logger.Info("transcode started", "track_id", trackID)
	cmd := exec.Command(m.ffmpeg, aacArgs(input, tmp)...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		_ = os.Remove(tmp)
		job.err = fmt.Errorf("ffmpeg failed: %v: %s", err, truncate(string(output), 400))
		m.logger.Warn("transcode failed", "track_id", trackID, "err", job.err)
		return "", job.err
	}

	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		job.err = err
		return "", err
	}

	m.logger.Info("transcode finished", "track_id", trackID, "path", target)
	return target, nil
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
