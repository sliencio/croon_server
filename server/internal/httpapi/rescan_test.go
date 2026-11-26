package httpapi_test

import (
	"net/http"
	"testing"
)

// 重扫不能动用户数据。
// 旧实现是「删光音轨再重插」，外键会把已读标记整行删掉、
// 并把进度和书签里的 track_id 置空。这条用例锁住修复。
func TestRescanKeepsReadMarksAndProgress(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)
	seedLibrary(t, h, token)

	// 标记第 1 章已读，并把进度停在第 1 章。
	if resp := h.doJSON(t, http.MethodPut, "/works/1/read-marks/1", nil, token); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("set read mark status = %d", resp.StatusCode)
	}
	if resp := h.doJSON(t, http.MethodPut, "/works/1/position", map[string]any{
		"track_id": 1, "offset_ms": 42000, "revision": 0,
	}, token); resp.StatusCode != http.StatusOK {
		t.Fatalf("save position status = %d", resp.StatusCode)
	}

	// 重新扫描同一个源。
	if resp := h.doJSON(t, http.MethodPost, "/library/sources/1/scan", nil, token); resp.StatusCode != http.StatusOK {
		t.Fatalf("rescan status = %d", resp.StatusCode)
	}

	marks := h.doJSON(t, http.MethodGet, "/works/1/read-marks", nil, token)
	ids := decode[struct {
		TrackIDs []int64 `json:"track_ids"`
	}](t, marks).TrackIDs
	if len(ids) != 1 || ids[0] != 1 {
		t.Fatalf("read marks after rescan = %v, want [1]", ids)
	}

	pos := h.doJSON(t, http.MethodGet, "/works/1/position", nil, token)
	p := decode[struct {
		TrackID  *int64 `json:"track_id"`
		OffsetMS int64  `json:"offset_ms"`
	}](t, pos)
	if p.TrackID == nil || *p.TrackID != 1 {
		t.Fatalf("position track after rescan = %v, want 1", p.TrackID)
	}
	if p.OffsetMS != 42000 {
		t.Fatalf("position offset after rescan = %d, want 42000", p.OffsetMS)
	}
}
