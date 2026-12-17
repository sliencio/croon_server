package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"croon/server/internal/catalog"
	"croon/server/internal/plugin"
	"croon/server/internal/store"
)

// 单本试刮必须和正式刮削给出同样的候选、评分和最终选择。
func TestScrapeTestWorkReturnsProductionCandidates(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := Server{db: db, catalog: catalog.NewRepo(db), logger: slog.Default(), plugins: plugin.NewClient()}
	t.Cleanup(func() { s.plugins.Close(ctx) })

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q plugin.Query
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Errorf("查询条件解析失败：%v", err)
		}
		if q.Title != "三体" || q.Narrator != "王明军" {
			t.Errorf("查询条件错误：%+v", q)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"candidates": []plugin.Candidate{
			{Title: "三体", Narrator: "王明军", Author: "刘慈欣", Summary: "简介", CoverURL: "https://example.org/a.jpg"},
			{Title: "三体", Narrator: "李四"},
		}})
	}))
	defer upstream.Close()
	p, err := s.catalog.CreatePlugin(ctx, "测试平台", upstream.URL, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE plugins SET content_type = ? WHERE id = ?`, catalog.ContentAudiobook, p.ID); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/scrape/test",
		strings.NewReader(`{"title":"三体 - 刘慈欣 - 王明军"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.scrapeTestWork(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 %d：%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Title      string             `json:"title"`
		Narrator   string             `json:"narrator"`
		Outcome    string             `json:"outcome"`
		Reason     string             `json:"reason"`
		Candidates []plugin.Candidate `json:"candidates"`
		Best       plugin.Candidate   `json:"best"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Title != "三体" || body.Narrator != "王明军" {
		t.Fatalf("名称解析错误：%+v", body)
	}
	if body.Outcome != "matched" || body.Best.Narrator != "王明军" {
		t.Fatalf("选择结果错误：%+v", body)
	}
	// 演播对不上的同名候选会被正式匹配逻辑过滤掉，只留下核实过的一条。
	if len(body.Candidates) != 1 || body.Candidates[0].MatchScore == 0 {
		t.Fatalf("候选或评分缺失：%+v", body.Candidates)
	}
}
