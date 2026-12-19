package main

import (
	"net/http"
	"time"
)

// handleShutdown 停止本地服务，供界面的「退出应用」按钮调用。
// 先返回响应再延迟关闭，避免浏览器收到连接被重置的错误。
func (a *app) handleShutdown(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "stopping"})
	if a.shutdown == nil {
		return
	}
	go func() {
		time.Sleep(150 * time.Millisecond)
		a.shutdown()
	}()
}
