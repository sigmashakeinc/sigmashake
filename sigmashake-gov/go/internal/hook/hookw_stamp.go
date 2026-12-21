package hook

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const (
	hookwStampName     = "last-hookw-eval"
	hookwExeName       = "ssg-hookw.exe"
	hookwStampThrottle = 10 * time.Minute
)

var hookwSelf = hookwSelfReal

var hookwNow = time.Now

var (
	hookwSelfOnce sync.Once
	hookwSelfIs   bool
)

func hookwSelfReal() bool {
	hookwSelfOnce.Do(func() {
		exe, err := os.Executable()
		hookwSelfIs = err == nil && isHookwExe(exe)
	})
	return hookwSelfIs
}

func isHookwExe(path string) bool {
	if i := strings.LastIndexAny(path, `/\`); i >= 0 {
		path = path[i+1:]
	}
	return strings.EqualFold(path, hookwExeName)
}

func stampHookwEval() {
	if !hookwSelf() {
		return
	}
	writeHookwStamp(config.Path(hookwStampName), hookwNow())
}

func writeHookwStamp(path string, now time.Time) {
	if fi, err := os.Stat(path); err == nil {
		if age := now.Sub(fi.ModTime()); age >= 0 && age < hookwStampThrottle {
			return
		}
	}
	dir := filepath.Dir(path)
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, "."+hookwStampName+".tmp-*")
	if err != nil {
		return
	}
	name := tmp.Name()
	body := `{"ok":true,"at":"` + now.UTC().Format(time.RFC3339) + `","exe":"` + hookwExeName + `"}`
	_, werr := tmp.WriteString(body)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Rename(name, path) != nil {
		_ = os.Remove(name)
	}
}
