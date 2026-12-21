package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"time"
)

const serveShutdownPollWindow = 5 * time.Second

func requestServeShutdown(port int, operationID string) (ok bool, caveat string) {
	base := fmt.Sprintf("http://127.0.0.1:%d", port)

	payload, _ := json.Marshal(map[string]string{"operation_id": operationID})
	req, err := http.NewRequest(http.MethodPost, base+"/api/internal/shutdown", bytes.NewReader(payload))
	if err != nil {
		return false, fmt.Sprintf("could not build shutdown request for port %d: %v", port, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", fmt.Sprintf("ssg-cli/%s pid=%d", Version, os.Getpid()))
	if tok := dashReadTokenFile(); tok != nil && tok.Token != "" {
		req.Header.Set("X-SigmaShake-Token", tok.Token)
	}

	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return false, fmt.Sprintf("shutdown endpoint on port %d unreachable: %v", port, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false, fmt.Sprintf("shutdown endpoint on port %d returned HTTP %d", port, resp.StatusCode)
	}

	healthClient := &http.Client{Timeout: 500 * time.Millisecond}
	deadline := time.Now().Add(serveShutdownPollWindow)
	for time.Now().Before(deadline) {
		if _, herr := healthClient.Get(base + "/api/health"); herr != nil {
			return true, ""
		}
		time.Sleep(200 * time.Millisecond)
	}
	return false, fmt.Sprintf("serve on port %d accepted the shutdown request but did not stop within %s",
		port, serveShutdownPollWindow)
}
