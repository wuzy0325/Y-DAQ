package winserver

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestStaticHandler_ServesAssetAndFallsBackToIndex(t *testing.T) {
	dist := fstest.MapFS{
		"index.html":    &fstest.MapFile{Data: []byte("<html>index</html>")},
		"assets/app.js": &fstest.MapFile{Data: []byte("console.log(1)")},
	}
	handler := NewStaticHandler(fs.FS(dist))

	asset := httptest.NewRecorder()
	handler.ServeHTTP(asset, httptest.NewRequest(http.MethodGet, "/assets/app.js", nil))
	if asset.Code != http.StatusOK || asset.Body.String() != "console.log(1)" {
		t.Fatalf("静态资源响应不正确: %d %q", asset.Code, asset.Body.String())
	}

	fallback := httptest.NewRecorder()
	handler.ServeHTTP(fallback, httptest.NewRequest(http.MethodGet, "/pitot-test", nil))
	if fallback.Code != http.StatusOK || fallback.Body.String() != "<html>index</html>" {
		t.Fatalf("路由回退 index 失败: %d %q", fallback.Code, fallback.Body.String())
	}
}
