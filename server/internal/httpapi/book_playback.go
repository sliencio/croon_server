package httpapi

import (
	"database/sql"
	"net/http"

	"croon/server/internal/auth"
)

func (s *Server) accessibleBook(w http.ResponseWriter, r *http.Request) (int64, int64, bool) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return 0, 0, false
	}
	p, _ := auth.FromContext(r.Context())
	var book bool
	if !s.canAccessWork(r.Context(), p, id) || s.db.QueryRowContext(r.Context(), "SELECT content_type = 'audiobook' FROM works WHERE id=?", id).Scan(&book) != nil || !book {
		writeError(w, 404, "not_found", "book does not exist")
		return 0, 0, false
	}
	return p.MemberID, id, true
}

func (s *Server) markWholeBook(w http.ResponseWriter, r *http.Request) {
	member, id, ok := s.accessibleBook(w, r)
	if !ok {
		return
	}
	revision, err := s.catalog.SetBookRead(r.Context(), member, id, r.Method == http.MethodPut)
	if err != nil {
		writeError(w, 500, "internal_error", "could not update read marks")
		return
	}
	if r.Method == http.MethodDelete {
		writeJSON(w, http.StatusOK, map[string]any{"track_ids": []int64{}, "revision": revision})
		return
	}
	s.listReadMarks(w, r)
}

type bookSettings struct {
	Rewind  *int     `json:"rewind,omitempty"`
	Forward *int     `json:"forward,omitempty"`
	Speed   *float64 `json:"speed,omitempty"`
	Intro   *int     `json:"intro,omitempty"`
	Outro   *int     `json:"outro,omitempty"`
}

func (s *Server) bookPlayback(w http.ResponseWriter, r *http.Request) {
	member, id, ok := s.accessibleBook(w, r)
	if !ok {
		return
	}
	var v bookSettings
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet {
		err := s.db.QueryRowContext(r.Context(), "SELECT speed,intro,outro,rewind,forward FROM book_playback WHERE member_id=? AND work_id=?", member, id).Scan(&v.Speed, &v.Intro, &v.Outro, &v.Rewind, &v.Forward)
		if err != nil && err != sql.ErrNoRows {
			writeError(w, 500, "internal_error", "could not load playback settings")
			return
		}
		writeJSON(w, 200, v)
		return
	}
	if !decodeJSON(w, r, &v) {
		return
	}
	invalidSeconds := func(n *int, min int) bool { return n != nil && (*n < min || *n > 9999) }
	if v == (bookSettings{}) || v.Speed != nil && (*v.Speed < 0.5 || *v.Speed > 16) ||
		invalidSeconds(v.Intro, 0) || invalidSeconds(v.Outro, 0) ||
		invalidSeconds(v.Rewind, 1) || invalidSeconds(v.Forward, 1) {
		writeError(w, 400, "bad_request", "invalid playback settings")
		return
	}
	_, err := s.db.ExecContext(r.Context(), `INSERT INTO book_playback(member_id,work_id,speed,intro,outro,rewind,forward) VALUES(?,?,?,?,?,?,?)
 ON CONFLICT(member_id,work_id) DO UPDATE SET speed=COALESCE(excluded.speed,speed),
 intro=COALESCE(excluded.intro,intro),outro=COALESCE(excluded.outro,outro),
 rewind=COALESCE(excluded.rewind,rewind),forward=COALESCE(excluded.forward,forward)`, member, id, v.Speed, v.Intro, v.Outro, v.Rewind, v.Forward)
	if err != nil {
		writeError(w, 500, "internal_error", "could not save playback settings")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
