package httpapi_test

import (
	"net/http"
	"testing"

	"croon/server/internal/catalog"
)

type changePage struct {
	Changes []catalog.Change `json:"changes"`
	NextSeq int64            `json:"next_seq"`
	Reset   bool             `json:"reset"`
}

// 客户端靠 /changes 做增量同步，删除必须留痕，否则本地缓存没法失效。
func TestLibraryChangesRecordDeletes(t *testing.T) {
	h := newHarness(t)
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	seedLibrary(t, h, token)
	id, _ := firstWork(t, h, token)

	page := decode[changePage](t, h.doJSON(t, http.MethodGet, "/changes?since=0", nil, token))
	if page.NextSeq <= 0 {
		t.Fatalf("next seq = %d", page.NextSeq)
	}
	created := false
	for _, change := range page.Changes {
		if change.Entity == "work" && change.EntityID == id && change.Kind == catalog.ChangeUpsert {
			created = true
		}
	}
	if !created {
		t.Fatalf("new work was not logged: %+v", page.Changes)
	}

	resp := h.doJSON(t, http.MethodDelete, "/works/"+itoa(id), nil, token)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete work = %d", resp.StatusCode)
	}

	page = decode[changePage](t, h.doJSON(t, http.MethodGet,
		"/changes?since="+itoa(page.NextSeq), nil, token))
	deleted := false
	for _, change := range page.Changes {
		if change.Entity == "work" && change.EntityID == id && change.Kind == catalog.ChangeDelete {
			deleted = true
		}
	}
	if !deleted {
		t.Fatalf("delete was not logged: %+v", page.Changes)
	}
}
