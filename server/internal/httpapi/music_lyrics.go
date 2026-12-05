package httpapi

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const maxLocalLyricsSize = 1 << 20

func readLocalLyrics(trackPath string) string {
	// For STRM, look beside the pointer file on the server.
	path := strings.TrimPrefix(trackPath, strmPrefix)
	if !filepath.IsAbs(path) {
		return ""
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return ""
	}
	defer root.Close()

	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	for _, ext := range []string{".lrc", ".LRC"} {
		if lyrics := readLyricsFile(root, base+ext); lyrics != "" {
			return lyrics
		}
	}
	return ""
}

func readLyricsFile(root *os.Root, name string) string {
	info, err := root.Stat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxLocalLyricsSize {
		return ""
	}
	file, err := root.Open(name)
	if err != nil {
		return ""
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxLocalLyricsSize+1))
	if err != nil || len(data) > maxLocalLyricsSize || !utf8.Valid(data) {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff"))
}
