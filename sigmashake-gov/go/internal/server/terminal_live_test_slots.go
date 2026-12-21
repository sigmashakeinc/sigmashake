package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

const (
	liveTestSlotsFile    = "live-test-slots"
	liveTestSlotsRoute   = "/api/terminal/live-test-slots"
	liveTestSlotsMin     = 1
	liveTestSlotsMax     = 6
	liveTestSlotsDefault = 2
	liveTestSlotsMaxBody = 1 << 10
	liveTestSlotsMaxRead = 64

	svcTestSlotsFile    = "svc-test-slots"
	svcTestSlotsRoute   = "/api/terminal/svc-test-slots"
	svcTestSlotsMin     = 1
	svcTestSlotsMax     = 16
	svcTestSlotsDefault = 10
)

type liveTestSlotsView struct {
	Slots  int    `json:"slots"`
	Source string `json:"source"`
	Min    int    `json:"min"`
	Max    int    `json:"max"`
}

type testSlotsSetting struct {
	file  string
	route string
	label string
	min   int
	max   int
	def   int
	mu    sync.Mutex
}

var testSlotsNumber = lazyRe(`^[1-9][0-9]?$`)

var (
	liveTestSlots = &testSlotsSetting{
		file: liveTestSlotsFile, route: liveTestSlotsRoute, label: "the live test slots setting",
		min: liveTestSlotsMin, max: liveTestSlotsMax, def: liveTestSlotsDefault,
	}
	svcTestSlots = &testSlotsSetting{
		file: svcTestSlotsFile, route: svcTestSlotsRoute, label: "the per service test slots setting",
		min: svcTestSlotsMin, max: svcTestSlotsMax, def: svcTestSlotsDefault,
	}
)

func (r *Router) registerTerminalLiveTestSlots() {
	r.mux.HandleFunc("GET "+liveTestSlotsRoute, liveTestSlots.handleGet)
	r.mux.HandleFunc("PUT "+liveTestSlotsRoute, liveTestSlots.handlePut)
	r.mux.HandleFunc("GET "+svcTestSlotsRoute, svcTestSlots.handleGet)
	r.mux.HandleFunc("PUT "+svcTestSlotsRoute, svcTestSlots.handlePut)
}

const liveTestSlotsPluginID = "traffic"

func browserPluginLiveTestSlotsAllowed(pluginID, method, path string) bool {
	if pluginID != liveTestSlotsPluginID || !isTestSlotsRoute(path) {
		return false
	}
	if method != http.MethodGet && method != http.MethodPut {
		return false
	}
	return agenticSeededInstallOnDisk(liveTestSlotsPluginID)
}

func isTestSlotsRoute(path string) bool {
	return path == liveTestSlotsRoute || path == svcTestSlotsRoute
}

func (s *testSlotsSetting) path() string {
	return filepath.Join(gateLocksDir(), s.file)
}

func (s *testSlotsSetting) parse(str string) (int, bool) {
	str = strings.TrimSuffix(str, "\n")
	if !testSlotsNumber().MatchString(str) {
		return 0, false
	}
	n, err := strconv.Atoi(str)
	if err != nil || n < s.min || n > s.max {
		return 0, false
	}
	return n, true
}

func (s *testSlotsSetting) read() liveTestSlotsView {
	v := liveTestSlotsView{Slots: s.def, Source: "default", Min: s.min, Max: s.max}
	f, err := os.Open(s.path())
	if err != nil {
		return v
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, liveTestSlotsMaxRead))
	if err != nil {
		return v
	}
	if n, ok := s.parse(string(b)); ok {
		v.Slots, v.Source = n, "file"
	}
	return v
}

func (s *testSlotsSetting) write(n int) error {
	dir := gateLocksDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, s.file+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = tmp.Close()
			_ = os.Remove(name)
		}
	}()
	if _, err := tmp.WriteString(strconv.Itoa(n) + "\n"); err != nil {
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, s.path()); err != nil {
		return err
	}
	ok = true
	return nil
}

func (s *testSlotsSetting) handleGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.read())
}

func (s *testSlotsSetting) handlePut(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Slots json.RawMessage `json:"slots"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, liveTestSlotsMaxBody)).Decode(&body); err != nil {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, "invalid JSON body")
		return
	}
	n, err := strconv.ParseInt(string(body.Slots), 10, 64)
	if body.Slots == nil || err != nil || n < int64(s.min) || n > int64(s.max) {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, fmt.Sprintf("slots must be an integer from %d to %d", s.min, s.max))
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.write(int(n)); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "could not save the setting: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, s.read())
}
