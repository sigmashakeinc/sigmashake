package server

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const (
	hookKeyFileName       = "hook.key"
	pluginAuthKeyFileName = "plugin-auth.key"
)

type pluginAuthKeyDoc struct {
	V         int    `json:"v"`
	Cur       string `json:"cur"`
	Prev      string `json:"prev,omitempty"`
	PrevUntil string `json:"prev_until,omitempty"`
}

type keyFileWriter struct {
	holder *tokenHolder
	home   string
	logf   func(format string, args ...any)

	mu    sync.Mutex
	unsub func()
}

func startKeyFiles(h *tokenHolder, home string) *keyFileWriter {
	w := &keyFileWriter{
		holder: h,
		home:   home,
		logf:   func(format string, args ...any) { fmt.Fprintf(os.Stderr, format+"\n", args...) },
	}
	w.unsub = h.OnChange(func(ChangeEvent) { w.sync() })
	w.sync()
	return w
}

func (w *keyFileWriter) stop() {
	if w == nil {
		return
	}
	w.mu.Lock()
	unsub := w.unsub
	w.unsub = nil
	w.mu.Unlock()
	if unsub != nil {
		unsub()
	}
}

func (w *keyFileWriter) sync() {
	w.mu.Lock()
	defer w.mu.Unlock()
	st := w.holder.Load()
	hookPath := filepath.Join(w.home, hookKeyFileName)
	pluginPath := filepath.Join(w.home, pluginAuthKeyFileName)
	if st == nil {
		for _, p := range []string{hookPath, pluginPath} {
			w.remove(p)
		}
		return
	}
	if st.cur == "" {
		w.remove(hookPath)
	} else if err := config.AtomicWriteSecretWith(hookPath, []byte(deriveHookKey(st.cur)), config.HardenFileACL); err != nil {
		w.logf("ssg: the hook key file could not be written (%v)", err)
	}
	ks := st.PluginKeys()
	if ks.Cur == (browserPluginAuthKey{}) {
		w.remove(pluginPath)
		return
	}
	doc, err := json.Marshal(pluginAuthKeyDocOf(ks))
	if err == nil {
		err = config.AtomicWriteSecretWith(pluginPath, doc, config.HardenFileACL)
	}
	if err != nil {
		w.logf("ssg: the plugin auth key file could not be written (%v)", err)
	}
}

func (w *keyFileWriter) remove(path string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		w.logf("ssg: the key file %s could not be removed (%v)", filepath.Base(path), err)
	}
}

func pluginAuthKeyDocOf(ks pluginKeySet) pluginAuthKeyDoc {
	doc := pluginAuthKeyDoc{V: 1, Cur: hex.EncodeToString(ks.Cur[:])}
	if ks.Prev != (browserPluginAuthKey{}) {
		doc.Prev = hex.EncodeToString(ks.Prev[:])
		doc.PrevUntil = ks.PrevUntil.UTC().Format(time.RFC3339)
	}
	return doc
}
