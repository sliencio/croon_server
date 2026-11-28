package httpapi

import (
	"encoding/json"
	"net/http"

	"croon/server/internal/account"
	"croon/server/internal/auth"
)

type loginRequest struct {
	Handle string `json:"handle"`
	Secret string `json:"secret"`
}

type loginResponse struct {
	Token  string     `json:"token"`
	Member memberView `json:"member"`
}

type memberView struct {
	ID          int64  `json:"id"`
	Handle      string `json:"handle"`
	DisplayName string `json:"display_name"`
	Admin       bool   `json:"admin"`
}

func viewOf(m account.Member) memberView {
	return memberView{ID: m.ID, Handle: m.Handle, DisplayName: m.DisplayName, Admin: m.Admin}
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := json.NewDecoder(http.MaxBytesReader(baseResponseWriter(w), r.Body, 4<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "malformed JSON body")
		return
	}
	if req.Handle == "" || req.Secret == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "handle and secret are required")
		return
	}

	m, hash, err := s.members.ByHandle(r.Context(), req.Handle)
	if err != nil || !auth.CheckSecret(hash, req.Secret) {
		// 不区分「用户不存在」和「口令错误」，避免枚举账号。
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "handle or secret is incorrect")
		return
	}

	token, err := s.tok.Issue(auth.Principal{MemberID: m.ID, Admin: m.Admin})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not issue token")
		return
	}
	writeJSON(w, http.StatusOK, loginResponse{Token: token, Member: viewOf(m)})
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	m, err := s.members.ByID(r.Context(), p.MemberID)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid_token", "member no longer exists")
		return
	}
	writeJSON(w, http.StatusOK, viewOf(m))
}
