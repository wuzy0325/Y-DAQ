package winserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestHub_WebSocketReceivesEvent(t *testing.T) {
	hub := NewHub()
	server := httptest.NewServer(hub)
	defer server.Close()

	url := "ws" + strings.TrimPrefix(server.URL, "http") + "/api/events"
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("WebSocket 连接失败: %v", err)
	}
	defer conn.Close()

	deadline := time.Now().Add(2 * time.Second)
	for hub.ClientCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if hub.ClientCount() == 0 {
		t.Fatal("WebSocket 客户端未注册")
	}

	hub.Emit("test:event", map[string]int{"value": 7})
	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatalf("设置读超时失败: %v", err)
	}
	_, payload, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("读取事件失败: %v", err)
	}
	var envelope struct {
		Event string         `json:"event"`
		Data  map[string]int `json:"data"`
	}
	if err := json.Unmarshal(payload, &envelope); err != nil {
		t.Fatalf("解析事件失败: %v", err)
	}
	if envelope.Event != "test:event" || envelope.Data["value"] != 7 {
		t.Fatalf("事件内容不正确: %s", payload)
	}
}

func TestHub_WebSocketReplaysHistory(t *testing.T) {
	hub := NewHub()
	hub.Emit("first", 1)
	hub.Emit("second", 2)
	hub.mu.RLock()
	lastID := hub.history[0].id
	hub.mu.RUnlock()

	server := httptest.NewServer(hub)
	defer server.Close()
	url := "ws" + strings.TrimPrefix(server.URL, "http") + "/api/events?lastEventId=" + strconv.FormatUint(lastID, 10)
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("WebSocket 连接失败: %v", err)
	}
	defer conn.Close()

	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatalf("设置读超时失败: %v", err)
	}
	_, payload, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("读取补发事件失败: %v", err)
	}
	var envelope struct {
		Event string `json:"event"`
	}
	if err := json.Unmarshal(payload, &envelope); err != nil {
		t.Fatalf("解析补发事件失败: %v", err)
	}
	if envelope.Event != "second" {
		t.Fatalf("应补发 second, got %s", payload)
	}
}

func TestGuard_RejectsCrossOriginAndMissingClient(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	handler := Guard(ok)

	serve := func(request *http.Request) int {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder.Code
	}

	badHost := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	badHost.Host = "evil.example"
	if code := serve(badHost); code != http.StatusForbidden {
		t.Fatalf("非本机 Host 应被拒绝, got %d", code)
	}

	badOrigin := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	badOrigin.Host = "127.0.0.1:18181"
	badOrigin.Header.Set("Origin", "http://evil.example")
	if code := serve(badOrigin); code != http.StatusForbidden {
		t.Fatalf("跨源 Origin 应被拒绝, got %d", code)
	}

	noClient := httptest.NewRequest(http.MethodPost, "/api/rpc", nil)
	noClient.Host = "127.0.0.1:18181"
	if code := serve(noClient); code != http.StatusForbidden {
		t.Fatalf("RPC 缺少客户端标识应被拒绝, got %d", code)
	}

	good := httptest.NewRequest(http.MethodPost, "/api/rpc", nil)
	good.Host = "127.0.0.1:18181"
	good.Header.Set("X-YX-Client", "test")
	if code := serve(good); code != http.StatusOK {
		t.Fatalf("合法请求应放行, got %d", code)
	}
}
