package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"croon/server/internal/plugin"
)

func TestAudiobookCreditsSavedByScrape(t *testing.T) {
	for _, mode := range []string{"手动", "批量", "保留已有署名"} {
		t.Run(mode, func(t *testing.T) {
			h := newHarness(t)
			token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
			seedLibrary(t, h, token)
			id, _ := firstWork(t, h, token)
			path := "/works/" + itoa(id)
			const title = "无敌剑域 -永远、霸主"
			const summary = "【内容简介】\n剑皇，一剑破万法。\n【作者/主播简介】\n作者：青鸾峰上，作家。\n播音：永远，声音浑厚。"
			const candidateTitle = "无敌剑域（杨无敌杨叶 | 永远&霸主）"
			initial := ""
			if mode == "保留已有署名" {
				initial = "手工作者"
			}
			if resp := h.doJSON(t, "PATCH", path, map[string]string{"title": title, "author": initial}, token); resp.StatusCode != 200 {
				t.Fatal(resp.StatusCode)
			}
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{"candidates": []plugin.Candidate{{Title: candidateTitle, Summary: summary}}})
			}))
			defer provider.Close()
			source, err := h.cat.CreatePlugin(t.Context(), "books", provider.URL, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			check := func(wantAuthor, wantNarrator, wantSummary string) {
				t.Helper()
				var name, author, narrator, stored string
				if err := h.db.QueryRow("SELECT title, author, narrator, summary FROM works WHERE id=?", id).Scan(&name, &author, &narrator, &stored); err != nil {
					t.Fatal(err)
				}
				if name != title || author != wantAuthor || narrator != wantNarrator || stored != wantSummary {
					t.Fatalf("作品资料不符：%q %q %q %q", name, author, narrator, stored)
				}
				t.Logf("数据库署名：%q %q", author, narrator)
			}
			if mode == "手动" {
				result := decode[struct{ Candidates []plugin.Candidate }](t, h.doJSON(t, "POST", path+"/scrape", map[string]any{}, token))
				if len(result.Candidates) != 1 || result.Candidates[0].Author != "青鸾峰上" || result.Candidates[0].Narrator != "永远、霸主" {
					t.Fatalf("候选：%+v", result)
				}
				check("", "", "")
				// 模拟仅回传标题和简介的客户端。
				if resp := h.doJSON(t, "POST", path+"/scrape/apply", map[string]string{"title": candidateTitle, "summary": summary}, token); resp.StatusCode != 200 {
					t.Fatal(resp.StatusCode)
				}
			} else {
				resp := h.doJSON(t, "POST", "/scrape/batch", map[string]any{"content_type": "audiobook", "plugin_id": source.ID, "work_id": id}, token)
				if resp.StatusCode != 202 {
					t.Fatal(resp.StatusCode)
				}
				deadline := time.Now().Add(5 * time.Second)
				for {
					result := decode[struct {
						Batches []struct {
							Running bool
							Matched int
						}
					}](t, h.doJSON(t, "GET", "/scrape/batch", nil, token))
					if len(result.Batches) == 1 && !result.Batches[0].Running {
						if result.Batches[0].Matched != 1 {
							t.Fatalf("批量未命中：%+v", result)
						}
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("批量刮削超时")
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			if initial == "" {
				initial = "青鸾峰上"
			}
			check(initial, "永远、霸主", summary)
		})
	}
}
