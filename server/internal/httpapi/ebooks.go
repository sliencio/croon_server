package httpapi

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"croon/server/internal/auth"
	"croon/server/internal/catalog"
)

func ebookType(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	if ext == ".pdf" || ext == ".epub" {
		return ext[1:]
	}
	return ""
}

func (s *Server) ebookDir(w http.ResponseWriter, r *http.Request) (int64, *os.Root, bool) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return 0, nil, false
	}
	p, _ := auth.FromContext(r.Context())
	work, err := s.catalog.GetWork(r.Context(), id)
	if err != nil || work.ContentType != catalog.ContentAudiobook || !s.canAccessSource(r.Context(), p, work.SourceID) {
		writeError(w, 404, "not_found", "book does not exist")
		return 0, nil, false
	}
	source, err := s.catalog.GetSource(r.Context(), work.SourceID)
	if err != nil || source.Kind != "local" {
		return id, nil, true
	}
	root, err := os.OpenRoot(source.RootPath)
	if err != nil {
		return id, nil, true
	}
	defer root.Close()
	dir, err := root.OpenRoot(work.RelPath)
	if err != nil {
		return id, nil, true
	}
	return id, dir, true
}

type ebookView struct {
	Name   string `json:"name"`
	Format string `json:"format"`
	Page   int    `json:"page"`
}

func (s *Server) listEbooks(w http.ResponseWriter, r *http.Request) {
	id, dir, ok := s.ebookDir(w, r)
	if !ok {
		return
	}
	out := []ebookView{}
	if dir != nil {
		defer dir.Close()
		folder, err := dir.Open(".")
		if err != nil {
			writeError(w, 500, "internal_error", "could not list ebooks")
			return
		}
		defer folder.Close()
		entries, err := folder.ReadDir(-1)
		if err != nil {
			writeError(w, 500, "internal_error", "could not list ebooks")
			return
		}
		p, _ := auth.FromContext(r.Context())
		rows, err := s.db.QueryContext(r.Context(), "SELECT file,page FROM ebook_progress WHERE member_id=? AND work_id=?", p.MemberID, id)
		if err != nil {
			writeError(w, 500, "internal_error", "could not load reading progress")
			return
		}
		defer rows.Close()
		pages := map[string]int{}
		for rows.Next() {
			var file string
			var page int
			if err := rows.Scan(&file, &page); err != nil {
				writeError(w, 500, "internal_error", "could not load reading progress")
				return
			}
			pages[file] = page
		}
		if rows.Err() != nil {
			writeError(w, 500, "internal_error", "could not load reading progress")
			return
		}
		for _, entry := range entries {
			if format := ebookType(entry.Name()); format != "" && entry.Type().IsRegular() {
				out = append(out, ebookView{entry.Name(), format, max(1, pages[entry.Name()])})
			}
		}
	}
	writeJSON(w, 200, map[string]any{"ebooks": out})
}

func (s *Server) openEbook(w http.ResponseWriter, r *http.Request) (int64, *os.File, os.FileInfo) {
	id, dir, ok := s.ebookDir(w, r)
	if !ok {
		return 0, nil, nil
	}
	if dir != nil {
		defer dir.Close()
		name := r.PathValue("file")
		if filepath.IsLocal(name) && filepath.Base(name) == name && ebookType(name) != "" {
			info, err := dir.Lstat(name)
			if err == nil && info.Mode().IsRegular() {
				if f, err := dir.Open(name); err == nil {
					return id, f, info
				}
			}
		}
	}
	writeError(w, 404, "not_found", "ebook does not exist")
	return 0, nil, nil
}

func (s *Server) servePDF(w http.ResponseWriter, r *http.Request) {
	if ebookType(r.PathValue("file")) != "pdf" {
		writeError(w, 404, "not_found", "PDF does not exist")
		return
	}
	_, file, info := s.openEbook(w, r)
	if file == nil {
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "private, no-store")
	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
}

func (s *Server) readEPUB(w http.ResponseWriter, r *http.Request) {
	if ebookType(r.PathValue("file")) != "epub" {
		writeError(w, 404, "not_found", "EPUB does not exist")
		return
	}
	page, err := strconv.Atoi(r.URL.Query().Get("page"))
	if err != nil || page < 1 {
		writeError(w, 400, "bad_request", "invalid chapter")
		return
	}
	_, file, info := s.openEbook(w, r)
	if file == nil {
		return
	}
	defer file.Close()
	if info.Size() > 256<<20 {
		writeError(w, 422, "invalid_epub", "EPUB exceeds 256 MiB")
		return
	}
	book, err := zip.NewReader(file, info.Size())
	if err != nil || len(book.File) > 20000 {
		writeError(w, 422, "invalid_epub", "could not open EPUB")
		return
	}
	text, total, err := epubChapter(book, page)
	if err != nil {
		writeError(w, 422, "invalid_epub", "could not read EPUB chapter")
		return
	}
	writeJSON(w, 200, map[string]any{"text": text, "total": total, "page": min(page, total)})
}

func (s *Server) saveEbookPage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Page int `json:"page"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Page < 1 || body.Page > 100000 {
		writeError(w, 400, "bad_request", "invalid page")
		return
	}
	id, file, info := s.openEbook(w, r)
	if file == nil {
		return
	}
	file.Close()
	p, _ := auth.FromContext(r.Context())
	_, err := s.db.ExecContext(r.Context(), `INSERT INTO ebook_progress(member_id,work_id,file,page) VALUES(?,?,?,?)
		ON CONFLICT(member_id,work_id,file) DO UPDATE SET page=excluded.page`, p.MemberID, id, info.Name(), body.Page)
	if err != nil {
		writeError(w, 500, "internal_error", "could not save reading progress")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func epubDecoder(book *zip.Reader, name string, limit int64) (*xml.Decoder, io.Closer, error) {
	for _, entry := range book.File {
		if entry.Name == name && entry.UncompressedSize64 <= uint64(limit) {
			r, err := entry.Open()
			if err != nil {
				return nil, nil, err
			}
			decoder := xml.NewDecoder(io.LimitReader(r, limit+1))
			return decoder, r, nil
		}
	}
	return nil, nil, os.ErrNotExist
}

func epubChapter(book *zip.Reader, page int) (string, int, error) {

	decoder, closeFile, err := epubDecoder(book, "META-INF/container.xml", 64<<10)
	if err != nil {
		return "", 0, err
	}
	// XML attribute paths need a matching element first.
	var info struct {
		Files []struct {
			Path string `xml:"full-path,attr"`
		} `xml:"rootfiles>rootfile"`
	}
	err = decoder.Decode(&info)
	closeFile.Close()
	if err != nil || len(info.Files) == 0 {
		return "", 0, errors.New("missing EPUB package")
	}
	packageFile := info.Files[0].Path
	decoder, closeFile, err = epubDecoder(book, packageFile, 2<<20)
	if err != nil {
		return "", 0, err
	}
	var opf struct {
		Items []struct {
			ID    string `xml:"id,attr"`
			Href  string `xml:"href,attr"`
			Media string `xml:"media-type,attr"`
		} `xml:"manifest>item"`
		Spine []struct {
			ID string `xml:"idref,attr"`
		} `xml:"spine>itemref"`
	}
	err = decoder.Decode(&opf)
	closeFile.Close()
	if err != nil {
		return "", 0, err
	}
	html := map[string]string{}
	for _, item := range opf.Items {
		if item.Media == "application/xhtml+xml" || item.Media == "text/html" {
			html[item.ID] = item.Href
		}
	}
	var chapters []string
	for _, item := range opf.Spine {
		if href := html[item.ID]; href != "" {
			chapters = append(chapters, href)
		}
	}
	if len(chapters) == 0 {
		return "", 0, errors.New("empty EPUB spine")
	}
	href, err := url.Parse(chapters[min(page, len(chapters))-1])
	if err != nil || href.IsAbs() || href.Host != "" || !filepath.IsLocal(filepath.FromSlash(path.Join(path.Dir(packageFile), href.Path))) {
		return "", 0, errors.New("unsafe EPUB chapter path")
	}
	decoder, closeFile, err = epubDecoder(book, path.Join(path.Dir(packageFile), href.Path), 2<<20)
	if err != nil {
		return "", 0, err
	}
	defer closeFile.Close()
	decoder.Strict = false
	decoder.AutoClose = xml.HTMLAutoClose
	decoder.Entity = xml.HTMLEntity
	var text strings.Builder
	depth := 0
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return strings.TrimSpace(text.String()), len(chapters), nil
		}
		if err != nil {
			return "", 0, err
		}
		switch node := token.(type) {
		case xml.StartElement:
			switch node.Name.Local {
			case "head", "style", "script":
				depth++
			case "br":
				if depth == 0 {
					text.WriteByte('\n')
				}
			}
		case xml.EndElement:
			switch node.Name.Local {
			case "head", "style", "script":
				depth = max(0, depth-1)
			case "p", "div", "li", "h1", "h2", "h3", "blockquote":
				if depth == 0 {
					text.WriteString("\n\n")
				}
			}
		case xml.CharData:
			if depth == 0 {
				text.Write(node)
			}
		}
	}
}
