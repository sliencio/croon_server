package httpapi_test

import (
	"net/http"
	"testing"
)

func TestRememberedDeviceSession(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "reader", "secret")
	type login struct {
		Token         string `json:"token"`
		RememberToken string `json:"remember_token"`
	}
	create := func() string {
		t.Helper()
		res := h.doJSON(t, http.MethodPost, "/session", map[string]any{
			"handle": admin.Handle, "secret": "secret", "remember": true,
		}, "")
		if res.StatusCode != http.StatusOK {
			t.Fatalf("login status: %d", res.StatusCode)
		}
		device := decode[login](t, res).RememberToken
		if len(device) != 64 {
			t.Fatal("missing device token")
		}
		return device
	}
	first, second := create(), create()
	restore := func(device string) *http.Response {
		return h.doJSON(t, http.MethodPost, "/session/restore", map[string]string{"remember_token": device}, "")
	}
	res := restore(first)
	if res.StatusCode != http.StatusOK || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected restore response: %d", res.StatusCode)
	}
	restored := decode[login](t, res)
	if me := h.doJSON(t, http.MethodGet, "/me", nil, restored.Token); me.StatusCode != http.StatusOK {
		t.Fatalf("restored access token status: %d", me.StatusCode)
	}
	if me := h.doJSON(t, http.MethodGet, "/me", nil, first); me.StatusCode != http.StatusUnauthorized {
		t.Fatalf("device token accepted as API token: %d", me.StatusCode)
	}
	revoke := h.doJSON(t, http.MethodPost, "/session/revoke", map[string]string{"remember_token": first}, "")
	if revoke.StatusCode != http.StatusNoContent || restore(first).StatusCode != http.StatusUnauthorized {
		t.Fatal("revoking the first device did not block session restoration")
	}
	if res := restore(second); res.StatusCode != http.StatusOK {
		t.Fatalf("revoking one device affected another: %d", res.StatusCode)
	}
	if res := h.doJSON(t, http.MethodPatch, "/members/"+itoa(admin.ID), map[string]string{
		"secret": "new-secret",
	}, restored.Token); res.StatusCode != http.StatusOK {
		t.Fatalf("password change status: %d", res.StatusCode)
	}
	if res := restore(second); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("password change left the other device active: %d", res.StatusCode)
	}
}
