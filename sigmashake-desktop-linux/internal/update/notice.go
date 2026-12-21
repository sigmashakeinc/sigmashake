package update

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"unicode/utf8"
)

const (
	NoticeID   = "oss-2026-12"
	NoticeURL  = "https://github.com/sigmashakeinc/sigmashake"
	NoticeText = "SigmaShake is now open source (Apache-2.0) and free. No license or subscription is needed. Source and releases: https://github.com/sigmashakeinc/sigmashake"

	noticeMaxID   = 64
	noticeMaxText = 500
)

type Notice struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	URL  string `json:"url,omitempty"`
}

func BuiltinNotice() Notice {
	return Notice{ID: NoticeID, Text: NoticeText, URL: NoticeURL}
}

func (n Notice) Valid() bool {
	if n.ID == "" || len(n.ID) > noticeMaxID || n.Text == "" || len(n.Text) > noticeMaxText {
		return false
	}
	if !noticeIDChars(n.ID) || !utf8.ValidString(n.Text) || hasControl(n.Text) {
		return false
	}
	return n.URL == "" || ReleaseHostAllowed(n.URL)
}

func noticeIDChars(s string) bool {
	for _, r := range s {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.'
		if !ok {
			return false
		}
	}
	return true
}

func hasControl(s string) bool {
	for _, r := range s {
		if r < ' ' || r == 0x7f {
			return true
		}
	}
	return false
}

var noticeMu sync.Mutex

func noticeSeenPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, ".sigmashake", "desktop-update-state")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return filepath.Join(dir, "notices-seen.json"), nil
}

func noticeSeenSet(path string) map[string]bool {
	seen := map[string]bool{}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &seen)
	}
	return seen
}

func NoticePending(n Notice) bool {
	if !n.Valid() {
		return false
	}
	noticeMu.Lock()
	defer noticeMu.Unlock()
	path, err := noticeSeenPath()
	if err != nil {
		return false
	}
	return !noticeSeenSet(path)[n.ID]
}

func MarkNoticeSeen(n Notice) bool {
	if !n.Valid() {
		return false
	}
	noticeMu.Lock()
	defer noticeMu.Unlock()
	path, err := noticeSeenPath()
	if err != nil {
		return false
	}
	seen := noticeSeenSet(path)
	seen[n.ID] = true
	raw, err := json.Marshal(seen)
	if err != nil {
		return false
	}
	return os.WriteFile(path, raw, 0o600) == nil
}

func TakeNotice(n Notice) bool {
	if !NoticePending(n) {
		return false
	}
	return MarkNoticeSeen(n)
}
