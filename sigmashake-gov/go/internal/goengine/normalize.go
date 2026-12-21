package goengine

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"
)

var capabilityKeywords = []struct {
	cap      uint8
	keywords []string
}{
	{CapExecute, []string{"bash", "shell", "terminal", "run", "exec", "command"}},
	{CapRead, []string{"read", "cat", "head", "tail", "view", "open", "notebookread"}},
	{CapWrite, []string{"write", "edit", "multiedit", "notebookedit", "create", "save", "patch", "apply_patch", "insert", "delete", "copyfrombox", "copytobox", "copy_from", "copy_to", "copy_file"}},
	{CapSearch, []string{"glob", "grep", "find", "search", "ripgrep", "rg", "ls", "file_search", "semantic_search"}},
	{CapAgent, []string{"agent", "spawn", "delegate", "subprocess", "task", "worker"}},
	{CapNetwork, []string{"webfetch", "websearch", "web_fetch", "web_search", "google_web_search", "network", "fetch", "curl", "http", "request", "api"}},
}

func ClassifyCapability(tool string) uint8 {
	lower := strings.ToLower(tool)
	for _, group := range capabilityKeywords {
		for _, kw := range group.keywords {
			if lower == kw || strings.HasPrefix(lower, kw) {
				return group.cap
			}
		}
	}
	return CapExecute
}

type Fields struct {
	Tool    string
	Command string
	Path    string
	Content string

	PathValues   []string
	PathOverflow bool
}

const (
	maxPathDepth  = 4
	maxPathValues = 256
)

func (f *Fields) FieldArray() [NumFields]string {
	return [NumFields]string{FieldCommand: f.Command, FieldPath: f.Path, FieldContent: f.Content, FieldTool: f.Tool}
}

func ExtractFields(tool string, inputJSON json.RawMessage) Fields {
	f := Fields{Tool: tool}

	trimmed := bytes.TrimSpace(inputJSON)
	if len(trimmed) == 0 {
		return f
	}
	if trimmed[0] == '"' {
		var content string
		if err := json.Unmarshal(trimmed, &content); err == nil {
			f.Content = content
		}
		return f
	}

	var m map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &m); err != nil {
		return f
	}

	f.Command = firstJSONString(m, "command", "cmd", "CommandLine")
	f.Path = firstJSONString(m, pathKeys...)
	f.PathValues, f.PathOverflow = collectPathValues(m, pathKeys)
	f.Content = firstJSONString(m, contentKeys...)
	if extra := editsContent(m); extra != "" {
		if f.Content == "" {
			f.Content = extra
		} else {
			f.Content += "\n" + extra
		}
	}

	return f
}

var contentKeys = []string{
	"content",
	"new_string",
	"newString",
	"patch",
	"diff",
	"changes",
	"code",
	"input",
	"new_source",
}

func editsContent(m map[string]json.RawMessage) string {
	raw, ok := m["edits"]
	if !ok {
		return ""
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '[' {
		return ""
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		return ""
	}
	var parts []string
	for _, e := range entries {
		var em map[string]json.RawMessage
		if err := json.Unmarshal(e, &em); err != nil {
			continue
		}
		if s := firstJSONString(em, contentKeys...); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "\n")
}

var pathKeys = []string{"file_path", "path", "filePath", "computer_path", "box_path", "dest", "destination", "notebook_path"}

func collectPathValues(m map[string]json.RawMessage, keys []string) (values []string, overflow bool) {
	if !hasContainerKey(m, keys) {
		return nil, false
	}
	st := pathWalk{}
	multi := false
	for _, key := range keys {
		multiKey, stop := st.walkKey(m[key])
		if multiKey {
			multi = true
		}
		if stop {
			break
		}
	}
	if !multi {
		return nil, false
	}
	return st.values, st.overflow
}

func (w *pathWalk) walkKey(raw json.RawMessage) (multi, stop bool) {
	if len(raw) == 0 {
		return false, false
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return false, false
	}
	multi = w.walkTop(v)
	if w.stopped {
		w.addText(v)
		return multi, true
	}
	return multi, false
}

func (w *pathWalk) walkTop(v any) bool {
	switch v.(type) {
	case string:
		w.walk(v, 0)
	case []any, map[string]any:
		before := len(w.values)
		w.walk(v, 0)
		return len(w.values) > before || w.overflow
	}
	return false
}

func hasContainerKey(m map[string]json.RawMessage, keys []string) bool {
	for _, key := range keys {
		raw, ok := m[key]
		if !ok {
			continue
		}
		for _, b := range raw {
			if b == ' ' || b == '\t' || b == '\n' || b == '\r' {
				continue
			}
			if b == '[' || b == '{' {
				return true
			}
			break
		}
	}
	return false
}

type pathWalk struct {
	values   []string
	overflow bool
	stopped  bool
}

func (w *pathWalk) walk(v any, depth int) {
	if w.stopped {
		return
	}
	switch t := v.(type) {
	case string:
		w.walkString(t)
	case []any:
		if depth >= maxPathDepth {
			w.overflowAt(v)
			return
		}
		for _, e := range t {
			w.walk(e, depth+1)
		}
	case map[string]any:
		if depth >= maxPathDepth {
			w.overflowAt(v)
			return
		}
		w.walkMap(t, depth)
	}
}

func (w *pathWalk) walkString(t string) {
	if t == "" {
		return
	}
	if len(w.values) >= maxPathValues {
		w.overflow = true
		w.stopped = true
		return
	}
	w.values = append(w.values, t)
}

func (w *pathWalk) walkMap(t map[string]any, depth int) {
	keys := make([]string, 0, len(t))
	for k := range t {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		w.walk(t[k], depth+1)
	}
}

func (w *pathWalk) overflowAt(unread any) {
	w.overflow = true
	if len(w.values) >= maxPathValues {
		w.stopped = true
		return
	}
	w.addText(unread)
}

func (w *pathWalk) addText(v any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return
	}
	w.values = append(w.values, strings.TrimSpace(buf.String()))
}

func firstJSONString(m map[string]json.RawMessage, keys ...string) string {
	for _, key := range keys {
		if v, ok := m[key]; ok {
			if s := jsonString(v); s != "" {
				return s
			}
		}
	}
	return ""
}

func ExtractCustomFields(inputJSON json.RawMessage) map[string]string {
	if len(inputJSON) == 0 {
		return nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(inputJSON, &m); err != nil {
		return nil
	}
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = jsonString(v)
	}
	return out
}

func extractCustomFieldsFor(idx *RuleIndex, inputJSON json.RawMessage) map[string]string {
	if idx == nil || len(idx.customKeys) == 0 {
		return nil
	}
	if out, ok := extractKeyedFields(idx.customKeys, inputJSON); ok {
		return out
	}
	return ExtractCustomFields(inputJSON)
}

func extractKeyedFields(keys map[string]struct{}, b []byte) (map[string]string, bool) {
	if len(b) == 0 || !json.Valid(b) {
		return nil, true
	}
	i, nonEmpty := keyedObjectStart(b)
	if !nonEmpty {
		return nil, true
	}
	var out map[string]string
	for {
		key, hit, valStart, valEnd, ok := scanKeyedMember(keys, b, i)
		if !ok {
			return nil, false
		}
		if hit {
			out = storeKeyedField(out, len(keys), key, b[valStart:valEnd])
		}
		next, done, ok := nextKeyedMember(b, valEnd)
		if !ok {
			return nil, false
		}
		if done {
			return out, true
		}
		i = next
	}
}

func keyedObjectStart(b []byte) (int, bool) {
	i := skipJSONSpace(b, 0)
	if i >= len(b) || b[i] != '{' {
		return 0, false
	}
	i = skipJSONSpace(b, i+1)
	if i < len(b) && b[i] == '}' {
		return 0, false
	}
	return i, true
}

func scanKeyedMember(keys map[string]struct{}, b []byte, i int) (string, bool, int, int, bool) {
	if i >= len(b) || b[i] != '"' {
		return "", false, 0, 0, false
	}
	keyEnd := skipJSONString(b, i)
	if keyEnd < 0 {
		return "", false, 0, 0, false
	}
	key, hit, ok := lookupJSONKey(keys, b[i:keyEnd])
	if !ok {
		return "", false, 0, 0, false
	}
	i = skipJSONSpace(b, keyEnd)
	if i >= len(b) || b[i] != ':' {
		return "", false, 0, 0, false
	}
	i = skipJSONSpace(b, i+1)
	end := skipJSONValue(b, i)
	if end < 0 {
		return "", false, 0, 0, false
	}
	return key, hit, i, end, true
}

func storeKeyedField(out map[string]string, hint int, key string, raw []byte) map[string]string {
	if out == nil {
		out = make(map[string]string, hint)
	}
	out[key] = jsonString(json.RawMessage(raw))
	return out
}

func nextKeyedMember(b []byte, end int) (int, bool, bool) {
	i := skipJSONSpace(b, end)
	if i >= len(b) {
		return 0, false, false
	}
	switch b[i] {
	case ',':
		return skipJSONSpace(b, i+1), false, true
	case '}':
		return i, true, true
	}
	return 0, false, false
}

func lookupJSONKey(keys map[string]struct{}, token []byte) (key string, hit, ok bool) {
	inner := token[1 : len(token)-1]
	plain := true
	for _, c := range inner {
		if c == '\\' || c >= 0x80 {
			plain = false
			break
		}
	}
	if plain {
		if _, found := keys[string(inner)]; !found {
			return "", false, true
		}
		return string(inner), true, true
	}
	return lookupEscapedJSONKey(keys, token)
}

func lookupEscapedJSONKey(keys map[string]struct{}, token []byte) (key string, hit, ok bool) {
	if err := json.Unmarshal(token, &key); err != nil {
		return "", false, false
	}
	_, hit = keys[key]
	return key, hit, true
}

func skipJSONSpace(b []byte, i int) int {
	for i < len(b) {
		switch b[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			return i
		}
	}
	return i
}

func skipJSONString(b []byte, start int) int {
	j := start + 1
	for j < len(b) {
		k := bytes.IndexByte(b[j:], '"')
		if k < 0 {
			return -1
		}
		q := j + k
		backslashes := 0
		for p := q - 1; p > start && b[p] == '\\'; p-- {
			backslashes++
		}
		if backslashes%2 == 0 {
			return q + 1
		}
		j = q + 1
	}
	return -1
}

func skipJSONValue(b []byte, i int) int {
	if i >= len(b) {
		return -1
	}
	switch b[i] {
	case '"':
		return skipJSONString(b, i)
	case '{', '[':
		return skipJSONContainer(b, i)
	}
	return skipJSONScalar(b, i)
}

func skipJSONContainer(b []byte, i int) int {
	depth := 0
	for j := i; j < len(b); j++ {
		switch b[j] {
		case '"':
			e := skipJSONString(b, j)
			if e < 0 {
				return -1
			}
			j = e - 1
		case '{', '[':
			depth++
		case '}', ']':
			depth--
			if depth == 0 {
				return j + 1
			}
		}
	}
	return -1
}

func skipJSONScalar(b []byte, i int) int {
	j := i
	for j < len(b) && !strings.ContainsRune(",}] \t\r\n", rune(b[j])) {
		j++
	}
	if j == i {
		return -1
	}
	return j
}

func jsonString(r json.RawMessage) string {
	if len(r) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(r, &s); err != nil {
		return ""
	}
	return s
}
