package tomlupsert

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func Upsert(path, section, key, literal string) error {
	newLine := key + " = " + literal
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if mkErr := os.MkdirAll(filepath.Dir(path), 0o755); mkErr != nil {
			return mkErr
		}
		return atomicWrite(path, "["+section+"]\n"+newLine+"\n")
	}
	if err != nil {
		return err
	}
	lines := strings.Split(string(data), "\n")
	start, end := sectionRange(lines, section)
	if start == -1 {
		block := "[" + section + "]\n" + newLine + "\n"
		if base := strings.TrimRight(string(data), " \t\r\n"); base != "" {
			block = base + "\n\n" + block
		}
		return atomicWrite(path, block)
	}
	for i := start + 1; i < end; i++ {
		if k, _, ok := strings.Cut(strings.TrimSpace(lines[i]), "="); ok && strings.TrimSpace(k) == key {
			lines[i] = newLine
			return atomicWrite(path, strings.Join(lines, "\n"))
		}
	}
	out := make([]string, 0, len(lines)+1)
	out = append(out, lines[:start+1]...)
	out = append(out, newLine)
	out = append(out, lines[start+1:]...)
	return atomicWrite(path, strings.Join(out, "\n"))
}

func sectionRange(lines []string, section string) (start, end int) {
	start, end = -1, len(lines)
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if t == "["+section+"]" {
			start = i
		} else if start != -1 && strings.HasPrefix(t, "[") {
			return start, i
		}
	}
	return start, end
}

func atomicWrite(path, content string) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".ssg-atomic-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.WriteString(content); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	committed = true
	return nil
}
