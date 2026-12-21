package terminal

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

var (
	errClaudeConfigUnreadable = errors.New("the Claude account config cannot be read as JSON")
	errClaudeConfigChanged    = errors.New("the Claude account config changed while the answer was prepared")
)

var claudeConfigBeforeCommit = func(string) {}

type claudeConfigField struct {
	key string
	val json.RawMessage
}

func parseClaudeConfigFields(raw []byte) ([]claudeConfigField, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, errClaudeConfigUnreadable
	}
	var fields []claudeConfigField
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := kt.(string)
		if !ok {
			return nil, errClaudeConfigUnreadable
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return nil, err
		}
		fields = append(fields, claudeConfigField{key: key, val: val})
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err == nil {
		return nil, errClaudeConfigUnreadable
	}
	return fields, nil
}

func encodeClaudeJSONValue(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

func renderClaudeConfigFields(fields []claudeConfigField, trailingNewline bool) ([]byte, error) {
	compact, err := renderCompactClaudeFields(fields)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, compact, "", "  "); err != nil {
		return nil, err
	}
	if trailingNewline {
		out.WriteByte('\n')
	}
	return out.Bytes(), nil
}

func claudeConfigFieldIndex(fields []claudeConfigField, key string) int {
	for i := range fields {
		if fields[i].key == key {
			return i
		}
	}
	return -1
}

func claudeKeyDeclinedAt(path, key string) (bool, error) {
	if path == "" || key == "" {
		return false, nil
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, errClaudeConfigUnreadable
	}
	if !json.Valid(raw) {
		return false, errClaudeConfigUnreadable
	}
	return claudeAPIKeyRejectedAt(path, key), nil
}

func approveDeclinedClaudeKeyAt(path, key string) (moved bool, err error) {
	if path == "" || key == "" {
		return false, nil
	}
	target, err := filepath.EvalSymlinks(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, errClaudeConfigUnreadable
	}
	fi, err := os.Stat(target)
	if err != nil || !fi.Mode().IsRegular() {
		return false, errClaudeConfigUnreadable
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		return false, errClaudeConfigUnreadable
	}
	fields, err := parseClaudeConfigFields(raw)
	if err != nil {
		return false, errClaudeConfigUnreadable
	}
	out, moved, err := moveDeclinedTail(fields, apiKeyTailOf(key), len(raw) > 0 && raw[len(raw)-1] == '\n')
	if err != nil || !moved {
		return false, err
	}
	claudeConfigBeforeCommit(target)
	again, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(again, raw) {
		return false, errClaudeConfigChanged
	}
	if err := writeClaudeConfigKeepMode(target, out, fi.Mode().Perm()); err != nil {
		return false, err
	}
	return true, nil
}

func moveDeclinedTail(fields []claudeConfigField, tail string, newline bool) (out []byte, moved bool, err error) {
	ri := claudeConfigFieldIndex(fields, "customApiKeyResponses")
	if ri < 0 {
		return nil, false, nil
	}
	answers, err := parseClaudeConfigFields(fields[ri].val)
	if err != nil {
		return nil, false, nil
	}
	rej := claudeConfigFieldIndex(answers, "rejected")
	if rej < 0 {
		return nil, false, nil
	}
	var rejected []string
	if json.Unmarshal(answers[rej].val, &rejected) != nil {
		return nil, false, nil
	}
	kept := make([]string, 0, len(rejected))
	found := false
	for _, r := range rejected {
		if r == tail {
			found = true
			continue
		}
		kept = append(kept, r)
	}
	if !found {
		return nil, false, nil
	}
	approved := []string{}
	ai := claudeConfigFieldIndex(answers, "approved")
	if ai >= 0 && json.Unmarshal(answers[ai].val, &approved) != nil {
		return nil, false, errClaudeConfigUnreadable
	}
	if approved == nil {
		approved = []string{}
	}
	if !containsString(approved, tail) {
		approved = append(approved, tail)
	}
	if answers[rej].val, err = encodeClaudeJSONValue(kept); err != nil {
		return nil, false, err
	}
	apprVal, err := encodeClaudeJSONValue(approved)
	if err != nil {
		return nil, false, err
	}
	if ai >= 0 {
		answers[ai].val = apprVal
	} else {
		answers = append(answers, claudeConfigField{key: "approved", val: apprVal})
	}
	if fields[ri].val, err = renderCompactClaudeFields(answers); err != nil {
		return nil, false, err
	}
	out, err = renderClaudeConfigFields(fields, newline)
	return out, err == nil, err
}

func renderCompactClaudeFields(fields []claudeConfigField) ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, f := range fields {
		if i > 0 {
			b.WriteByte(',')
		}
		k, err := encodeClaudeJSONValue(f.key)
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(f.val)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func writeClaudeConfigKeepMode(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".claude.json.ssg-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		return fail(err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	syncManifestDir(filepath.Dir(path))
	return nil
}
