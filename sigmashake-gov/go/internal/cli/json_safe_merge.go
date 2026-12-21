package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func jsonSafeReadRoot(path string) (map[string]any, os.FileMode, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]any{}, 0o644, nil
		}
		return nil, 0, fmt.Errorf("stat %s: %w", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, 0, fmt.Errorf("%s is a symlink — refusing to follow or overwrite it", path)
	}
	if !info.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("%s is not a regular file — refusing to overwrite it", path)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, fmt.Errorf("read %s: %w", path, err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]any{}, info.Mode().Perm(), nil
	}

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var root map[string]any
	if uErr := dec.Decode(&root); uErr != nil {
		return nil, 0, fmt.Errorf("%s contains invalid JSON — aborting without mutation: %w", path, uErr)
	}
	if root == nil {
		return nil, 0, fmt.Errorf("%s top level is JSON null — aborting without mutation", path)
	}
	if tErr := dec.Decode(new(json.RawMessage)); tErr != io.EOF {
		return nil, 0, fmt.Errorf("%s contains trailing data after the top-level JSON value — aborting without mutation", path)
	}
	return root, info.Mode().Perm(), nil
}

func jsonSafeWriteRoot(path string, root map[string]any, mode os.FileMode) error {
	b, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')

	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".ssg-jsonmerge-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()

	if _, wErr := f.Write(b); wErr != nil {
		_ = f.Close()
		return wErr
	}
	if sErr := f.Sync(); sErr != nil {
		_ = f.Close()
		return sErr
	}
	if cErr := f.Close(); cErr != nil {
		return cErr
	}
	if mode == 0 {
		mode = 0o644
	}
	if chErr := os.Chmod(tmp, mode); chErr != nil {
		return chErr
	}
	if rErr := os.Rename(tmp, path); rErr != nil {
		return rErr
	}
	cleanup = false
	return nil
}

func jsonSafeContainer(root map[string]any, container string) (map[string]any, error) {
	if container == "" {
		return root, nil
	}
	raw, exists := root[container]
	if !exists {
		m := map[string]any{}
		root[container] = m
		return m, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("key %q exists but is not a JSON object — aborting to avoid clobbering it", container)
	}
	return m, nil
}

func jsonSafeMergeSet(path, container, entryKey string, entryValue any) error {
	root, mode, err := jsonSafeReadRoot(path)
	if err != nil {
		return err
	}
	target, cErr := jsonSafeContainer(root, container)
	if cErr != nil {
		return fmt.Errorf("%s: %w", path, cErr)
	}
	target[entryKey] = entryValue
	return jsonSafeWriteRoot(path, root, mode)
}

func jsonSafeMergeRemove(path, container, entryKey string) error {
	if _, statErr := os.Lstat(path); statErr != nil {
		if os.IsNotExist(statErr) {
			return nil
		}
		return fmt.Errorf("stat %s: %w", path, statErr)
	}
	root, mode, err := jsonSafeReadRoot(path)
	if err != nil {
		return err
	}
	var target map[string]any
	if container == "" {
		target = root
	} else {
		raw, exists := root[container]
		if !exists {
			return nil
		}
		m, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("%s: key %q exists but is not a JSON object — aborting", path, container)
		}
		target = m
	}
	if _, has := target[entryKey]; !has {
		return nil
	}
	delete(target, entryKey)
	return jsonSafeWriteRoot(path, root, mode)
}
