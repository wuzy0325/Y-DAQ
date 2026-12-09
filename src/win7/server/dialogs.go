package winserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// DialogBridge 把后端同步文件对话框请求转成 SSE 事件，等待 Electron 渲染进程回传结果。
// 业务服务仍在 HTTP RPC 调用栈中同步等待用户选择，与 Wails 对话框行为一致。
type DialogBridge struct {
	hub     *Hub
	mu      sync.Mutex
	pending map[string]chan DialogResponse
	nextID  atomic.Uint64
}

// DialogResponse 是渲染进程回传的对话框结果。
type DialogResponse struct {
	ID       string   `json:"id"`
	Paths    []string `json:"paths"`
	Canceled bool     `json:"canceled"`
	Error    string   `json:"error,omitempty"`
}

// NewDialogBridge 创建对话框桥。
func NewDialogBridge(hub *Hub) *DialogBridge {
	return &DialogBridge{hub: hub, pending: make(map[string]chan DialogResponse)}
}

// Open 实现 application.DialogHandler。
func (d *DialogBridge) Open(req application.DialogRequest) ([]string, error) {
	if d.hub.ClientCount() == 0 {
		return nil, fmt.Errorf("桌面界面未连接，无法打开文件对话框")
	}
	id := fmt.Sprintf("dlg-%d", d.nextID.Add(1))
	ch := make(chan DialogResponse, 1)
	d.mu.Lock()
	d.pending[id] = ch
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		delete(d.pending, id)
		d.mu.Unlock()
	}()

	payload := map[string]any{
		"id":               id,
		"kind":             req.Kind,
		"title":            req.Title,
		"defaultName":      req.DefaultName,
		"filters":          req.Filters,
		"allowFiles":       req.AllowFiles,
		"allowDirectories": req.AllowDirectories,
		"multiple":         req.Multiple,
	}
	d.hub.Emit("dialog:open", payload)

	select {
	case response := <-ch:
		if response.Error != "" {
			return nil, fmt.Errorf("%s", response.Error)
		}
		if response.Canceled {
			return nil, fmt.Errorf("cancelled by user")
		}
		return response.Paths, nil
	case <-time.After(10 * time.Minute):
		return nil, fmt.Errorf("等待文件对话框响应超时")
	}
}

// ServeHTTP 处理前端回传的对话框结果。
func (d *DialogBridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "仅支持 POST", http.StatusMethodNotAllowed)
		return
	}
	var response DialogResponse
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&response); err != nil {
		http.Error(w, "请求 JSON 无效", http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	ch, ok := d.pending[response.ID]
	d.mu.Unlock()
	if !ok {
		http.Error(w, "对话框请求不存在或已超时", http.StatusNotFound)
		return
	}
	select {
	case ch <- response:
	default:
	}
	w.WriteHeader(http.StatusNoContent)
}

// WindowOpenHandler 把打开独立窗口的请求转成 SSE 事件，由 Electron 主进程创建 BrowserWindow。
func WindowOpenHandler(hub *Hub) application.WindowOpenHandler {
	return func(options application.WebviewWindowOptions) {
		hub.Emit("app:open-window", map[string]any{
			"name":      options.Name,
			"title":     options.Title,
			"url":       options.URL,
			"width":     options.Width,
			"height":    options.Height,
			"minWidth":  options.MinWidth,
			"minHeight": options.MinHeight,
		})
	}
}
