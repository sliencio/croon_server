package hls

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"

	"croon/server/internal/toolbin"
)

func (m *Manager) FFmpegVersion(ctx context.Context) (string, error) {
	if m == nil || !m.ffmpegOK {
		return "", ErrFFmpegUnavailable
	}
	return toolbin.Version(ctx, m.ffmpeg)
}

// TestTranscode 对内置的一秒采样运行正式的 AAC 转码参数，测试文件使用独立临时目录。
func (m *Manager) TestTranscode(ctx context.Context) ([]byte, error) {
	if m == nil || !m.ffmpegOK {
		return nil, ErrFFmpegUnavailable
	}
	dir, err := os.MkdirTemp(m.dataDir, "transcode-test-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)

	input := filepath.Join(dir, "sample.wav")
	output := filepath.Join(dir, "sample.m4a")
	if err := os.WriteFile(input, testWAV(), 0600); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, m.ffmpeg, aacArgs(input, output)...)
	if detail, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, truncate(string(detail), 1000))
	}
	audio, err := os.ReadFile(output)
	if err != nil {
		return nil, err
	}
	if len(audio) < 8 || string(audio[4:8]) != "ftyp" {
		return nil, fmt.Errorf("ffmpeg did not produce an MPEG-4 audio file")
	}
	return audio, nil
}

func testWAV() []byte {
	const rate = 16000
	wav := make([]byte, 44+rate*2)
	copy(wav, "RIFF")
	binary.LittleEndian.PutUint32(wav[4:], uint32(len(wav)-8))
	copy(wav[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:], 16)
	binary.LittleEndian.PutUint16(wav[20:], 1)
	binary.LittleEndian.PutUint16(wav[22:], 1)
	binary.LittleEndian.PutUint32(wav[24:], rate)
	binary.LittleEndian.PutUint32(wav[28:], rate*2)
	binary.LittleEndian.PutUint16(wav[32:], 2)
	binary.LittleEndian.PutUint16(wav[34:], 16)
	copy(wav[36:], "data")
	binary.LittleEndian.PutUint32(wav[40:], rate*2)
	for i := range rate {
		sample := int16(math.Sin(2*math.Pi*440*float64(i)/rate) * 3000)
		binary.LittleEndian.PutUint16(wav[44+2*i:], uint16(sample))
	}
	return wav
}
