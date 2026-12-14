package httpapi_test

import (
	"net/http"
	"testing"
)

func TestFavoritesLifecycle(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)
	seedLibrary(t, h, token)

	put := h.doJSON(t, http.MethodPut, "/favorites/1", nil, token)
	if put.StatusCode != http.StatusNoContent {
		t.Fatalf("add favorite status = %d, want 204", put.StatusCode)
	}

	list := h.doJSON(t, http.MethodGet, "/favorites", nil, token)
	body := decode[struct {
		Works []struct {
			Title string `json:"title"`
		} `json:"works"`
		Total int `json:"total"`
	}](t, list)
	if body.Total != 1 || body.Works[0].Title != "三体" {
		t.Fatalf("favorites = %+v, want 三体", body)
	}

	// 重复收藏应当幂等，不报错也不重复。
	again := h.doJSON(t, http.MethodPut, "/favorites/1", nil, token)
	if again.StatusCode != http.StatusNoContent {
		t.Fatalf("repeat favorite status = %d, want 204", again.StatusCode)
	}

	del := h.doJSON(t, http.MethodDelete, "/favorites/1", nil, token)
	if del.StatusCode != http.StatusNoContent {
		t.Fatalf("remove favorite status = %d, want 204", del.StatusCode)
	}
}

func TestFavoriteUnknownWork(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)

	resp := h.doJSON(t, http.MethodPut, "/favorites/999", nil, token)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
}

func TestRecentReflectsProgress(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)
	seedLibrary(t, h, token)

	empty := h.doJSON(t, http.MethodGet, "/recent", nil, token)
	if got := decode[struct {
		Total int `json:"total"`
	}](t, empty).Total; got != 0 {
		t.Fatalf("recent before listening = %d, want 0", got)
	}

	h.doJSON(t, http.MethodPut, "/works/1/position", map[string]any{
		"track_id": 1, "offset_ms": 2500, "revision": 0,
	}, token)

	after := h.doJSON(t, http.MethodGet, "/recent", nil, token)
	body := decode[struct {
		Items []struct {
			ChapterOrdinal int `json:"chapter_ordinal"`
			Work           struct {
				Title string `json:"title"`
			} `json:"work"`
			Position struct {
				OffsetMS int64 `json:"offset_ms"`
			} `json:"position"`
		} `json:"items"`
		Total int `json:"total"`
	}](t, after)

	if body.Total != 1 {
		t.Fatalf("recent total = %d, want 1", body.Total)
	}
	if body.Items[0].Work.Title != "三体" || body.Items[0].Position.OffsetMS != 2500 || body.Items[0].ChapterOrdinal != 1 {
		t.Fatalf("recent item = %+v", body.Items[0])
	}

	clear := h.doJSON(t, http.MethodDelete, "/recent", nil, token)
	if clear.StatusCode != http.StatusNoContent {
		t.Fatalf("clear recent status = %d", clear.StatusCode)
	}
}

func TestShelfSortsBeforePaginationAndIncludesProgress(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)
	seedLibrary(t, h, token)
	seedLibrary(t, h, token)
	saved := h.doJSON(t, http.MethodPut, "/works/1/position", map[string]any{
		"track_id": 2, "offset_ms": 2500, "revision": 0,
	}, token)
	if saved.StatusCode != http.StatusOK {
		t.Fatalf("save position: %d", saved.StatusCode)
	}
	type page struct {
		Works []struct {
			ID            int64 `json:"id"`
			ShelfProgress *struct {
				Ordinal  int   `json:"chapter_ordinal"`
				OffsetMS int64 `json:"offset_ms"`
			} `json:"shelf_progress"`
		} `json:"works"`
		Sort  string `json:"sort"`
		Total int    `json:"total"`
	}
	first := decode[page](t, h.doJSON(t, http.MethodGet, "/works?content_type=audiobook&sort=recent&limit=1", nil, token))
	if first.Sort != "recent" || first.Total != 2 || len(first.Works) != 1 || first.Works[0].ID != 1 {
		t.Fatalf("first shelf page: %+v", first)
	}
	if progress := first.Works[0].ShelfProgress; progress == nil || progress.Ordinal != 2 || progress.OffsetMS != 2500 {
		t.Fatalf("shelf progress: %+v", progress)
	}
	second := decode[page](t, h.doJSON(t, http.MethodGet, "/works?content_type=audiobook&sort=recent&limit=1&offset=1", nil, token))
	if len(second.Works) != 1 || second.Works[0].ID != 2 || second.Works[0].ShelfProgress != nil {
		t.Fatalf("second shelf page: %+v", second)
	}
}

func TestShelfMarksBooksReadOnlyAfterAllChaptersAreMarked(t *testing.T) {
	h := newHarness(t)
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	other := h.tokenFor(t, h.seedAdmin(t, "other", "pw"))
	seedLibrary(t, h, token)
	readComplete := func(session string) bool {
		t.Helper()
		result := decode[struct {
			Works []struct {
				ShelfProgress *struct {
					ReadComplete bool `json:"read_complete"`
					Finished     bool `json:"finished"`
				} `json:"shelf_progress"`
			} `json:"works"`
		}](t, h.doJSON(t, http.MethodGet, "/works?content_type=audiobook&sort=recent", nil, session))
		if len(result.Works) != 1 {
			t.Fatalf("shelf works: %+v", result.Works)
		}
		progress := result.Works[0].ShelfProgress
		if progress != nil && progress.Finished {
			t.Fatal("manual read marks altered playback completion")
		}
		return progress != nil && progress.ReadComplete
	}
	mark := func(method, chapter string) {
		t.Helper()
		resp := h.doJSON(t, method, "/works/1/read-marks/"+chapter, nil, token)
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("read mark: %d", resp.StatusCode)
		}
	}
	mark(http.MethodPut, "1")
	if readComplete(token) {
		t.Fatal("book marked read with an unread chapter")
	}
	mark(http.MethodPut, "2")
	if !readComplete(token) || readComplete(other) {
		t.Fatal("completed read state was missing or shared across accounts")
	}
	mark(http.MethodDelete, "1")
	if readComplete(token) {
		t.Fatal("book stayed marked read after removing a chapter mark")
	}
}

func TestBookmarksLifecycle(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)
	seedLibrary(t, h, token)

	create := h.doJSON(t, http.MethodPost, "/works/1/bookmarks", map[string]any{
		"track_id": 1, "offset_ms": 1200, "note": "精彩处",
	}, token)
	if create.StatusCode != http.StatusCreated {
		t.Fatalf("create bookmark status = %d", create.StatusCode)
	}
	b := decode[struct {
		ID   int64  `json:"id"`
		Note string `json:"note"`
	}](t, create)

	list := h.doJSON(t, http.MethodGet, "/works/1/bookmarks", nil, token)
	if got := decode[struct {
		Bookmarks []any `json:"bookmarks"`
	}](t, list).Bookmarks; len(got) != 1 {
		t.Fatalf("bookmarks = %d, want 1", len(got))
	}

	del := h.doJSON(t, http.MethodDelete, "/bookmarks/"+itoa(b.ID), nil, token)
	if del.StatusCode != http.StatusNoContent {
		t.Fatalf("delete bookmark status = %d", del.StatusCode)
	}

	// 别人的书签删不掉：再删一次应当 404。
	again := h.doJSON(t, http.MethodDelete, "/bookmarks/"+itoa(b.ID), nil, token)
	if again.StatusCode != http.StatusNotFound {
		t.Fatalf("second delete status = %d, want 404", again.StatusCode)
	}
}

// 书签页只应列出加过书签的作品，未加书签时不能把整个书库当成书签。
func TestWorksBookmarkedFilter(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)
	seedLibrary(t, h, token)

	bookmarked := func() int {
		t.Helper()
		resp := h.doJSON(t, http.MethodGet, "/works?content_type=audiobook&bookmarked=1", nil, token)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("bookmarked works status = %d", resp.StatusCode)
		}
		return int(decode[struct {
			Total int `json:"total"`
		}](t, resp).Total)
	}

	if got := bookmarked(); got != 0 {
		t.Fatalf("bookmarked works before adding = %d, want 0", got)
	}

	create := h.doJSON(t, http.MethodPost, "/works/1/bookmarks", map[string]any{
		"track_id": 1, "offset_ms": 0, "note": "",
	}, token)
	if create.StatusCode != http.StatusCreated {
		t.Fatalf("create bookmark status = %d", create.StatusCode)
	}
	if got := bookmarked(); got != 1 {
		t.Fatalf("bookmarked works after adding = %d, want 1", got)
	}
}

// 书签备注可以编辑，位置保持不变；不存在的书签返回 404。
func TestBookmarkNoteUpdate(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)
	seedLibrary(t, h, token)

	create := h.doJSON(t, http.MethodPost, "/works/1/bookmarks", map[string]any{
		"track_id": 1, "offset_ms": 500, "note": "旧备注",
	}, token)
	if create.StatusCode != http.StatusCreated {
		t.Fatalf("create bookmark status = %d", create.StatusCode)
	}
	b := decode[struct {
		ID int64 `json:"id"`
	}](t, create)

	patch := h.doJSON(t, http.MethodPatch, "/bookmarks/"+itoa(b.ID), map[string]any{
		"note": "新备注",
	}, token)
	if patch.StatusCode != http.StatusNoContent {
		t.Fatalf("update bookmark status = %d, want 204", patch.StatusCode)
	}

	list := h.doJSON(t, http.MethodGet, "/works/1/bookmarks", nil, token)
	got := decode[struct {
		Bookmarks []struct {
			Note     string `json:"note"`
			OffsetMS int64  `json:"offset_ms"`
		} `json:"bookmarks"`
	}](t, list).Bookmarks
	if len(got) != 1 || got[0].Note != "新备注" || got[0].OffsetMS != 500 {
		t.Fatalf("bookmarks = %+v, want note 新备注 at 500ms", got)
	}

	missing := h.doJSON(t, http.MethodPatch, "/bookmarks/999999", map[string]any{
		"note": "x",
	}, token)
	if missing.StatusCode != http.StatusNotFound {
		t.Fatalf("update missing bookmark status = %d, want 404", missing.StatusCode)
	}
}

func TestLabelsAttachAndSearch(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)
	seedLibrary(t, h, token)

	label := h.doJSON(t, http.MethodPost, "/labels", map[string]string{"name": "科幻"}, token)
	if label.StatusCode != http.StatusCreated {
		t.Fatalf("create label status = %d", label.StatusCode)
	}

	set := h.doJSON(t, http.MethodPut, "/works/1/labels", map[string]any{"label_ids": []int64{1}}, token)
	if set.StatusCode != http.StatusNoContent {
		t.Fatalf("set labels status = %d", set.StatusCode)
	}

	onWork := h.doJSON(t, http.MethodGet, "/works/1/labels", nil, token)
	names := decode[struct {
		Labels []struct {
			Name string `json:"name"`
		} `json:"labels"`
	}](t, onWork).Labels
	if len(names) != 1 || names[0].Name != "科幻" {
		t.Fatalf("work labels = %+v", names)
	}

	// 搜索应当能命中标签名。
	search := h.doJSON(t, http.MethodGet, "/works?q=%E7%A7%91%E5%B9%BB", nil, token)
	if got := decode[struct {
		Total int `json:"total"`
	}](t, search).Total; got != 1 {
		t.Fatalf("search by label total = %d, want 1", got)
	}
}

func TestCollectionsCRUD(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)

	create := h.doJSON(t, http.MethodPost, "/collections", map[string]string{"title": "地球往事"}, token)
	if create.StatusCode != http.StatusCreated {
		t.Fatalf("create collection status = %d", create.StatusCode)
	}
	c := decode[struct {
		ID int64 `json:"id"`
	}](t, create)

	patch := h.doJSON(t, http.MethodPatch, "/collections/"+itoa(c.ID), map[string]string{"title": "三体三部曲"}, token)
	if patch.StatusCode != http.StatusNoContent {
		t.Fatalf("patch collection status = %d", patch.StatusCode)
	}

	list := h.doJSON(t, http.MethodGet, "/collections", nil, token)
	body := decode[struct {
		Collections []struct {
			Title string `json:"title"`
		} `json:"collections"`
	}](t, list)
	if len(body.Collections) != 1 || body.Collections[0].Title != "三体三部曲" {
		t.Fatalf("collections = %+v", body.Collections)
	}

	del := h.doJSON(t, http.MethodDelete, "/collections/"+itoa(c.ID), nil, token)
	if del.StatusCode != http.StatusNoContent {
		t.Fatalf("delete collection status = %d", del.StatusCode)
	}
}

func TestMembersAdminOnly(t *testing.T) {
	h := newHarness(t)
	h.seedAdmin(t, "admin", "pw")
	user := h.seed(t, "reader", "pw123456", false)
	userToken := h.tokenFor(t, user)

	// 普通用户不能列用户表。
	resp := h.doJSON(t, http.MethodGet, "/members", nil, userToken)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("non-admin list members status = %d, want 403", resp.StatusCode)
	}

	admin := h.seedAdmin(t, "root", "pw123456")
	adminToken := h.tokenFor(t, admin)

	create := h.doJSON(t, http.MethodPost, "/members", map[string]any{
		"handle": "newbie", "secret": "secret123",
	}, adminToken)
	if create.StatusCode != http.StatusCreated {
		t.Fatalf("admin create member status = %d", create.StatusCode)
	}

	dup := h.doJSON(t, http.MethodPost, "/members", map[string]any{
		"handle": "newbie", "secret": "secret123",
	}, adminToken)
	if dup.StatusCode != http.StatusConflict {
		t.Fatalf("duplicate handle status = %d, want 409", dup.StatusCode)
	}
}

func TestLastAdminCannotBeDemoted(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw123456")
	token := h.tokenFor(t, admin)

	resp := h.doJSON(t, http.MethodPatch, "/members/"+itoa(admin.ID), map[string]any{
		"admin": false,
	}, token)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("demote last admin status = %d, want 409", resp.StatusCode)
	}
}

func TestPatchWorkMetadata(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)
	seedLibrary(t, h, token)

	resp := h.doJSON(t, http.MethodPatch, "/works/1", map[string]any{
		"author":   "刘慈欣",
		"narrator": "播讲人",
		"summary":  "地球往事第一部",
	}, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch work status = %d", resp.StatusCode)
	}
	w := decode[struct {
		Author   string `json:"author"`
		Narrator string `json:"narrator"`
	}](t, resp)
	if w.Author != "刘慈欣" || w.Narrator != "播讲人" {
		t.Fatalf("work = %+v", w)
	}

	// 普通用户不能改元数据。
	user := h.seed(t, "reader", "pw123456", false)
	userToken := h.tokenFor(t, user)
	forbidden := h.doJSON(t, http.MethodPatch, "/works/1", map[string]any{"author": "x"}, userToken)
	if forbidden.StatusCode != http.StatusForbidden {
		t.Fatalf("non-admin patch status = %d, want 403", forbidden.StatusCode)
	}
}

func TestStatsAndWebUI(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)
	seedLibrary(t, h, token)

	stats := h.doJSON(t, http.MethodGet, "/stats", nil, token)
	s := decode[struct {
		Works  int `json:"works"`
		Tracks int `json:"tracks"`
	}](t, stats)
	if s.Works != 1 || s.Tracks != 2 {
		t.Fatalf("stats = %+v, want 1 work / 2 tracks", s)
	}

	page, err := http.Get(h.server.URL + "/")
	if err != nil {
		t.Fatalf("get index: %v", err)
	}
	defer page.Body.Close()
	if page.StatusCode != http.StatusOK {
		t.Fatalf("index status = %d, want 200", page.StatusCode)
	}
	if ct := page.Header.Get("Content-Type"); ct == "" {
		t.Fatal("index has no content type")
	}
}

func TestSignupCanBeDisabled(t *testing.T) {
	// 默认 harness 打开了注册；这里单独验证关闭时的行为。
	h := newHarnessWith(t, false)

	resp := h.doJSON(t, http.MethodPost, "/signup", map[string]any{
		"handle": "someone", "secret": "secret123",
	}, "")
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("signup when disabled = %d, want 403", resp.StatusCode)
	}
}

func TestSignupWhenEnabled(t *testing.T) {
	h := newHarnessWith(t, true)

	resp := h.doJSON(t, http.MethodPost, "/signup", map[string]any{
		"handle": "someone", "secret": "secret123",
	}, "")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("signup status = %d, want 201", resp.StatusCode)
	}
	body := decode[struct {
		Token string `json:"token"`
	}](t, resp)
	if body.Token == "" {
		t.Fatal("signup did not return a token")
	}
}
