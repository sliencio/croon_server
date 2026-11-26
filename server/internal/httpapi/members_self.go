package httpapi

import (
	"net/http"
	"strings"

	"croon/server/internal/auth"
)

// patchSelf 只允许改自己的显示名和口令，碰不到角色字段。
func (s *Server) patchSelf(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())

	var body struct {
		DisplayName *string `json:"display_name"`
		Secret      *string `json:"secret"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}

	if body.DisplayName != nil {
		if err := s.members.SetDisplayName(r.Context(), p.MemberID, strings.TrimSpace(*body.DisplayName)); err != nil {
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
		if err := s.members.SetSecret(r.Context(), p.MemberID, hash); err != nil {
			writeMemberError(w, err)
			return
		}
	}

	m, err := s.members.ByID(r.Context(), p.MemberID)
	if err != nil {
		writeMemberError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, viewOf(m))
}
