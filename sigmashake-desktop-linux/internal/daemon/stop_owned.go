package daemon

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"
)

func StopOwned(h *Handles, wait time.Duration) bool {
	if h == nil || (h.Adopted && !h.hasTaken()) {
		return false
	}
	pid := ownedServePid(h)
	port := h.Port()
	if pid > 0 && (port == 0 || refuseServe("no shutdown request, no token sent", pid, port)) {
		pid = 0
	}
	if pid > 0 {
		requestGracefulStop(pid, port, wait)
	}
	stopHandles(h, true)
	return true
}

func ownedServePid(h *Handles) int {
	if h.Server != nil && h.Server.Process != nil {
		return h.Server.Process.Pid
	}
	if h.takenServe != nil && h.takenServe.sameLive("serve") {
		return h.takenServe.Pid
	}
	return 0
}

func requestGracefulStop(pid, port int, wait time.Duration) {
	body, _ := json.Marshal(map[string]string{
		"operation_id": fmt.Sprintf("desktop-linux-quit-and-stop-%d", time.Now().UnixNano()),
	})
	if err := PostDaemon(port, ReadDashboardToken(), "/api/internal/shutdown", bytes.NewReader(body)); err != nil {
		logLine("quit-and-stop: graceful shutdown request failed: " + err.Error())
		return
	}
	waitForPidExit(pid, wait)
}
