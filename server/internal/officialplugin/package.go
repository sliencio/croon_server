package officialplugin

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

const magic = "CROONPK\x01"
const maxManifest = 4096
const cryptoSize = 12 + 16 + 64
const MaxOverhead = len(magic) + 4 + maxManifest + cryptoSize

type Manifest struct {
	ID          string `json:"id"`
	Version     string `json:"version"`
	ContentType string `json:"content_type"`
}

type Decoder struct {
	open func(*byte, uint32, *byte, uint32) int32
	err  error
}

func IsPackage(data []byte) bool {
	return bytes.HasPrefix(data, []byte(magic))
}

func NewDecoder() Decoder {
	path := os.Getenv("CROON_PLUGIN_UNPACKER")
	if path == "" {
		executable, err := os.Executable()
		if err != nil {
			return Decoder{err: err}
		}
		extension := map[string]string{"linux": ".so", "windows": ".dll", "darwin": ".dylib"}[runtime.GOOS]
		path = filepath.Join(filepath.Dir(executable), "croon-unpacker"+extension)
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return Decoder{err: err}
	}
	var decoder Decoder
	if err := checkCPU(); err != nil {
		decoder.err = err
		return decoder
	}
	decoder.err = loadDecoder(path, &decoder.open)
	return decoder
}

func (d Decoder) Open(data []byte, maxWasm int) (Manifest, []byte, error) {
	const headerSize = len(magic) + 4
	if len(data) < headerSize+1+cryptoSize || len(data) > maxWasm+MaxOverhead || !IsPackage(data) {
		return Manifest{}, nil, errors.New("官方插件包大小或格式无效")
	}
	headerEnd := headerSize + int(binary.BigEndian.Uint32(data[len(magic):headerSize]))
	wasmSize := len(data) - headerEnd - cryptoSize
	if headerEnd < headerSize+1 || headerEnd > headerSize+maxManifest || wasmSize < 8 || wasmSize > maxWasm {
		return Manifest{}, nil, errors.New("官方插件包清单或载荷大小无效")
	}
	if d.open == nil || d.err != nil {
		return Manifest{}, nil, fmt.Errorf("官方插件解包器不可用：%v", d.err)
	}
	var manifest Manifest
	if err := json.Unmarshal(data[headerSize:headerEnd], &manifest); err != nil {
		return Manifest{}, nil, errors.New("官方插件包清单无效")
	}
	wasm := make([]byte, wasmSize)
	switch d.open(&data[0], uint32(len(data)), &wasm[0], uint32(len(wasm))) {
	case int32(wasmSize):
		return manifest, wasm, nil
	case -2:
		return Manifest{}, nil, errors.New("官方插件解包器没有配置密钥")
	default:
		return Manifest{}, nil, errors.New("官方插件包验签或解密失败")
	}
}
