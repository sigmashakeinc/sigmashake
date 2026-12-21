package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
)

const (
	pushBundleID     = "com.sigmashake.remote.ios"
	pushMaxPerDevice = 4
	pushMaxTotal     = 64
)

type pushDevice struct {
	DeviceID    string `json:"deviceId"`
	Token       string `json:"token"`
	Environment string `json:"environment"`
	BundleID    string `json:"bundleId"`
	Grant       string `json:"grant"`
	UpdatedAt   int64  `json:"updatedAt"`
}

type pushFile struct {
	Version int          `json:"version"`
	Devices []pushDevice `json:"devices"`
}

type pushStore struct {
	mu   sync.Mutex
	path func() string
	gen  atomic.Uint64
}

func newPushStore(path func() string) *pushStore { return &pushStore{path: path} }

func pushGrantFP() string {
	tok := remoteTokenFn()
	if tok == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("ssg-push-grant:" + tok))
	return hex.EncodeToString(sum[:])[:16]
}

func (s *pushStore) load() []pushDevice {
	p := s.path()
	if p == "" {
		return nil
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var f pushFile
	if json.Unmarshal(raw, &f) != nil {
		return nil
	}
	return f.Devices
}

func (s *pushStore) save(devs []pushDevice) error {
	p := s.path()
	if p == "" {
		return errors.New("push: no data dir")
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	raw, err := json.Marshal(pushFile{Version: 1, Devices: devs})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".push-devices.*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, p); err != nil {
		return err
	}
	s.gen.Add(1)
	return nil
}

func (s *pushStore) Put(d pushDevice) error {
	if d.Grant == "" {
		return errors.New("push: no grant")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.load()
	kept := make([]pushDevice, 0, len(old)+1)
	for _, x := range old {
		if x.Grant == d.Grant && x.Token != d.Token {
			kept = append(kept, x)
		}
	}
	kept = append(kept, d)
	kept = pushEvictOldest(kept, func(x pushDevice) bool { return x.DeviceID == d.DeviceID }, pushMaxPerDevice)
	kept = pushEvictOldest(kept, func(pushDevice) bool { return true }, pushMaxTotal)
	return s.save(kept)
}

func pushEvictOldest(devs []pushDevice, in func(pushDevice) bool, limit int) []pushDevice {
	for {
		n, oldest := 0, -1
		for i, x := range devs {
			if !in(x) {
				continue
			}
			n++
			if oldest < 0 || x.UpdatedAt < devs[oldest].UpdatedAt {
				oldest = i
			}
		}
		if n <= limit {
			return devs
		}
		devs = append(devs[:oldest:oldest], devs[oldest+1:]...)
	}
}

func (s *pushStore) Delete(deviceID, token string) bool {
	return s.remove(func(x pushDevice) bool { return x.Token == token && x.DeviceID == deviceID })
}

func (s *pushStore) DeleteToken(token string) {
	s.remove(func(x pushDevice) bool { return x.Token == token })
}

func (s *pushStore) remove(match func(pushDevice) bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := s.load()
	kept := make([]pushDevice, 0, len(all))
	for _, x := range all {
		if !match(x) {
			kept = append(kept, x)
		}
	}
	if len(kept) == len(all) {
		return false
	}
	return s.save(kept) == nil
}

func (s *pushStore) Live(grant string) []pushDevice {
	if grant == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all := s.load()
	live := make([]pushDevice, 0, len(all))
	for _, x := range all {
		if x.Grant == grant {
			live = append(live, x)
		}
	}
	if len(live) != len(all) {
		_ = s.save(live)
	}
	return live
}
