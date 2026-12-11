package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"croon/server/internal/account"
	"croon/server/internal/auth"
)

type memberDetailView struct {
	ID             int64   `json:"id"`
	Handle         string  `json:"handle"`
	DisplayName    string  `json:"display_name"`
	Admin          bool    `json:"admin"`
	AllowedSources []int64 `json:"allowed_sources"`
	CreatedAt      string  `json:"created_at"`
}

func viewDetail(d account.Detail, sources []int64) memberDetailView {
	if sources == nil {
		sources = []int64{}
	}
	return memberDetailView{
		ID: d.ID, Handle: d.Handle, DisplayName: d.DisplayName,
		Admin: d.Admin, AllowedSources: sources, CreatedAt: d.CreatedAt,
	}
}

func (s *Server) listMembers(w http.ResponseWriter, r *http.Request) {
	list, err := s.members.List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list members")
		return
	}
	views := make([]memberDetailView, 0, len(list))
	for _, d := range list {
		sources, _ := s.members.AllowedSources(r.Context(), d.ID)
		views = append(views, viewDetail(d, sources))
	}
	writeJSON(w, http.StatusOK, map[string]any{"members": views})
}

func (s *Server) createMember(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Handle         string  `json:"handle"`
		Secret         string  `json:"secret"`
		DisplayName    string  `json:"display_name"`
		Admin          bool    `json:"admin"`
		AllowedSources []int64 `json:"allowed_sources"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}

	body.Handle = strings.TrimSpace(body.Handle)
	if msg := validateCredentials(body.Handle, body.Secret); msg != "" {
		writeError(w, http.StatusBadRequest, "bad_request", msg)
		return
	}
	if body.DisplayName == "" {
		body.DisplayName = body.Handle
	}

	hash, err := auth.HashSecret(body.Secret)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not hash secret")
		return
	}

	m, err := s.members.Create(r.Context(), body.Handle, hash, body.DisplayName, body.Admin)
	if err != nil {
		writeError(w, http.StatusConflict, "handle_taken", "this handle is already in use")
		return
	}

	if len(body.AllowedSources) > 0 {
		if err := s.members.SetAllowedSources(r.Context(), m.ID, body.AllowedSources); err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", "could not save permissions")
			return
		}
	}

	writeJSON(w, http.StatusCreated, viewOf(m))

	s.emit(r.Context(), "member.created", map[string]any{
		"member_id": m.ID,
		"handle":    m.Handle,
		"admin":     m.Admin,
	})
}

func (s *Server) patchMember(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	p, _ := auth.FromContext(r.Context())
	isSelf := p.MemberID == id
	if !p.Admin && !isSelf {
		writeError(w, http.StatusForbidden, "forbidden", "you can only modify your own account")
		return
	}

	var body struct {
		Handle         *string  `json:"handle"`
		DisplayName    *string  `json:"display_name"`
		Secret         *string  `json:"secret"`
		Admin          *bool    `json:"admin"`
		AllowedSources *[]int64 `json:"allowed_sources"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}

	if body.Admin != nil && !p.Admin {
		writeError(w, http.StatusForbidden, "admin_required", "only administrators can change roles")
		return
	}

	// 用户名是登录标识，只有管理员能改；改名失败时不要动其它字段。
	if body.Handle != nil {
		if !p.Admin {
			writeError(w, http.StatusForbidden, "admin_required", "only administrators can change usernames")
			return
		}
		handle := strings.TrimSpace(*body.Handle)
		if len(handle) < 3 {
			writeError(w, http.StatusBadRequest, "bad_request", "handle must be at least 3 characters")
			return
		}
		if err := s.members.SetHandle(r.Context(), id, handle); err != nil {
			writeMemberError(w, err)
			return
		}
	}

	if body.DisplayName != nil {
		if err := s.members.SetDisplayName(r.Context(), id, strings.TrimSpace(*body.DisplayName)); err != nil {
			writeMemberError(w, err)
			return
		}
	}
	if body.Secret != nil {
		if len(*body.Secret) < 6 {
			writeError(w, http.StatusBadRequest, "bad_request", "secret must be at least 6 characters")
			return
		}
		hash, err := auth.HashSecret(*body.Secret)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", "could not hash secret")
			return
		}
		if err := s.members.SetSecret(r.Context(), id, hash); err != nil {
			writeMemberError(w, err)
			return
		}
	}
	if body.Admin != nil {
		if err := s.members.SetAdmin(r.Context(), id, *body.Admin); err != nil {
			writeMemberError(w, err)
			return
		}
	}
	if body.AllowedSources != nil {
		if err := s.members.SetAllowedSources(r.Context(), id, *body.AllowedSources); err != nil {
			writeMemberError(w, err)
			return
		}
	}

	m, err := s.members.ByID(r.Context(), id)
	if err != nil {
		writeMemberError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, viewOf(m))
}

func (s *Server) deleteMember(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	p, _ := auth.FromContext(r.Context())

	if err := s.members.Delete(r.Context(), id, p.MemberID); err != nil {
		writeMemberError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// signup 只在 CROON_ALLOW_SIGNUP 打开时可用，默认关闭。
func (s *Server) signup(w http.ResponseWriter, r *http.Request) {
	if !s.allowSignup {
		writeError(w, http.StatusForbidden, "signup_disabled", "self-registration is disabled")
		return
	}

	var body struct {
		Handle      string `json:"handle"`
		Secret      string `json:"secret"`
		DisplayName string `json:"display_name"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}

	body.Handle = strings.TrimSpace(body.Handle)
	if msg := validateCredentials(body.Handle, body.Secret); msg != "" {
		writeError(w, http.StatusBadRequest, "bad_request", msg)
		return
	}
	if body.DisplayName == "" {
		body.DisplayName = body.Handle
	}

	hash, err := auth.HashSecret(body.Secret)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not hash secret")
		return
	}
	m, err := s.members.Create(r.Context(), body.Handle, hash, body.DisplayName, false)
	if err != nil {
		writeError(w, http.StatusConflict, "handle_taken", "this handle is already in use")
		return
	}

	token, err := s.tok.Issue(auth.Principal{MemberID: m.ID, Admin: m.Admin})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not issue token")
		return
	}
	writeJSON(w, http.StatusCreated, loginResponse{Token: token, Member: viewOf(m)})
}

func validateCredentials(handle, secret string) string {
	if len(handle) < 3 {
		return "handle must be at least 3 characters"
	}
	if len(secret) < 6 {
		return "secret must be at least 6 characters"
	}
	return ""
}

func writeMemberError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, account.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "member does not exist")
	case errors.Is(err, account.ErrLastAdmin):
		writeError(w, http.StatusConflict, "last_admin", "there must be at least one administrator")
	case errors.Is(err, account.ErrSelfDelete):
		writeError(w, http.StatusConflict, "self_delete", "you cannot delete your own account")
	case errors.Is(err, account.ErrHandleTaken):
		writeError(w, http.StatusConflict, "handle_taken", "this handle is already in use")
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", "member operation failed")
	}
}
