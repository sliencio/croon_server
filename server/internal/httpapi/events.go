package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"croon/server/internal/auth"
)

// streamEvents 是 SSE 端点：客户端登录后连上来，服务端把该成员的进度变更实时推过去。
// 用 ?token= 认证，因为浏览器 EventSource 不能自定义请求头。
func (s *Server) streamEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := baseResponseWriter(w).(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "internal_error", "streaming is not supported")
		return
	}

	p, _ := auth.FromContext(r.Context())
	ch, cancel := s.events.Subscribe(p.MemberID)
	defer cancel()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")

	fmt.Fprint(w, "event: ready\ndata: {}\n\n")
	flusher.Flush()

	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()

	for {
		select {
		case <-r.Context().Done():
			return

		case <-ping.C:
			fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()

		case ev := <-ch:
			payload, err := json.Marshal(ev.Data)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, payload)
			flusher.Flush()
		}
	}
}
