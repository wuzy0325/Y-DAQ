package winserver

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

type fakeService struct{}

func (f *fakeService) Add(a, b int) (int, error) { return a + b, nil }
func (f *fakeService) Fail() error               { return errors.New("失败示例") }
func (f *fakeService) Echo(v string) string      { return v }

func TestRPCHandler_InvokesMethod(t *testing.T) {
	handler := NewRPCHandler(map[string]any{"FakeService": &fakeService{}})
	body := []byte(`{"service":"FakeService","method":"Add","args":[2,3]}`)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/rpc", bytes.NewReader(body)))

	if recorder.Code != http.StatusOK {
		t.Fatalf("状态码期望 200, got %d: %s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		OK    bool            `json:"ok"`
		Data  json.RawMessage `json:"data"`
		Error string          `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if !response.OK || string(response.Data) != "5" {
		t.Fatalf("响应不正确: %s", recorder.Body.String())
	}
}

func TestRPCHandler_ReturnsApplicationError(t *testing.T) {
	handler := NewRPCHandler(map[string]any{"FakeService": &fakeService{}})
	body := []byte(`{"service":"FakeService","method":"Fail","args":[]}`)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/rpc", bytes.NewReader(body)))

	var response struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if response.OK || response.Error != "失败示例" {
		t.Fatalf("应返回业务错误: %s", recorder.Body.String())
	}
}

func TestRPCHandler_RejectsUnknownMethod(t *testing.T) {
	handler := NewRPCHandler(map[string]any{"FakeService": &fakeService{}})
	body := []byte(`{"service":"FakeService","method":"Missing","args":[]}`)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/rpc", bytes.NewReader(body)))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("未知方法期望 404, got %d", recorder.Code)
	}
}
