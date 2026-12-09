package winserver

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"yx-daq/internal/wailscompat"
)

func TestDialogBridge_ReturnsPaths(t *testing.T) {
	hub := NewHub()
	dialogs := NewDialogBridge(hub)
	ch := make(chan []byte, 4)
	hub.mu.Lock()
	hub.clients[ch] = struct{}{}
	hub.mu.Unlock()

	go func() {
		frame := <-ch
		var envelope struct {
			Event string `json:"event"`
			Data  struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if err := json.Unmarshal(frame, &envelope); err != nil {
			t.Errorf("解析对话框事件失败: %v", err)
			return
		}
		body, _ := json.Marshal(DialogResponse{ID: envelope.Data.ID, Paths: []string{"C:/tmp/a.csv"}})
		recorder := httptest.NewRecorder()
		dialogs.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/dialog/response", bytes.NewReader(body)))
	}()

	paths, err := dialogs.Open(wailscompat.DialogRequest{
		Kind:       "open",
		Title:      "选择文件",
		AllowFiles: true,
		Multiple:   true,
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if len(paths) != 1 || paths[0] != "C:/tmp/a.csv" {
		t.Fatalf("返回路径不正确: %+v", paths)
	}
}

func TestDialogBridge_NoClient(t *testing.T) {
	dialogs := NewDialogBridge(NewHub())
	if _, err := dialogs.Open(wailscompat.DialogRequest{Kind: "open"}); err == nil {
		t.Fatal("没有 WebSocket 客户端时应返回错误")
	}
}
