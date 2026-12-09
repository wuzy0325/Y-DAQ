package winserver

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"
)

// Hub 是 SSE 事件中枢：服务层通过 Emit 广播，Electron 渲染进程通过 /api/events 订阅。
type Hub struct {
	mu      sync.RWMutex
	clients map[chan []byte]struct{}
}

// NewHub 创建事件中枢。
func NewHub() *Hub {
	return &Hub{clients: make(map[chan []byte]struct{})}
}

type eventEnvelope struct {
	Event string `json:"event"`
	Data  any    `json:"data"`
}

// Emit 广播一个事件；慢客户端队列满时丢弃该条事件，不阻塞采集协程。
func (h *Hub) Emit(name string, data any) {
	payload, err := json.Marshal(eventEnvelope{Event: name, Data: data})
	if err != nil {
		log.Printf("序列化事件 %s 失败: %v", name, err)
		return
	}
	// SSE 以 data: 单行承载 JSON；JSON 中的换行已由 Marshal 转义。
	frame := append([]byte("data: "), payload...)
	frame = append(frame, '\n', '\n')

	h.mu.RLock()
	defer h.mu.RUnlock()
	for ch := range h.clients {
		select {
		case ch <- frame:
		default:
			// 客户端消费过慢，直接丢弃本条事件。
		}
	}
}

// ServeHTTP 处理 SSE 订阅。
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "当前服务器不支持流式响应", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch := make(chan []byte, 128)
	h.mu.Lock()
	h.clients[ch] = struct{}{}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.clients, ch)
		h.mu.Unlock()
	}()

	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case frame := <-ch:
			if _, err := w.Write(frame); err != nil {
				return
			}
			flusher.Flush()
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// ClientCount 返回当前 SSE 订阅数（测试与诊断用）。
func (h *Hub) ClientCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients)
}
