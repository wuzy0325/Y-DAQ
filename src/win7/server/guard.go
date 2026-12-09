package winserver

import (
	"net/http"
	"strings"
)

const localOrigin = "http://127.0.0.1:18181"

// Guard 限制 HTTP 服务只接受本机同源请求，并要求 API 请求带自定义请求头。
// 自定义头会触发 CORS 预检，恶意网页无法直接伪造；Host/Origin 校验用于防 DNS rebinding。
func Guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if host != "127.0.0.1:18181" && host != "localhost:18181" {
			http.Error(w, "非本机请求", http.StatusForbidden)
			return
		}
		origin := r.Header.Get("Origin")
		if origin != "" && origin != localOrigin && origin != "http://localhost:18181" {
			http.Error(w, "跨源请求被拒绝", http.StatusForbidden)
			return
		}
		if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
			http.Error(w, "跨站请求被拒绝", http.StatusForbidden)
			return
		}
		if isAPIWrite(r.URL.Path) && r.Header.Get("X-YX-Client") == "" {
			http.Error(w, "缺少客户端标识", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isAPIWrite(path string) bool {
	return strings.HasPrefix(path, "/api/rpc") ||
		path == "/api/dialog/response" ||
		path == "/api/window/closed" ||
		path == "/api/shutdown"
}
