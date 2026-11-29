package main

import (
	"encoding/json"
	"net/http"
)

// 统一响应结构：所有接口均返回 JSON，并包含 code 与 message 字段。
type apiResponse struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// pingHandler 处理 ping 请求。
func pingHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")

	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		_ = json.NewEncoder(w).Encode(apiResponse{
			Code:    1,
			Message: "仅支持 GET 请求",
		})
		return
	}

	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(apiResponse{
		Code:    0,
		Message: "pong",
	})
}

func main() {
	http.HandleFunc("/ping", pingHandler)
	if err := http.ListenAndServe(":18080", nil); err != nil {
		panic("HTTP 服务启动失败")
	}
}
