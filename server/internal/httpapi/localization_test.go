package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestLoginErrorLanguageNegotiation(t *testing.T) {
	h := newHarness(t)
	cases := []struct {
		request, language, message string
	}{
		{"ko-KR, es-MX;q=0.8, en;q=0.5", "es", "El usuario o la contraseña son incorrectos."},
		{"fr;q=0, de-DE;q=0.9, en;q=0.3", "de", "Benutzername oder Passwort ist falsch."},
		{"zh-HK,en;q=0.5", "zh-Hant", "帳號或密碼錯誤。"},
		{"zh-Hans-HK", "zh-Hans", "账号或密码错误。"},
		{"ko-KR", "en", "handle or secret is incorrect"},
		{"", "en", "handle or secret is incorrect"},
	}

	for _, tc := range cases {
		t.Run(tc.request, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodPost, h.server.URL+"/session",
				strings.NewReader(`{"handle":"unknown","secret":"invalid"}`))
			if err != nil {
				t.Fatal(err)
			}
			if tc.request != "" {
				req.Header.Set("Accept-Language", tc.request)
			}
			resp, err := h.server.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			var result struct {
				Error struct{ Code, Message string }
			}
			if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != http.StatusUnauthorized || result.Error.Code != "invalid_credentials" {
				t.Fatalf("unexpected response: %d, %+v", resp.StatusCode, result)
			}
			if got := resp.Header.Get("Content-Language"); got != tc.language {
				t.Errorf("Content-Language = %q, want %q", got, tc.language)
			}
			if !strings.Contains(resp.Header.Get("Vary"), "Accept-Language") {
				t.Error("Vary must include Accept-Language")
			}
			if result.Error.Message != tc.message {
				t.Errorf("message = %q, want %q", result.Error.Message, tc.message)
			}
		})
	}
}
