package winserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"

	"golang.org/x/exp/slog"
)

// RPCRequest 是前端兼容层发来的通用 RPC 请求。
type RPCRequest struct {
	Service string            `json:"service"`
	Method  string            `json:"method"`
	Args    []json.RawMessage `json:"args"`
}

type rpcResponse struct {
	OK    bool   `json:"ok"`
	Data  any    `json:"data,omitempty"`
	Error string `json:"error,omitempty"`
}

// RPCHandler 通过反射把现有 Wails Service 方法暴露为 HTTP JSON-RPC。
// 这样业务服务层无需为 Win7 重写一套 endpoint。
type RPCHandler struct {
	services map[string]any
}

// NewRPCHandler 创建 RPC 处理器。
func NewRPCHandler(services map[string]any) *RPCHandler {
	return &RPCHandler{services: services}
}

func (h *RPCHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeRPCError(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	defer func() {
		if rec := recover(); rec != nil {
			slog.Error("RPC 处理 panic", "err", rec)
			writeRPCError(w, http.StatusInternalServerError, fmt.Sprintf("服务内部错误: %v", rec))
		}
	}()

	var req RPCRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20))
	if err := decoder.Decode(&req); err != nil {
		writeRPCError(w, http.StatusBadRequest, "请求 JSON 无效: "+err.Error())
		return
	}
	service, ok := h.services[req.Service]
	if !ok {
		writeRPCError(w, http.StatusNotFound, "未知服务: "+req.Service)
		return
	}
	method := reflect.ValueOf(service).MethodByName(req.Method)
	if !method.IsValid() {
		writeRPCError(w, http.StatusNotFound, "未知方法: "+req.Service+"."+req.Method)
		return
	}
	signature := method.Type()
	if signature.NumIn() != len(req.Args) {
		writeRPCError(w, http.StatusBadRequest,
			fmt.Sprintf("参数数量不匹配: %s.%s 需要 %d 个，实际 %d 个",
				req.Service, req.Method, signature.NumIn(), len(req.Args)))
		return
	}

	args := make([]reflect.Value, len(req.Args))
	for i, raw := range req.Args {
		target := reflect.New(signature.In(i))
		if err := json.Unmarshal(raw, target.Interface()); err != nil {
			writeRPCError(w, http.StatusBadRequest,
				fmt.Sprintf("参数 %d 解析失败: %v", i+1, err))
			return
		}
		args[i] = target.Elem()
	}

	results := method.Call(args)
	var data any
	if len(results) > 0 {
		last := results[len(results)-1]
		if last.Type().Implements(reflect.TypeOf((*error)(nil)).Elem()) {
			if !last.IsNil() {
				writeRPCError(w, http.StatusOK, last.Interface().(error).Error())
				return
			}
			results = results[:len(results)-1]
		}
	}
	if len(results) > 0 {
		data = results[0].Interface()
	}
	writeJSON(w, http.StatusOK, rpcResponse{OK: true, Data: data})
}

func writeRPCError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, rpcResponse{OK: false, Error: message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		slog.Error("写入 JSON 响应失败", "err", err)
	}
}
