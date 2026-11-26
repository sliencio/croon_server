package events

import "sync"

type Event struct {
	Type string
	Data any
}

// Hub 是按成员分组的进程内广播。SSE 订阅者只收到自己的事件。
type Hub struct {
	mu   sync.RWMutex
	subs map[int64]map[chan Event]struct{}
}

func NewHub() *Hub {
	return &Hub{subs: map[int64]map[chan Event]struct{}{}}
}

func (h *Hub) Subscribe(memberID int64) (<-chan Event, func()) {
	ch := make(chan Event, 16)

	h.mu.Lock()
	if h.subs[memberID] == nil {
		h.subs[memberID] = map[chan Event]struct{}{}
	}
	h.subs[memberID][ch] = struct{}{}
	h.mu.Unlock()

	cancel := func() {
		h.mu.Lock()
		if set, ok := h.subs[memberID]; ok {
			delete(set, ch)
			if len(set) == 0 {
				delete(h.subs, memberID)
			}
		}
		h.mu.Unlock()
		// 不关闭 ch：发布者可能正在持有读锁发送，关掉会 panic。
		// 订阅方在请求结束时自行退出，channel 随之被 GC。
	}
	return ch, cancel
}

// Publish 对慢客户端丢弃事件，绝不阻塞写入路径。
func (h *Hub) Publish(memberID int64, ev Event) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for ch := range h.subs[memberID] {
		select {
		case ch <- ev:
		default:
		}
	}
}
