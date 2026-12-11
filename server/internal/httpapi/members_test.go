package httpapi_test

import (
	"net/http"
	"testing"
)

func TestAdminCanRenameMemberHandle(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "admin-secret")
	member := h.seed(t, "reader", "reader-secret", false)
	token := h.tokenFor(t, admin)

	resp := h.doJSON(t, http.MethodPatch, "/members/"+itoa(member.ID), map[string]any{
		"handle": "reader2",
	}, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("rename status = %d, want 200", resp.StatusCode)
	}
	body := decode[struct {
		Handle string `json:"handle"`
	}](t, resp)
	if body.Handle != "reader2" {
		t.Fatalf("handle = %q, want reader2", body.Handle)
	}

	// 旧用户名不能再登录，新用户名可以。
	old := h.doJSON(t, http.MethodPost, "/session", map[string]string{
		"handle": "reader", "secret": "reader-secret",
	}, "")
	if old.StatusCode != http.StatusUnauthorized {
		t.Fatalf("old handle login status = %d, want 401", old.StatusCode)
	}
	fresh := h.doJSON(t, http.MethodPost, "/session", map[string]string{
		"handle": "reader2", "secret": "reader-secret",
	}, "")
	if fresh.StatusCode != http.StatusOK {
		t.Fatalf("new handle login status = %d, want 200", fresh.StatusCode)
	}
}

func TestMemberCannotRenameOwnHandle(t *testing.T) {
	h := newHarness(t)
	member := h.seed(t, "reader", "reader-secret", false)
	token := h.tokenFor(t, member)

	resp := h.doJSON(t, http.MethodPatch, "/members/"+itoa(member.ID), map[string]any{
		"handle": "reader2",
	}, token)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", resp.StatusCode)
	}
}

func TestRenameRejectsTakenAndShortHandles(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "admin-secret")
	member := h.seed(t, "reader", "reader-secret", false)
	token := h.tokenFor(t, admin)

	taken := h.doJSON(t, http.MethodPatch, "/members/"+itoa(member.ID), map[string]any{
		"handle": "admin",
	}, token)
	if taken.StatusCode != http.StatusConflict {
		t.Fatalf("taken handle status = %d, want 409", taken.StatusCode)
	}

	short := h.doJSON(t, http.MethodPatch, "/members/"+itoa(member.ID), map[string]any{
		"handle": "ab",
	}, token)
	if short.StatusCode != http.StatusBadRequest {
		t.Fatalf("short handle status = %d, want 400", short.StatusCode)
	}

	// 失败的改名不能把原用户名改掉。
	login := h.doJSON(t, http.MethodPost, "/session", map[string]string{
		"handle": "reader", "secret": "reader-secret",
	}, "")
	if login.StatusCode != http.StatusOK {
		t.Fatalf("original handle login status = %d, want 200", login.StatusCode)
	}
}

func TestAdminDeletesMember(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "admin-secret")
	member := h.seed(t, "reader", "reader-secret", false)
	token := h.tokenFor(t, admin)

	resp := h.doJSON(t, http.MethodDelete, "/members/"+itoa(member.ID), nil, token)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204", resp.StatusCode)
	}

	list := h.doJSON(t, http.MethodGet, "/members", nil, token)
	body := decode[struct {
		Members []struct {
			ID int64 `json:"id"`
		} `json:"members"`
	}](t, list)
	for _, m := range body.Members {
		if m.ID == member.ID {
			t.Fatalf("deleted member %d still listed", member.ID)
		}
	}

	login := h.doJSON(t, http.MethodPost, "/session", map[string]string{
		"handle": "reader", "secret": "reader-secret",
	}, "")
	if login.StatusCode != http.StatusUnauthorized {
		t.Fatalf("deleted member login status = %d, want 401", login.StatusCode)
	}
}

func TestCannotDeleteSelf(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "admin-secret")
	token := h.tokenFor(t, admin)

	resp := h.doJSON(t, http.MethodDelete, "/members/"+itoa(admin.ID), nil, token)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("self delete status = %d, want 409", resp.StatusCode)
	}
}

func TestCanDeleteAnotherAdmin(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "admin-secret")
	other := h.seedAdmin(t, "admin2", "admin2-secret")
	token := h.tokenFor(t, admin)

	resp := h.doJSON(t, http.MethodDelete, "/members/"+itoa(other.ID), nil, token)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete other admin status = %d, want 204", resp.StatusCode)
	}

	// 剩下至少一个管理员，后台仍然进得去。
	login := h.doJSON(t, http.MethodPost, "/session", map[string]string{
		"handle": "admin", "secret": "admin-secret",
	}, "")
	if login.StatusCode != http.StatusOK {
		t.Fatalf("remaining admin login status = %d, want 200", login.StatusCode)
	}
}
