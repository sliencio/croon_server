package httpapi

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"croon/server/internal/auth"
	"croon/server/internal/catalog"
)

const maxCoverBytes = 8 << 20 // 8 MiB

// 封面是内容寻址的：图片字节一变，指纹就变；指纹不变，客户端可以一直用本地缓存。
const coverCacheImmutable = "public, max-age=31536000, immutable"
const coverCacheShort = "public, max-age=60"

func coverHash(data []byte) string {
	sum := md5.Sum(data)
	return hex.EncodeToString(sum[:])
}

var coverExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".gif": true,
}

// uploadCover 接收 multipart 里的 "file" 字段，存到数据目录的 covers/ 下。
func (s *Server) uploadCover(w http.ResponseWriter, r *http.Request) {
	workID, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	work, err := s.catalog.GetWork(r.Context(), workID)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "work does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load work")
		return
	}

	r.Body = http.MaxBytesReader(baseResponseWriter(w), r.Body, maxCoverBytes)
	if err := r.ParseMultipartForm(maxCoverBytes); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "expected multipart/form-data with a file field")
		return
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "missing file field")
		return
	}
	defer file.Close()

	ext := strings.ToLower(filepath.Ext(header.Filename))
	if !coverExts[ext] {
		writeError(w, http.StatusBadRequest, "unsupported_image", "only jpg/png/webp/gif are accepted")
		return
	}

	dir := filepath.Join(s.dataDir, "covers")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not prepare cover directory")
		return
	}

	name := fmt.Sprintf("%d%s", workID, ext)
	dest := filepath.Join(dir, name)

	data, err := io.ReadAll(file)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not write cover")
		return
	}
	if err := os.WriteFile(dest, data, 0o644); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not write cover")
		return
	}

	rel := "covers/" + name
	hash := coverHash(data)
	// 用户自己换的封面要锁住，一键刮削不能把它替换掉。
	locked := work.MetadataLocked | catalog.LockCover
	work, err = s.catalog.UpdateWork(r.Context(), workID, catalog.WorkPatch{
		CoverPath: &rel, CoverHash: &hash, MetadataLocked: &locked,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not save cover path")
		return
	}
	if err := s.catalog.RecordWorkUpsert(r.Context(), work, hash); err != nil {
		s.logger.Warn("记录封面变更失败", "category", "library", "work_id", workID, "error", err.Error())
	}
	writeJSON(w, http.StatusOK, s.viewWork(work))
}

func (s *Server) serveCover(w http.ResponseWriter, r *http.Request) {
	workID, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	p, _ := auth.FromContext(r.Context())
	if !s.canAccessWork(r.Context(), p, workID) {
		writeError(w, http.StatusNotFound, "not_found", "cover does not exist")
		return
	}
	work, err := s.catalog.GetWork(r.Context(), workID)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "cover does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load work")
		return
	}

	if work.CoverPath == nil {
		writeError(w, http.StatusNotFound, "not_found", "cover does not exist")
		return
	}

	s.serveStoredCover(w, r, *work.CoverPath, work.CoverHash)
}

// serveStoredCover 送出 covers/ 下的图片，并按内容指纹给出缓存策略。
//
// URL 带 ?v=<指纹> 且与当前图片一致时，回 immutable，客户端不必再问；
// 否则给短缓存加 ETag，客户端下次用 If-None-Match 换 304，仍然省流量。
func (s *Server) serveStoredCover(w http.ResponseWriter, r *http.Request, path, hash string) {
	full := filepath.Join(s.dataDir, filepath.Clean(path))
	if !strings.HasPrefix(full, filepath.Join(s.dataDir, "covers")+string(os.PathSeparator)) {
		writeError(w, http.StatusNotFound, "not_found", "cover does not exist")
		return
	}

	if hash == "" {
		w.Header().Set("Cache-Control", coverCacheShort)
		http.ServeFile(w, r, full)
		return
	}

	etag := `"` + hash + `"`
	w.Header().Set("ETag", etag)
	if r.URL.Query().Get("v") == hash {
		w.Header().Set("Cache-Control", coverCacheImmutable)
	} else {
		w.Header().Set("Cache-Control", coverCacheShort)
	}
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	http.ServeFile(w, r, full)
}

func etagMatches(header, etag string) bool {
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		part = strings.TrimPrefix(part, "W/")
		if part == etag || part == "*" {
			return true
		}
	}
	return false
}
