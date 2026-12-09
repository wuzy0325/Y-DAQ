package winserver

import (
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/exp/slog"
)

// Hub 是事件中枢：服务层通过 Emit 广播，Electron 渲染进程通过 /api/events WebSocket 订阅。
// 事件带单调 ID 并保留最近 historyLimit 条，客户端重连时按 lastEventId 补发。
type Hub struct {
	mu      sync.RWMutex
	clients map[chan []byte]struct{}
	nextID  uint64
	history []historyFrame
}

const historyLimit = 512

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 4096,
	// 来源安全由 Guard 统一校验；这里只服务本机同源页面。
	CheckOrigin: func(_ *http.Request) bool { return true },
}

type historyFrame struct {
	id    uint64
	frame []byte
}

type eventEnvelope struct {
	ID    uint64 `json:"id"`
	Event string `json:"event"`
	Data  any    `json:"data"`
}

// NewHub 创建事件中枢。
func NewHub() *Hub {
	return &Hub{clients: make(map[chan []byte]struct{})}
}

// Emit 广播一个事件；慢客户端队列满时断开该客户端，由其带 lastEventId 重连补发。
func (h *Hub) Emit(name string, data any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nextID++
	payload, err := json.Marshal(eventEnvelope{ID: h.nextID, Event: name, Data: data})
	if err != nil {
		slog.Error("序列化事件失败", "event", name, "err", err)
		return
	}
	h.history = append(h.history, historyFrame{id: h.nextID, frame: payload})
	if len(h.history) > historyLimit {
		h.history = h.history[len(h.history)-historyLimit:]
	}
	for ch := range h.clients {
		select {
		case ch <- payload:
		default:
			// 慢客户端：断开连接，客户端会自动重连并补发历史事件。
			delete(h.clients, ch)
			close(ch)
		}
	}
}

// ServeHTTP 处理 WebSocket 订阅。
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		slog.Warn("WebSocket 升级失败", "err", err)
		return
	}
	defer func() { _ = conn.Close() }() // 关闭错误不影响已结束的连接

	ch := make(chan []byte, 256)
	h.mu.Lock()
	h.clients[ch] = struct{}{}
	replay := h.framesAfterLocked(parseLastEventID(r))
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		if _, exists := h.clients[ch]; exists {
			delete(h.clients, ch)
			close(ch)
		}
		h.mu.Unlock()
	}()

	done := make(chan struct{})
	go func() {
		defer close(done)
		conn.SetReadLimit(1024)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()

	if err := conn.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return
	}
	for _, frame := range replay {
		if err := conn.WriteMessage(websocket.TextMessage, frame); err != nil {
			return
		}
	}

	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-done:
			return
		case frame, open := <-ch:
			if !open {
				return
			}
			if err := conn.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
				return
			}
			if err := conn.WriteMessage(websocket.TextMessage, frame); err != nil {
				return
			}
		case <-ping.C:
			if err := conn.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
				return
			}
			if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

func (h *Hub) framesAfterLocked(lastID uint64) [][]byte {
	if lastID == 0 {
		return nil
	}
	for i, frame := range h.history {
		if frame.id > lastID {
			out := make([][]byte, 0, len(h.history)-i)
			for _, item := range h.history[i:] {
				out = append(out, item.frame)
			}
			return out
		}
	}
	return nil
}

func parseLastEventID(r *http.Request) uint64 {
	raw := r.URL.Query().Get("lastEventId")
	if raw == "" {
		return 0
	}
	id, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		slog.Warn("lastEventId 解析失败，按 0 处理", "value", raw, "err", err)
		return 0
	}
	return id
}

// ClientCount 返回当前 WebSocket 订阅数（测试与诊断用）。
func (h *Hub) ClientCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients)
}
