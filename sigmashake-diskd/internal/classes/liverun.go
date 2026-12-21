package classes

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	liveRunPrefix  = "mono-run-"
	liveRunWindow  = 14 * idleDay
	liveRunMaxFile = 32 << 20
)

var liveRunFiles = []string{"followups.md", "STATE.md", "META-PROMPT.md"}

type liveRunNames struct {
	home  string
	texts []liveRunText
}

type liveRunText struct {
	file string
	data []byte
}

func loadLiveRunNames(home string, now time.Time) (*liveRunNames, error) {
	n := &liveRunNames{home: home}
	if home == "" {
		return n, nil
	}
	for _, base := range []string{filepath.Join(home, ".sigmashake"), filepath.Join(home, ".cache")} {
		if err := n.addBase(base, now); err != nil {
			return nil, err
		}
	}
	return n, nil
}

func (n *liveRunNames) addBase(base string, now time.Time) error {
	entries, err := os.ReadDir(base)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), liveRunPrefix) {
			continue
		}
		if err := n.addRun(filepath.Join(base, e.Name()), now); err != nil {
			return err
		}
	}
	return nil
}

func (n *liveRunNames) addRun(dir string, now time.Time) error {
	var texts []liveRunText
	live := false
	for _, name := range liveRunFiles {
		p := filepath.Join(dir, name)
		data, young, ok, err := readRunFile(p, now)
		if err != nil {
			return err
		}
		if young {
			live = true
		}
		if ok {
			texts = append(texts, liveRunText{file: p, data: data})
		}
	}
	if live {
		n.texts = append(n.texts, texts...)
	}
	return nil
}

func readRunFile(p string, now time.Time) (data []byte, young, ok bool, err error) {
	fi, err := os.Lstat(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, false, nil
		}
		return nil, false, false, err
	}
	if !fi.Mode().IsRegular() {
		return nil, false, false, nil
	}
	if fi.Size() > liveRunMaxFile {
		return nil, false, false, fmt.Errorf("%s is larger than %d bytes", p, liveRunMaxFile)
	}
	young = now.Sub(fi.ModTime()) < liveRunWindow
	data, rerr := os.ReadFile(p)
	if rerr != nil {
		if errors.Is(rerr, fs.ErrNotExist) {
			return nil, young, false, nil
		}
		return nil, young, false, rerr
	}
	return data, young, true, nil
}

func (n *liveRunNames) namedBy(path string) string {
	forms := [][]byte{[]byte(path)}
	if n.home != "" {
		if rel, err := filepath.Rel(n.home, path); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			rel = filepath.ToSlash(rel)
			forms = append(forms, []byte("~/"+rel), []byte("$HOME/"+rel))
		}
	}
	for _, t := range n.texts {
		for _, f := range forms {
			if containsName(t.data, f) {
				return t.file
			}
		}
	}
	return ""
}

func containsName(data, form []byte) bool {
	if len(form) == 0 {
		return false
	}
	for off := 0; off <= len(data)-len(form); {
		i := bytes.Index(data[off:], form)
		if i < 0 {
			return false
		}
		end := off + i + len(form)
		if end == len(data) || !nameByte(data[end]) {
			return true
		}
		off += i + 1
	}
	return false
}

func nameByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_' || b == '-'
}
