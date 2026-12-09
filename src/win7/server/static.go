package winserver

import (
	"bytes"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// StaticHandler 提供前端 dist 静态资源，并为 hash 路由回退到 index.html。
type StaticHandler struct {
	fs fs.FS
}

// NewStaticHandler 创建静态资源处理器。
func NewStaticHandler(dist fs.FS) *StaticHandler {
	return &StaticHandler{fs: dist}
}

func (h *StaticHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "仅支持 GET/HEAD", http.StatusMethodNotAllowed)
		return
	}
	clean := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if clean == "" || clean == "." {
		h.serveFile(w, r, "index.html")
		return
	}
	info, err := fs.Stat(h.fs, clean)
	if err != nil || info.IsDir() {
		h.serveFile(w, r, "index.html")
		return
	}
	h.serveFile(w, r, clean)
}

func (h *StaticHandler) serveFile(w http.ResponseWriter, r *http.Request, name string) {
	data, err := fs.ReadFile(h.fs, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}
