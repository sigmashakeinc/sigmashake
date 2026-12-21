package cli

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

type updateHistoryEntry struct {
	TS          string `json:"ts"`
	OldVersion  string `json:"old_version"`
	NewVersion  string `json:"new_version"`
	SHA256      string `json:"sha256,omitempty"`
	SigVerified string `json:"sig_verified"`
	ApplyMethod string `json:"apply_method"`
	ReexecPID   int    `json:"reexec_pid,omitempty"`
	ServeBootID string `json:"serveBootId,omitempty"`
}

func updateHistoryPath() string { return config.Path("update-history.jsonl") }

func updateAppendHistory(e updateHistoryEntry) {
	path := updateHistoryPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

func updateHistoryRestartInfo() (pid int, bootID string) {
	if h, ok := updateProbeServeHealth(updateApplyTargetPort); ok {
		return h.pid, h.bootID
	}
	return 0, ""
}
