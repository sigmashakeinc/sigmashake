package wire

import (
	"encoding/json"
	"io"
	"os"
	"sync"
	"time"
)

const StreamLiveFile = "stream-live.json"

const (
	streamLiveMaxAge    = 30 * time.Second
	streamLiveMaxFuture = 5 * time.Second
	streamLiveMaxBytes  = 4 << 10
	streamLiveCacheTTL  = time.Second
)

var streamLiveNow = time.Now

var streamLiveCache struct {
	sync.Mutex
	path string
	at   time.Time
	live bool
	set  bool
}

func StreamLive(path string) bool {
	now := streamLiveNow()
	streamLiveCache.Lock()
	if streamLiveCache.set && streamLiveCache.path == path && now.Sub(streamLiveCache.at) >= 0 && now.Sub(streamLiveCache.at) < streamLiveCacheTTL {
		live := streamLiveCache.live
		streamLiveCache.Unlock()
		return live
	}
	streamLiveCache.Unlock()

	live := readStreamLive(path, now)

	streamLiveCache.Lock()
	streamLiveCache.path, streamLiveCache.at, streamLiveCache.live, streamLiveCache.set = path, now, live, true
	streamLiveCache.Unlock()
	return live
}

func readStreamLiveBytes(path string) ([]byte, bool) {
	li, err := os.Lstat(path)
	if err != nil || !li.Mode().IsRegular() || li.Size() > streamLiveMaxBytes {
		return nil, false
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	if fi, serr := f.Stat(); serr != nil || !os.SameFile(li, fi) {
		return nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(f, streamLiveMaxBytes+1))
	if err != nil || len(raw) > streamLiveMaxBytes {
		return nil, false
	}
	return raw, true
}

func readStreamLive(path string, now time.Time) bool {
	raw, ok := readStreamLiveBytes(path)
	if !ok {
		return false
	}
	var st struct {
		Streaming bool    `json:"streaming"`
		CheckedAt float64 `json:"checkedAt"`
	}
	if json.Unmarshal(raw, &st) != nil || !st.Streaming || st.CheckedAt <= 0 {
		return false
	}
	age := now.Sub(time.UnixMilli(int64(st.CheckedAt)))
	return age <= streamLiveMaxAge && age >= -streamLiveMaxFuture
}
