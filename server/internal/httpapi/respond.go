package httpapi

import (
	"encoding/json"
	"net/http"
)

// 统一错误响应：{"error":{"code":"...","message":"..."}}
// 客户端只依赖 code 做分支，message 只用于人看。
type errEnvelope struct {
	Error errDetail `json:"error"`
}

type errDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	if response, ok := baseResponseWriter(w).(*mediaResponse); ok {
		response.code = code
	}
	message = localizedMessage(w, message)
	writeJSON(w, status, errEnvelope{Error: errDetail{Code: code, Message: message}})
}
