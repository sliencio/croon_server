package httpapi_test

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"croon/server/internal/catalog"
)

func TestLocalBookFeatures(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	admin := h.seedAdmin(t, "library-admin", "test password")
	token := h.tokenFor(t, admin)
	other := h.tokenFor(t, h.seed(t, "other-reader", "test password", false))
	root := t.TempDir()
	for _, name := range []string{"first", "next", "later"} {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for file, body := range map[string]string{
			"1.mp3": "fixture", "reader.txt": "Local Narrator\n", "desc.txt": "Local description",
			"info.opf": "<package><metadata><creator>Local Author</creator></metadata></package>",
		} {
			if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	epub := filepath.Join(root, "first", "附书 #1.epub")
	writeTestEpub(t, epub)
	response := h.doJSON(t, "POST", "/library/sources", map[string]any{"title": "Books", "kind": "local", "root_path": root}, token)
	if response.StatusCode != 201 {
		t.Fatalf("create source = %d", response.StatusCode)
	}
	source := decode[struct {
		ID int64 `json:"id"`
	}](t, response)
	if _, err := h.scan.ScanSource(ctx, source.ID); err != nil {
		t.Fatal(err)
	}
	works, _, err := h.cat.ListWorks(ctx, "", 20, 0)
	if err != nil || len(works) != 3 {
		t.Fatalf("works = %v, %v", works, err)
	}
	byTitle := map[string]catalog.Work{}
	for _, work := range works {
		byTitle[work.Title] = work
	}
	first, next, later := byTitle["first"], byTitle["next"], byTitle["later"]
	if first.Narrator != "Local Narrator" || first.Summary != "Local description" || first.Author != "Local Author" {
		t.Fatalf("local metadata not imported: %+v", first)
	}
	workPath := fmt.Sprintf("/works/%d", first.ID)
	edited := h.doJSON(t, "PATCH", workPath, map[string]any{"narrator": "Manually edited", "summary": ""}, token)
	if edited.StatusCode != 200 {
		t.Fatalf("edit work = %d", edited.StatusCode)
	}
	if _, err = h.scan.ScanSource(ctx, source.ID); err != nil {
		t.Fatal(err)
	}
	first, err = h.cat.GetWork(ctx, first.ID)
	if err != nil || first.Narrator != "Manually edited" || first.Summary != "" {
		t.Fatalf("manual metadata lost: %+v, %v", first, err)
	}

	if _, err = h.db.Exec("INSERT INTO collections(id,title) VALUES (700,'Test series')"); err != nil {
		t.Fatal(err)
	}
	if _, err = h.db.Exec("UPDATE works SET collection_id=700 WHERE source_id=?", source.ID); err != nil {
		t.Fatal(err)
	}
	for _, numbered := range []struct {
		id    int64
		order float64
	}{{first.ID, 1}, {next.ID, 2.5}, {later.ID, 10}} {
		resp := h.doJSON(t, "PUT", fmt.Sprintf("/works/%d/series-order", numbered.id), map[string]any{"series_order": numbered.order}, token)
		if resp.StatusCode != 204 {
			t.Fatalf("order status = %d", resp.StatusCode)
		}
	}
	tracks, err := h.cat.ListTracks(ctx, first.ID)
	if err != nil || len(tracks) != 1 {
		t.Fatalf("tracks=%v %v", tracks, err)
	}
	resp := h.doJSON(t, "PUT", workPath+"/position", map[string]any{"track_id": tracks[0].ID, "offset_ms": 100, "finished": true}, token)
	if resp.StatusCode != 200 {
		t.Fatalf("save position = %d", resp.StatusCode)
	}
	resp = h.doJSON(t, "GET", "/collections/continue", nil, token)
	var suggestions struct {
		Works []struct {
			ID int64 `json:"id"`
		} `json:"works"`
	}
	suggestions = decode[struct {
		Works []struct {
			ID int64 `json:"id"`
		} `json:"works"`
	}](t, resp)
	if len(suggestions.Works) != 1 || suggestions.Works[0].ID != next.ID {
		t.Fatalf("suggestions = %+v", suggestions)
	}
	resp = h.doJSON(t, "GET", "/collections/continue", nil, other)
	separate := decode[map[string][]any](t, resp)
	if len(separate["works"]) != 0 {
		t.Fatalf("other member received suggestions: %v", separate)
	}

	files := decode[map[string][]struct {
		Name string `json:"name"`
		Page int    `json:"page"`
	}](t, h.doJSON(t, "GET", workPath+"/ebooks", nil, token))
	if len(files["ebooks"]) != 1 || files["ebooks"][0].Name != filepath.Base(epub) {
		t.Fatalf("ebooks = %+v", files)
	}
	reader := workPath + "/ebooks/%E9%99%84%E4%B9%A6%20%231.epub"
	chapter := decode[map[string]any](t, h.doJSON(t, "GET", reader+"/chapter?page=2", nil, token))
	if chapter["text"] != "Second chapter" || chapter["total"] != float64(2) {
		t.Fatalf("EPUB chapter = %v", chapter)
	}
	resp = h.doJSON(t, "PUT", reader+"/progress", map[string]any{"page": 2}, token)
	if resp.StatusCode != 204 {
		t.Fatalf("save ebook progress = %d", resp.StatusCode)
	}
	for _, member := range []struct {
		token string
		page  int
	}{{token, 2}, {other, 1}} {
		files = decode[map[string][]struct {
			Name string `json:"name"`
			Page int    `json:"page"`
		}](t, h.doJSON(t, "GET", workPath+"/ebooks", nil, member.token))
		if files["ebooks"][0].Page != member.page {
			t.Fatalf("ebook progress = %v, want %d", files, member.page)
		}
	}
}

func writeTestEpub(t *testing.T, name string) {
	t.Helper()
	file, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	archive := zip.NewWriter(file)
	for name, data := range map[string]string{
		"META-INF/container.xml": `<container><rootfiles><rootfile full-path="OEBPS/package.opf"/></rootfiles></container>`,
		"OEBPS/package.opf":      `<package><manifest><item id="a" href="a.xhtml" media-type="application/xhtml+xml"/><item id="b" href="b.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="a"/><itemref idref="b"/></spine></package>`,
		"OEBPS/a.xhtml":          `<html><body><p>First chapter</p></body></html>`,
		"OEBPS/b.xhtml":          `<html><head><title>Ignore title</title></head><body><script>ignore()</script><p>Second chapter</p></body></html>`,
	} {
		w, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, data); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestEmbeddedM4BChapters(t *testing.T) {
	ffmpeg, e1 := exec.LookPath("ffmpeg")
	_, e2 := exec.LookPath("ffprobe")
	if e1 != nil || e2 != nil {
		t.Skip("requires FFmpeg")
	}
	h := newHarness(t)
	admin := h.seedAdmin(t, "chapter-admin", "test password")
	token := h.tokenFor(t, admin)
	root := t.TempDir()
	metadata := filepath.Join(t.TempDir(), "chapters.txt")
	if err := os.WriteFile(metadata, []byte(";FFMETADATA1\nauthor=Embedded Author\n[CHAPTER]\nTIMEBASE=1/1000\nSTART=0\nEND=750\ntitle=First\n[CHAPTER]\nTIMEBASE=1/1000\nSTART=750\nEND=2000\ntitle=Second\n"), 0600); err != nil {
		t.Fatal(err)
	}
	audio := filepath.Join(root, "book.m4b")
	cmd := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "anullsrc", "-i", metadata, "-map_metadata", "1", "-map_chapters", "1", "-t", "2", "-c:a", "aac", "-f", "mp4", audio)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create M4B: %v: %s", err, out)
	}
	ctx := context.Background()
	source, err := h.cat.CreateSource(ctx, catalog.SourceSpec{Title: "Book", Kind: "local", RootPath: root})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.scan.ScanSource(ctx, source.ID); err != nil {
		t.Fatal(err)
	}
	works, _, err := h.cat.ListWorks(ctx, "", 10, 0)
	if err != nil || len(works) != 1 {
		t.Fatalf("works=%v %v", works, err)
	}
	tracks, err := h.cat.ListTracks(ctx, works[0].ID)
	if err != nil || len(tracks) != 1 {
		t.Fatalf("tracks=%v %v", tracks, err)
	}
	resp := h.doJSON(t, "GET", fmt.Sprintf("/tracks/%d/chapters", tracks[0].ID), nil, token)
	if resp.StatusCode != 200 {
		t.Fatalf("chapters status=%d", resp.StatusCode)
	}
	result := decode[struct {
		Chapters []struct {
			Title string `json:"title"`
			Start int    `json:"start_ms"`
		} `json:"chapters"`
	}](t, resp)
	if len(result.Chapters) != 2 || result.Chapters[1].Title != "Second" || result.Chapters[1].Start != 750 {
		t.Fatalf("chapters=%+v", result.Chapters)
	}
}
