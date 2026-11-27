package scanner

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"croon/server/internal/toolbin"
)

// NoopProber 用于没有 ffprobe 的环境：时长一律 0，其余功能不受影响。
type NoopProber struct{}

func (NoopProber) Duration(context.Context, string) (time.Duration, error) {
	return 0, nil
}

// FfprobeProber 调 ffprobe 读容器时长。整个媒体库扫描里这是最慢的一步，
// 所以扫描器会用 worker 池并发调用。
//
// ffprobe 不解码音频，只读容器头里的时长，比用 ffmpeg 省事也更准：
// 输出是机器可读的单个数字，不用从人读日志里抠。
type FfprobeProber struct {
	Bin string
}

func (p FfprobeProber) Duration(ctx context.Context, path string) (time.Duration, error) {
	bin := p.Bin
	if bin == "" {
		bin = "ffprobe"
	}
	out, err := exec.CommandContext(ctx, bin,
		"-v", "error",
		"-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1",
		path,
	).Output()
	if err != nil {
		return 0, err
	}

	seconds, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil {
		return 0, err
	}
	return time.Duration(seconds * float64(time.Second)), nil
}

// Detect 返回可用的 Prober：能找到 ffprobe 就用真的，否则降级。
// 查找顺序见 toolbin：CROON_FFPROBE → 可执行文件旁的 bin/ → PATH。
func Detect() Prober {
	bin, ok := toolbin.Resolve("CROON_FFPROBE", "ffprobe")
	if !ok {
		return NoopProber{}
	}
	return FfprobeProber{Bin: bin}
}
